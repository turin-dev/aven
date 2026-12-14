package avenql

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

func TestFormatCanonical(t *testing.T) {
	cases := map[string]string{
		"http{service = api   http_status>=500 path=/checkout/*} rollup count by http_status_class over 5min|rate":                        "http{service=api http_status>=500 path=/checkout/*} rollup count by http_status_class over 5min | rate",
		"logs{(service=api OR service=worker) AND level=error -\"health check\"}":                                                         "logs{(service=api OR service=worker) level=error -\"health check\"}",
		"((metric aven.memory.usage) /\n (metric aven.memory.limit)) | to % -- utilization":                                               "((metric aven.memory.usage) / (metric aven.memory.limit)) | to %",
		"spans{@http.route=\"/users/:id\" @\"content-type\"=json @items[0].sku=\"A 1\"} rollup histogram(duration) by name | merge | p99": "spans{@http.route=/users/:id @\"content-type\"=json @items[0].sku=\"A 1\"} rollup histogram(duration) by name | merge | p99",
		"http rollup count | rate per 1h | * 2":                                                                                           "http rollup count | rate per 1h | * 2",
		"logs{message:\"a\\*b\" host=\"x\\*y*\" path=\"/plain\"}":                                                                         "logs{message:\"a\\*b\" host=\"x\\*y*\" path=/plain}",
	}
	for in, want := range cases {
		e, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		if got := Format(e); got != want {
			t.Errorf("Format(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

func diagnosticsOf(t *testing.T, err error) []Diagnostic {
	t.Helper()
	var qe *Error
	if !errors.As(err, &qe) {
		t.Fatalf("want *Error, got %v", err)
	}
	return qe.Diagnostics
}

func TestAmbiguousFilterOffersBothGroupings(t *testing.T) {
	_, err := Parse("logs{level=error service=api OR service=worker}")
	ds := diagnosticsOf(t, err)
	if ds[0].Code != "E_FILTER_AMBIGUOUS" || len(ds) != 2 {
		t.Fatalf("diagnostics = %+v", ds)
	}
	if got := ds[0].Fix.Query; got != "logs{(level=error service=api) OR service=worker}" {
		t.Errorf("AND grouping = %q", got)
	}
	if got := ds[1].Fix.Query; got != "logs{level=error (service=api OR service=worker)}" {
		t.Errorf("OR grouping = %q", got)
	}
}

var testServices = []Service{{ID: "svc_api", Name: "api"}, {ID: "svc_worker", Name: "worker"}}

func TestErrors(t *testing.T) {
	cases := map[string]string{
		"metric aven.memory.limit | sum":                              "E_SUM_OF_GAUGE",
		"(http rollup count) / http rollup count":                     "E_PAREN_PIPELINE",
		"http rollup count over 5m":                                   "E_UNKNOWN_UNIT",
		"logs{productId=1}":                                           "E_UNKNOWN_FIELD",
		"http{\"timeout\"}":                                           "E_FREETEXT_IN_FILTER",
		"metric aven.memory.usage | rate":                             "E_RATE_ON_NON_COUNTER",
		"(http rollup count by path) / (http rollup count by method)": "E_LABELS_INCOMPATIBLE",
		"metric aven.memory.usage | sum by service | sum by replica":  "E_REGROUP_NOT_SUBSET",
		"http rollup count | rate over 5min":                          "E_WINDOW_ON_STAGE",
		"http rollup histogram(total_duration) by path | p99 by path": "E_EXTRACT_GROUPED",
		"logs{level=fatal}":                                           "E_UNKNOWN_VALUE",
		"logs{service=billing}":                                       "E_UNKNOWN_VALUE",
		"http{path>5}":                                                "E_FILTER_OPERATOR",
		"http{total_duration>2By}":                                    "E_UNIT_NOT_CONVERTIBLE",
		"metric aven.cpu.time rollup avg":                             "E_ROLLUP_ON_COUNTER",
		"metric aven.memory.usage rollup sum":                         "E_ROLLUP_ON_LEVEL",
		"http rollup avg":                                             "E_FIELD_REQUIRED",
		"metric aven.memory.usage{replica=x}":                         "E_LABEL_NOT_ON_METRIC",
		"htp":                                                         "E_UNKNOWN_SOURCE",
		"metric aven.disk":                                            "E_UNKNOWN_METRIC",
		"http | rate":                                                 "E_STAGE_TYPE",
		"http rollup count without path":                              "E_WITHOUT_ON_ROLLUP",
		"(http rollup count) + (http)":                                "E_ROWS_IN_ARITH",
		"(http rollup histogram(total_duration)) / 2":                 "E_HIST_IN_ARITH",
		"(metric aven.memory.usage) + (metric aven.cpu.time)":         "E_UNIT_MISMATCH",
		"metric aven.memory.usage | merge":                            "E_MERGE_ON_SCALAR",
		"logs{level=error OR}":                                        "E_FILTER_SYNTAX",
		"logs{timeout}":                                               "E_FILTER_SYNTAX",
		strings.Repeat("x", MaxQueryLength+1):                         "E_QUERY_TOO_LONG",
		"(http rollup count) / (http rollup count) | to %":            "E_PAREN_PIPELINE",
		"metric aven.cpu.time | cumsum | cumsum":                      "E_CUMSUM_ON_NON_COUNTER",
		"((http rollup count) + (http rollup count) + (http rollup count) + (http rollup count) + (http rollup count) + (http rollup count) + (http rollup count) + (http rollup count) + (http rollup count))": "E_TOO_MANY_SOURCES",
	}
	for q, code := range cases {
		_, err := Validate(q, testServices)
		if err == nil {
			t.Errorf("%q: no error, want %s", q, code)
			continue
		}
		if got := diagnosticsOf(t, err)[0].Code; got != code {
			t.Errorf("%q: %s (%v), want %s", q, got, err, code)
		}
	}
}

func TestFixes(t *testing.T) {
	fix := func(q string) string {
		_, err := Validate(q, testServices)
		d := diagnosticsOf(t, err)[0]
		if d.Fix == nil {
			t.Fatalf("%q: %s has no fix", q, d.Code)
		}
		return d.Fix.Query
	}
	if got := fix("metric aven.memory.limit | sum"); got != "metric aven.memory.limit | max" {
		t.Errorf("sum of gauge fix = %q", got)
	}
	if got := fix("logs{productId=1}"); got != "logs{@productId=1}" {
		t.Errorf("custom field fix = %q", got)
	}
	if got := fix("(http rollup count) / (http rollup count) | to %"); got != "((http rollup count) / (http rollup count)) | to %" {
		t.Errorf("paren fix = %q", got)
	}
	if got := fix("logs{timeout}"); got != "logs{\"timeout\"}" {
		t.Errorf("quote fix = %q", got)
	}
}

func TestValidateShapes(t *testing.T) {
	v, err := Validate("http{service=api} rollup count by http_status_class | rate", testServices)
	if err != nil {
		t.Fatal(err)
	}
	if v.ResultType != "series" || v.Kind != UpDownCounter || v.Unit != "{request}/s" || strings.Join(v.Labels, ",") != "http_status_class" {
		t.Errorf("validation = %+v", v)
	}
	v, err = Validate("((metric aven.memory.usage) / (metric aven.memory.limit)) | to %", testServices)
	if err != nil || v.Kind != Gauge || v.Unit != "%" {
		t.Errorf("ratio = %+v, %v", v, err)
	}
	v, err = Validate("spans{kind=server} rollup histogram(duration) | p99 | avg", testServices)
	if err != nil || len(v.Warnings) != 1 || v.Warnings[0].Code != "W_AGGREGATE_OF_EXTRACTION" {
		t.Errorf("percentile average = %+v, %v", v, err)
	}
	v, err = Validate("logs{service=api}", testServices)
	if err != nil || v.ResultType != "rows" || v.Source != "logs" {
		t.Errorf("rows = %+v, %v", v, err)
	}
}

func compile(t *testing.T, filter, source string) FilterNode {
	t.Helper()
	e, err := Parse(source + "{" + filter + "}")
	if err != nil {
		t.Fatalf("%q: %v", filter, err)
	}
	if _, _, err := Check(e, testServices); err != nil {
		t.Fatalf("%q: %v", filter, err)
	}
	return e.(*Pipeline).Filter
}

func TestFilterMatching(t *testing.T) {
	logLine := &Event{Values: map[string]any{"service": "api", "service_id": "svc_api", "level": "error", "message": "connection refused"},
		Message: "Connection refused by db",
		Custom: map[string]any{"user": map[string]any{"plan": "pro", "id": float64(42)}, "error.code": "E1",
			"items": []any{map[string]any{"sku": "A-1"}, map[string]any{"sku": "B-2"}}, "request_id": "42"}}
	cases := map[string]bool{
		"service=api":                  true,
		"service=svc_api":              true,
		"service=ap*":                  true,
		"service=API":                  false,
		"service=~API":                 true,
		"level=ERROR":                  true,
		"\"connection REFUSED\"":       true,
		"-\"refused\"":                 false,
		"@user.plan=pro":               true,
		"@user.id=42":                  true,
		"@user.id>40":                  true,
		"@request_id=42":               true,
		"@error.code=E1":               true,
		"@\"error.code\"=E1":           true,
		"@error.\"code\"=E1":           false,
		"@items[0].sku=\"A-1\"":        true,
		"@items[-1].sku=B-2":           true,
		"@missing!=pro":                true,
		"@missing=*":                   false,
		"@user.plan=* @user.plan!=pro": false,
		"@*=B-2":                       true,
		"message:refused":              true,
		"message:Refused":              false,
		"message:~Refused":             true,
		"(service=worker OR level=error) -@user.plan=free": true,
	}
	for f, want := range cases {
		if got := matchFilter(compile(t, f, "logs"), logLine); got != want {
			t.Errorf("logs{%s} = %v, want %v", f, got, want)
		}
	}
	req := &Event{Values: map[string]any{"service": "api", "service_id": "svc_api", "http_status": float64(503), "total_duration": float64(2500),
		"path": "/checkout/pay", "host": "shop.example.com"}}
	for f, want := range map[string]bool{
		"total_duration>2s":   true,
		"total_duration>3000": false,
		"http_status>=500":    true,
		"http_status=503":     true,
		"path=/checkout/*":    true,
		"host=*.example.com":  true,
		"-path:/health":       true,
		"client_ua=*":         false,
		"client_ua!=*":        true,
	} {
		if got := matchFilter(compile(t, f, "http"), req); got != want {
			t.Errorf("http{%s} = %v, want %v", f, got, want)
		}
	}
	span := &Event{Values: map[string]any{"service": "api"}, FlatKeys: true,
		Custom: map[string]any{"http.route": "/users/:id"}, Resource: map[string]any{"service.version": "1.2"}}
	for f, want := range map[string]bool{
		"@http.route=\"/users/:id\"":     true,
		"@\"http.route\"=\"/users/:id\"": true,
		"@service.version=1.2":           true,
	} {
		if got := matchFilter(compile(t, f, "spans"), span); got != want {
			t.Errorf("spans{%s} = %v, want %v", f, got, want)
		}
	}
}

func TestHistogramQuantiles(t *testing.T) {
	h := newHist()
	for i := 1; i <= 1000; i++ {
		h.Add(float64(i))
	}
	for q, want := range map[float64]float64{0.5: 500, 0.9: 900, 0.99: 990} {
		if got := h.Quantile(q); math.Abs(got-want)/want > 0.05 {
			t.Errorf("p%v = %v, want about %v", q*100, got, want)
		}
	}
	if h.Count != 1000 || h.Sum != 500500 || h.Min != 1 || h.Max != 1000 {
		t.Errorf("exact stats = %+v", h)
	}
	// 범위가 넓어지면 scale을 낮춰 버킷 수를 지킨다.
	wide := newHist()
	wide.Add(0.001)
	wide.Add(1e9)
	if len(wide.Pos.Counts) > maxBuckets || wide.Scale >= initialScale {
		t.Errorf("wide histogram scale %d with %d buckets", wide.Scale, len(wide.Pos.Counts))
	}
	merged := newHist()
	merged.Merge(h)
	merged.Merge(wide)
	if merged.Count != 1002 || merged.Max != 1e9 || len(merged.Pos.Counts) > maxBuckets {
		t.Errorf("merged = count %d max %v buckets %d", merged.Count, merged.Max, len(merged.Pos.Counts))
	}
	if got := merged.Quantile(0.5); math.Abs(got-500)/500 > 0.25 {
		t.Errorf("merged p50 = %v", got)
	}
	neg := newHist()
	for _, v := range []float64{-10, -5, 0, 5, 10} {
		neg.Add(v)
	}
	if got := neg.Quantile(0.1); got >= 0 {
		t.Errorf("negative p10 = %v", got)
	}
}

func TestParseLogLine(t *testing.T) {
	msg, level, attrs := ParseLogLine(`{"level":"warning","message":"slow query","ms":1200}`, "stdout")
	if msg != "slow query" || level != "warn" || attrs["ms"] == nil {
		t.Errorf("structured = %q %q %v", msg, level, attrs)
	}
	if _, level, _ := ParseLogLine(`{"level":50,"msg":"boom"}`, "stdout"); level != "error" {
		t.Errorf("pino level = %q", level)
	}
	if _, level, attrs := ParseLogLine("listening on :8080", "stdout"); level != "info" || attrs != nil {
		t.Errorf("plain = %q %v", level, attrs)
	}
	if _, level, _ := ParseLogLine("starting", "stderr"); level != "error" {
		t.Errorf("stderr = %q", level)
	}
}

// fakeReader는 소스별 이벤트와 서비스별 메트릭 기록을 그대로 돌려준다.
type fakeReader struct {
	events  map[string][]*Event
	metrics map[string][]store.MetricRow
	scans   []ScanRequest
}

func (f *fakeReader) Scan(_ context.Context, req ScanRequest, fn func(*Event) bool) (string, error) {
	f.scans = append(f.scans, req)
	for _, ev := range f.events[req.Source] {
		if len(req.ServiceIDs) > 0 && !strings.Contains(strings.Join(req.ServiceIDs, ","), toText(ev.Values["service_id"])) {
			continue
		}
		if !fn(ev) {
			break
		}
	}
	return "", nil
}

func (f *fakeReader) MetricRows(_ context.Context, ids []string, from time.Time) (map[string][]store.MetricRow, error) {
	out := map[string][]store.MetricRow{}
	for _, id := range ids {
		for _, r := range f.metrics[id] {
			if r.T >= from.Unix() {
				out[id] = append(out[id], r)
			}
		}
	}
	return out, nil
}

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func httpEvent(offset time.Duration, svc, path string, status, ms float64) *Event {
	return &Event{Time: t0.Add(offset), Key: path + offset.String(), Values: map[string]any{"service": svc, "service_id": "svc_" + svc,
		"path": path, "http_status": status, "http_status_class": string(toText(status)[0]) + "xx", "total_duration": ms, "method": "GET"}}
}

func testReader() *fakeReader {
	return &fakeReader{events: map[string][]*Event{
		"http": {
			httpEvent(10*time.Second, "api", "/checkout", 503, 240),
			httpEvent(20*time.Second, "api", "/cart", 500, 85),
			httpEvent(30*time.Second, "api", "/checkout", 200, 120),
			httpEvent(70*time.Second, "api", "/checkout", 200, 100),
			httpEvent(80*time.Second, "worker", "/jobs", 200, 10),
			httpEvent(80*time.Second, "worker", "/jobs", 200, 20),
		},
	}, metrics: map[string][]store.MetricRow{
		"svc_api": {
			{T: t0.Unix(), CPU: 50, Mem: 100 << 20, MemLimit: 400 << 20, Rx: 1000, Resolution: 10, Replicas: 2},
			{T: t0.Add(10 * time.Second).Unix(), CPU: 150, Mem: 300 << 20, MemLimit: 400 << 20, Rx: 3000, Resolution: 10, Replicas: 2},
			{T: t0.Add(70 * time.Second).Unix(), CPU: 100, Mem: 200 << 20, MemLimit: 400 << 20, Rx: 500, Resolution: 10, Replicas: 2},
		},
	}}
}

func run(t *testing.T, q string, opt Options) *Result {
	t.Helper()
	if opt.From.IsZero() {
		opt.From, opt.Until, opt.Step = t0, t0.Add(2*time.Minute), time.Minute
	}
	opt.Services = testServices
	res, err := Run(context.Background(), testReader(), q, opt)
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	return res
}

func values(t *testing.T, s SeriesOut) []float64 {
	t.Helper()
	out := make([]float64, len(s.Values))
	for i, v := range s.Values {
		p := v.(*float64)
		if p == nil {
			out[i] = math.NaN()
		} else {
			out[i] = *p
		}
	}
	return out
}

func TestRunEventRollups(t *testing.T) {
	res := run(t, "http{service=api} rollup count by http_status_class", Options{})
	if len(res.Series) != 2 || res.Kind != Counter || res.Unit != "{request}" {
		t.Fatalf("result = %+v", res)
	}
	got := map[string][]float64{}
	for _, s := range res.Series {
		got[s.Labels["http_status_class"]] = values(t, s)
	}
	if g := got["5xx"]; g[0] != 2 || g[1] != 0 {
		t.Errorf("5xx = %v", g)
	}
	if g := got["2xx"]; g[0] != 1 || g[1] != 1 {
		t.Errorf("2xx = %v", g)
	}

	res = run(t, "http{service=api} rollup count | rate", Options{})
	if v := values(t, res.Series[0]); v[0] != 3.0/60 || res.Unit != "{request}/s" {
		t.Errorf("rate = %v %s", v, res.Unit)
	}

	res = run(t, "http{service=api} rollup count over 2min | rate", Options{})
	if v := values(t, res.Series[0]); v[1] != 4.0/120 {
		t.Errorf("windowed rate = %v", v)
	}

	// 숫자 없는 그룹 없는 count는 0인 시계열 하나다.
	res = run(t, "http{http_status>=599} rollup count", Options{})
	if len(res.Series) != 1 || values(t, res.Series[0])[0] != 0 {
		t.Errorf("empty count = %+v", res.Series)
	}

	res = run(t, "((http{http_status>=500} rollup count by service) / (http rollup count by service)) | to %", Options{})
	if len(res.Series) != 1 || res.Unit != "%" {
		t.Fatalf("error ratio = %+v", res)
	}
	if v := values(t, res.Series[0]); math.Abs(v[0]-200.0/3) > 1e-9 {
		t.Errorf("error ratio = %v", v)
	}

	res = run(t, "http rollup histogram(total_duration) by service | merge | p50", Options{})
	if v := values(t, res.Series[0]); math.Abs(v[0]-120)/120 > 0.05 || !math.IsNaN(v[1]) && math.Abs(v[1]-20)/20 > 0.5 {
		t.Errorf("p50 = %v", v)
	}

	res = run(t, "http rollup count_distinct(path) by service", Options{WholeRange: true, From: t0, Until: t0.Add(2 * time.Minute)})
	if res.Series[0].Labels["service"] != "api" || values(t, res.Series[0])[0] != 2 {
		t.Errorf("distinct paths = %+v", res.Series)
	}
}

func TestRunServicePushdown(t *testing.T) {
	r := testReader()
	opt := Options{From: t0, Until: t0.Add(2 * time.Minute), Step: time.Minute, Services: testServices}
	if _, err := Run(context.Background(), r, "http{service=worker method=GET} rollup count", opt); err != nil {
		t.Fatal(err)
	}
	if ids := r.scans[0].ServiceIDs; len(ids) != 1 || ids[0] != "svc_worker" {
		t.Errorf("pushdown = %v", ids)
	}
}

func TestRunRowsPaging(t *testing.T) {
	opt := Options{Limit: 4}
	res := run(t, "http", opt)
	if res.ResultType != "rows" || len(res.Rows) != 4 || res.OlderCursor == "" {
		t.Fatalf("first page = %+v", res)
	}
	if res.Rows[0]["path"] != "/jobs" || res.Rows[3]["path"] != "/checkout" {
		t.Errorf("first page order = %v", res.Rows)
	}
	older := run(t, "http", Options{Limit: 4, Before: res.OlderCursor, From: t0, Until: t0.Add(2 * time.Minute)})
	if len(older.Rows) != 2 || older.OlderCursor != "" || older.Rows[1]["http_status"] != float64(503) {
		t.Errorf("second page = %+v", older.Rows)
	}
	newer := run(t, "http", Options{After: makeCursor(t0.Add(30*time.Second).UnixNano(), 1), From: t0, Until: t0.Add(2 * time.Minute)})
	if len(newer.Rows) != 3 || newer.Rows[0]["path"] != "/checkout" {
		t.Errorf("after page = %+v", newer.Rows)
	}
	again := run(t, "http", Options{After: newer.NewerCursor, From: t0, Until: t0.Add(2 * time.Minute)})
	if len(again.Rows) != 0 {
		t.Errorf("after the newest = %+v", again.Rows)
	}
	cols := run(t, "http{service=worker}", Options{Columns: []string{"timestamp", "total_duration"}, From: t0, Until: t0.Add(2 * time.Minute)})
	if len(cols.Rows[0]) != 2 {
		t.Errorf("columns = %v", cols.Rows[0])
	}
}

func TestRunMetrics(t *testing.T) {
	res := run(t, "metric aven.cpu.time | rate", Options{})
	// 첫 분: (0.5 + 1.5) 코어 × 10초 = 20 CPU초 / 60초
	if v := values(t, res.Series[0]); math.Abs(v[0]-20.0/60) > 1e-9 || math.Abs(v[1]-10.0/60) > 1e-9 {
		t.Errorf("cpu cores = %v", v)
	}
	res = run(t, "metric aven.memory.usage{service=api} rollup max | to MiB", Options{})
	if v := values(t, res.Series[0]); v[0] != 300 || v[1] != 200 || res.Unit != "MiB" {
		t.Errorf("memory = %v %s", v, res.Unit)
	}
	res = run(t, "metric aven.network.rx", Options{})
	if v := values(t, res.Series[0]); v[0] != 2000 || v[1] != 500 {
		t.Errorf("rx deltas = %v", v)
	}
	res = run(t, "((metric aven.memory.usage) / (metric aven.memory.limit)) | to %", Options{})
	if v := values(t, res.Series[0]); v[1] != 50 {
		t.Errorf("memory utilization = %v", v)
	}
	res = run(t, "metric aven.memory.usage{service=worker}", Options{})
	if len(res.Series) != 0 {
		t.Errorf("worker has no metrics: %+v", res.Series)
	}
}

func TestRunScalarAndSeriesLimit(t *testing.T) {
	res := run(t, "2 GiB / 512 MiB", Options{})
	if res.ResultType != "scalar" || *res.Value != 4 || res.Unit != "" {
		t.Errorf("scalar = %+v", res)
	}
	r := &fakeReader{events: map[string][]*Event{}}
	for i := range MaxSeries + 1 {
		r.events["http"] = append(r.events["http"], httpEvent(time.Second, "api", "/p"+toText(float64(i)), 200, 1))
	}
	_, err := Run(context.Background(), r, "http rollup count by path", Options{From: t0, Until: t0.Add(time.Minute), Services: testServices})
	if d := diagnosticsOf(t, err); d[0].Code != "E_SERIES_LIMIT" {
		t.Errorf("series limit = %v", err)
	}
}

func TestChooseGrid(t *testing.T) {
	g, _ := chooseGrid(Options{From: t0, Until: t0.Add(time.Hour)}, false)
	if g.step != 30*time.Second {
		t.Errorf("1h step = %s", g.step)
	}
	g, _ = chooseGrid(Options{From: t0, Until: t0.Add(time.Hour)}, true)
	if g.step != time.Minute {
		t.Errorf("metric step = %s", g.step)
	}
	g, _ = chooseGrid(Options{From: t0, Until: t0.Add(30 * 24 * time.Hour)}, false)
	if g.step != 3*time.Hour {
		t.Errorf("30d step = %s", g.step)
	}
	if _, err := chooseGrid(Options{From: t0, Until: t0.Add(7 * 24 * time.Hour), Step: time.Second}, false); err == nil {
		t.Error("too many steps accepted")
	}
}
