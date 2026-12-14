package api

// avenQL: 환경의 메트릭, 런타임/빌드 로그, HTTP 요청, DNS 조회, 연결(flow), span, trace를 한 문법으로 읽는다.
// 언어와 실행은 internal/avenql에 있고, 여기서는 라우트와 aven 저장소를 읽는 Reader를 둔다(docs/avenql.md).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/turin-dev/aven/internal/avenql"
	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
)

// avenqlRequest는 query/check 요청 본문이다. since/until은 30m, 6h, 7d 같은 상대 시간이나 RFC 3339다.
type avenqlRequest struct {
	Query   string   `json:"query"`
	Since   string   `json:"since"`
	Until   string   `json:"until"`
	Step    string   `json:"step"`
	Limit   int      `json:"limit"`
	Before  string   `json:"before"`
	After   string   `json:"after"`
	Columns []string `json:"columns"`
}

func (s *Server) avenqlQuery(w http.ResponseWriter, r *http.Request) {
	env, _, ok := s.envAndProject(w, r)
	if !ok {
		return
	}
	var req avenqlRequest
	if !decode(w, r, &req) {
		return
	}
	opt, err := avenqlOptions(req, time.Now().UTC())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	reader, err := s.newAvenqlReader(r.Context(), env)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	opt.Services = reader.services
	res, err := avenql.Run(r.Context(), reader, req.Query, opt)
	if err != nil {
		s.avenqlErr(w, req.Query, err)
		return
	}
	res.Warnings = characterOffsets(req.Query, res.Warnings)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) avenqlCheck(w http.ResponseWriter, r *http.Request) {
	env, _, ok := s.envAndProject(w, r)
	if !ok {
		return
	}
	var req avenqlRequest
	if !decode(w, r, &req) {
		return
	}
	reader, err := s.newAvenqlReader(r.Context(), env)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	v, err := avenql.Validate(req.Query, reader.services)
	if err != nil {
		s.avenqlErr(w, req.Query, err)
		return
	}
	v.Warnings = characterOffsets(req.Query, v.Warnings)
	writeJSON(w, http.StatusOK, v)
}

// avenqlSchema는 환경에서 읽을 수 있는 메트릭과 이벤트 소스, 서비스 이름이다.
func (s *Server) avenqlSchema(w http.ResponseWriter, r *http.Request) {
	env, _, ok := s.envAndProject(w, r)
	if !ok {
		return
	}
	reader, err := s.newAvenqlReader(r.Context(), env)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	type fieldView struct {
		Name   string   `json:"name"`
		Label  bool     `json:"label"`
		Number bool     `json:"number"`
		Unit   string   `json:"unit,omitempty"`
		Values []string `json:"values,omitempty"`
	}
	type sourceView struct {
		Name          string      `json:"name"`
		Description   string      `json:"description"`
		EventUnit     string      `json:"event_unit"`
		Fields        []fieldView `json:"fields"`
		CustomFields  bool        `json:"custom_fields"`
		MessageSearch bool        `json:"message_search"`
		Columns       []string    `json:"columns"`
		JSONColumns   []string    `json:"json_columns"`
		FilterOn      string      `json:"filter_on,omitempty"`
	}
	type metricView struct {
		Name        string      `json:"name"`
		Kind        avenql.Kind `json:"kind"`
		Unit        string      `json:"unit"`
		Labels      []string    `json:"labels"`
		Description string      `json:"description"`
	}
	sources := []sourceView{}
	for _, sd := range avenql.Sources {
		v := sourceView{Name: sd.Name, Description: sd.Description, EventUnit: sd.EventUnit, CustomFields: sd.Custom,
			MessageSearch: sd.Message, Columns: sd.Columns, JSONColumns: sd.JSONColumns, FilterOn: sd.FilterOn}
		if v.JSONColumns == nil {
			v.JSONColumns = []string{}
		}
		for _, f := range sd.Fields {
			v.Fields = append(v.Fields, fieldView{Name: f.Name, Label: f.Label, Number: f.Number, Unit: f.Unit, Values: f.Values})
		}
		sources = append(sources, v)
	}
	metrics := []metricView{}
	for _, m := range avenql.Metrics {
		metrics = append(metrics, metricView{Name: m.Name, Kind: m.Kind, Unit: m.Unit, Labels: m.Labels, Description: m.Description})
	}
	services := []string{}
	for _, svc := range reader.services {
		services = append(services, svc.Name)
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": sources, "metrics": metrics, "services": services})
}

// avenqlErr는 쿼리 오류를 code와 diagnostics가 든 본문으로 보낸다. 위치는 쿼리의 글자(code point) 단위다.
func (s *Server) avenqlErr(w http.ResponseWriter, query string, err error) {
	var qe *avenql.Error
	if !errors.As(err, &qe) {
		s.storeErr(w, err)
		return
	}
	status := http.StatusBadRequest
	switch qe.Code() {
	case "E_SOURCE_UNAVAILABLE":
		s.Log.Error("avenql source", "err", qe.Error())
		status = http.StatusServiceUnavailable
	case "E_QUERY_TIMEOUT":
		status = http.StatusGatewayTimeout
	}
	writeJSON(w, status, map[string]any{"error": qe.Diagnostics[0].Message, "code": qe.Code(),
		"diagnostics": characterOffsets(query, qe.Diagnostics)})
}

func characterOffsets(query string, ds []avenql.Diagnostic) []avenql.Diagnostic {
	out := make([]avenql.Diagnostic, len(ds))
	for i, d := range ds {
		d.Start = utf8.RuneCountInString(query[:min(d.Start, len(query))])
		d.End = utf8.RuneCountInString(query[:min(d.End, len(query))])
		out[i] = d
	}
	return out
}

// avenqlOptions는 요청의 기간, step, 행 조건을 읽는다. 기본 기간은 최근 1시간이다.
func avenqlOptions(req avenqlRequest, now time.Time) (avenql.Options, error) {
	var opt avenql.Options
	from, err := traceTime(req.Since, now, now.Add(-time.Hour))
	if err != nil {
		return opt, fmt.Errorf("since must be a relative time (30m, 6h, 7d) or an RFC 3339 time")
	}
	until, err := traceTime(req.Until, now, now)
	if err != nil || !until.After(from) {
		return opt, fmt.Errorf("until must be a relative time or an RFC 3339 time after since")
	}
	opt.From, opt.Until = from.UTC(), until.UTC()
	switch step := strings.TrimSpace(req.Step); {
	case step == "":
	case step == "0":
		opt.WholeRange = true
	default:
		d, err := parseStep(step)
		if err != nil || d <= 0 {
			return opt, fmt.Errorf("step must be a duration such as 30s, 5m, 1h or 1d, a number of seconds, or 0 for the whole range")
		}
		opt.Step = d
	}
	if req.Limit < 0 || req.Limit > avenql.MaxLimit {
		return opt, fmt.Errorf("limit must be between 1 and %d", avenql.MaxLimit)
	}
	if req.Before != "" && req.After != "" {
		return opt, fmt.Errorf("before and after cannot be combined")
	}
	opt.Limit, opt.Before, opt.After, opt.Columns = req.Limit, req.Before, req.After, req.Columns
	return opt, nil
}

func parseStep(v string) (time.Duration, error) {
	if n, err := strconv.ParseFloat(v, 64); err == nil {
		return time.Duration(n * float64(time.Second)), nil
	}
	if days, ok := strings.CutSuffix(v, "d"); ok {
		n, err := strconv.ParseFloat(days, 64)
		return time.Duration(n * float64(24*time.Hour)), err
	}
	return time.ParseDuration(v)
}

// ---- Reader ----

// avenqlReader는 환경 하나의 데이터를 avenql 이벤트와 메트릭 기록으로 읽는다.
type avenqlReader struct {
	s         *Server
	env       *store.Environment
	services  []avenql.Service
	names     map[string]string          // service ID → 이름
	instances map[string]*store.Instance // service ID → 이 환경의 인스턴스
}

// maxLogScan(10 000)줄은 배포 하나의 런타임 로그에서 거슬러 읽는 양이다(로그 스냅샷과 같다).
const (
	avenqlMaxDeployments = 20
	avenqlBuildLookback  = time.Hour
)

func (s *Server) newAvenqlReader(ctx context.Context, env *store.Environment) (*avenqlReader, error) {
	insts, err := s.Store.ListInstancesByEnv(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	svcs, err := s.Store.ListServices(ctx, env.ProjectID)
	if err != nil {
		return nil, err
	}
	rd := &avenqlReader{s: s, env: env, names: map[string]string{}, instances: map[string]*store.Instance{}, services: []avenql.Service{}}
	for _, in := range insts {
		rd.instances[in.ServiceID] = in
	}
	for _, svc := range svcs {
		if rd.instances[svc.ID] != nil {
			rd.names[svc.ID] = svc.Name
			rd.services = append(rd.services, avenql.Service{ID: svc.ID, Name: svc.Name})
		}
	}
	slices.SortFunc(rd.services, func(a, b avenql.Service) int { return strings.Compare(a.Name, b.Name) })
	return rd, nil
}

// selected는 요청이 고른 서비스의 인스턴스다(이름 순).
func (rd *avenqlReader) selected(ids []string) []*store.Instance {
	var out []*store.Instance
	for _, svc := range rd.services {
		if len(ids) == 0 || slices.Contains(ids, svc.ID) {
			out = append(out, rd.instances[svc.ID])
		}
	}
	return out
}

func (rd *avenqlReader) serviceValues(id string) map[string]any {
	return map[string]any{"service": rd.names[id], "service_id": id}
}

func (rd *avenqlReader) Scan(ctx context.Context, req avenql.ScanRequest, fn func(*avenql.Event) bool) (string, error) {
	switch req.Source {
	case "logs":
		return rd.scanRuntimeLogs(ctx, req, fn)
	case "build_logs":
		return "", rd.scanBuildLogs(ctx, req, fn)
	case "http":
		return rd.scanHTTP(req, fn), nil
	case "dns", "flows":
		return "", rd.scanNetwork(ctx, req, fn)
	case "spans":
		return "", rd.scanSpans(ctx, req, fn)
	}
	return "", fmt.Errorf("unknown source %q", req.Source)
}

// deployments는 기간에 돌았을 수 있는 배포다: until 전에 만들어졌고, from(에서 lookback만큼 앞) 이후에 만들어졌거나
// 그때 돌고 있던 배포(그 앞에 만들어진 것 중 가장 최근). 최신 것부터 최대 avenqlMaxDeployments개.
func (rd *avenqlReader) deployments(ctx context.Context, in *store.Instance, from, until time.Time) ([]*store.Deployment, error) {
	// until 조건을 개수 제한보다 먼저 건다. 그렇지 않으면 기간 뒤의 배포가 많을 때 기간 안의 배포를 놓친다.
	deps, err := rd.s.Store.ListDeploymentsBefore(ctx, in.ID, until, avenqlMaxDeployments)
	if err != nil {
		return nil, err
	}
	var out []*store.Deployment
	for _, d := range deps {
		out = append(out, d)
		if !d.CreatedAt.After(from) {
			break
		}
	}
	return out, nil
}

func (rd *avenqlReader) scanRuntimeLogs(ctx context.Context, req avenql.ScanRequest, fn func(*avenql.Event) bool) (string, error) {
	if rd.s.Deploy == nil {
		return "", errors.New("deployment logs are unavailable")
	}
	partial := ""
	for _, in := range rd.selected(req.ServiceIDs) {
		deps, err := rd.deployments(ctx, in, req.From, req.Until)
		if err != nil {
			return "", err
		}
		for _, d := range deps {
			lines := 0
			var oldest time.Time
			stop := false
			lctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := rd.s.Deploy.StreamDeployLogs(lctx, d, maxLogScan, false, func(e deploy.LogEntry) {
				t, err := time.Parse(time.RFC3339Nano, e.T)
				if err != nil || stop {
					return
				}
				lines++
				if oldest.IsZero() || t.Before(oldest) {
					oldest = t
				}
				msg, level, attrs := avenql.ParseLogLine(e.Msg, e.Stream)
				values := rd.serviceValues(in.ServiceID)
				values["deployment"], values["replica"], values["stream"], values["level"], values["message"] = d.ID, e.Replica, e.Stream, level, msg
				stop = !fn(&avenql.Event{Time: t, Key: e.Replica + "\x00" + e.Msg, Values: values, Message: e.Msg, Custom: attrs})
			})
			cancel()
			if err != nil && ctx.Err() == nil {
				// 노드가 꺼졌거나 docker가 답하지 않는 배포는 건너뛰고 나머지 로그를 읽는다.
				partial = fmt.Sprintf("the runtime logs of deployment %s could not be read: %v", d.ID, err)
				continue
			}
			if stop {
				return partial, nil
			}
			if lines >= maxLogScan && oldest.After(req.From) {
				partial = fmt.Sprintf("only the newest %d lines of each deployment's runtime logs are read; older lines in the range were skipped", maxLogScan)
			}
		}
	}
	return partial, nil
}

func (rd *avenqlReader) scanBuildLogs(ctx context.Context, req avenql.ScanRequest, fn func(*avenql.Event) bool) error {
	if rd.s.Deploy == nil || rd.s.Deploy.Logs == nil {
		return errors.New("build logs are unavailable")
	}
	for _, in := range rd.selected(req.ServiceIDs) {
		deps, err := rd.deployments(ctx, in, req.From.Add(-avenqlBuildLookback), req.Until)
		if err != nil {
			return err
		}
		for _, d := range deps {
			past, _, cancel := rd.s.Deploy.Logs.Subscribe(d.ID)
			cancel()
			for i, line := range past {
				ts, msg := buildLogTime(d, line)
				t, err := time.Parse(time.RFC3339, ts)
				if err != nil {
					continue
				}
				values := rd.serviceValues(in.ServiceID)
				values["deployment"], values["level"], values["message"] = d.ID, avenql.BuildLogLevel(msg), msg
				if !fn(&avenql.Event{Time: t, Key: fmt.Sprintf("%s\x00%08d", d.ID, i), Values: values, Message: msg}) {
					return nil
				}
			}
		}
	}
	return nil
}

func (rd *avenqlReader) scanHTTP(req avenql.ScanRequest, fn func(*avenql.Event) bool) string {
	if rd.s.Deploy == nil || rd.s.Deploy.HTTPLogs == nil {
		return ""
	}
	hub := rd.s.Deploy.HTTPLogs
	partial := ""
	for _, in := range rd.selected(req.ServiceIDs) {
		past, _, cancel := hub.Subscribe(in.ID)
		cancel()
		if len(past) >= hub.Capacity() {
			if t, err := time.Parse(time.RFC3339Nano, past[0].T); err == nil && t.After(req.From) {
				partial = fmt.Sprintf("aven keeps the newest %d HTTP requests per service; older requests in the range are not available", hub.Capacity())
			}
		}
		for i, l := range past {
			t, err := time.Parse(time.RFC3339Nano, l.T)
			if err != nil {
				continue
			}
			values := rd.serviceValues(in.ServiceID)
			values["method"], values["host"], values["path"] = l.Method, l.Host, l.Path
			values["http_status"], values["http_status_class"] = float64(l.Status), fmt.Sprintf("%dxx", l.Status/100)
			values["total_duration"], values["tx_bytes"] = l.DurationMS, float64(l.Bytes)
			values["src_ip"], values["client_ua"], values["trace_id"] = l.ClientIP, l.UserAgent, l.TraceID
			if !fn(&avenql.Event{Time: t, Key: fmt.Sprintf("%s\x00%06d", in.ID, i), Values: values}) {
				return partial
			}
		}
	}
	return partial
}

func (rd *avenqlReader) scanNetwork(ctx context.Context, req avenql.ScanRequest, fn func(*avenql.Event) bool) error {
	kind := "dns"
	if req.Source == "flows" {
		kind = "network"
	}
	q := store.NetworkLogQuery{EnvironmentID: rd.env.ID, Kind: kind, Services: req.ServiceIDs, Since: req.From, Until: req.Until}
	return rd.s.Store.ScanNetworkLogs(ctx, q, func(l *store.NetworkLog) bool {
		var data map[string]any
		if json.Unmarshal(l.Data, &data) != nil {
			return true
		}
		values := rd.serviceValues(l.ServiceID)
		if values["service"] == "" {
			values["service"] = data["service"]
		}
		values["replica"] = data["replica"]
		if kind == "dns" {
			qname := strings.TrimSuffix(toString(data["qname"]), ".")
			values["qname"], values["domain"] = qname, registrableDomain(qname)
			for _, k := range []string{"qtype", "rcode", "zone", "status", "resolver", "answers"} {
				values[k] = data[k]
			}
			values["duration"] = data["duration_ms"]
		} else {
			for _, k := range []string{"protocol", "direction", "peer_kind", "peer", "flow_state", "status", "src_addr", "dst_addr",
				"src_port", "dst_port", "bytes_sent", "bytes_received"} {
				values[k] = data[k]
			}
			sent, _ := data["bytes_sent"].(float64)
			received, _ := data["bytes_received"].(float64)
			status := toString(data["status"])
			values["byte_count"], values["packet_count"] = sent+received, data["packets"]
			values["l4_latency_ms"], values["duration"] = data["latency_ms"], data["duration_ms"]
			values["dropped"] = strconv.FormatBool(status == "refused" || status == "timeout")
		}
		return fn(&avenql.Event{Time: l.RecordedAt, Key: l.ID, Values: values})
	})
}

func toString(v any) string {
	s, _ := v.(string)
	return s
}

// registrableDomain은 이름의 마지막 두 칸이다(api.example.com → example.com). 칸이 둘 이하면 그대로다.
func registrableDomain(name string) string {
	parts := strings.Split(name, ".")
	if len(parts) <= 2 {
		return name
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

func (rd *avenqlReader) scanSpans(ctx context.Context, req avenql.ScanRequest, fn func(*avenql.Event) bool) error {
	// span의 service 필터는 avenql이 span마다 본다(ScanTraceSpans의 서비스 조건은 trace 단위라 쓰지 않는다).
	return rd.s.Store.ScanTraceSpans(ctx, rd.env.ID, "", req.From, req.Until, avenql.MaxScanEvents+1, func(sp *store.TraceSpan) bool {
		values := rd.serviceValues(sp.ServiceID)
		if values["service"] == "" {
			values["service"] = sp.ServiceName
		}
		values["deployment"], values["replica"], values["name"], values["component"] = sp.DeploymentID, sp.ReplicaID, sp.Name, sp.Component
		values["kind"], values["status"], values["trace_id"], values["span_id"] = sp.Kind, sp.Status, sp.TraceID, sp.SpanID
		values["parent_span_id"], values["duration"] = sp.ParentSpanID, sp.DurationMS
		values["attributes"], values["resource_attributes"], values["events"] = sp.Attributes, sp.ResourceAttributes, sp.Events
		return fn(&avenql.Event{Time: sp.StartTime, Key: sp.TraceID + "\x00" + sp.SpanID, Values: values,
			Custom: sp.Attributes, Resource: sp.ResourceAttributes, FlatKeys: true})
	})
}

func (rd *avenqlReader) MetricRows(ctx context.Context, serviceIDs []string, from time.Time) (map[string][]store.MetricRow, error) {
	out := map[string][]store.MetricRow{}
	for _, in := range rd.selected(serviceIDs) {
		rows, err := rd.s.Store.QueryMetrics(ctx, in.ID, from.Unix())
		if err != nil {
			return nil, err
		}
		out[in.ServiceID] = rows
	}
	return out, nil
}
