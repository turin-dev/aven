package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
)

func TestAvenQLRoutes(t *testing.T) {
	f, h := authServer(t)
	ctx, auth := f.ctx, withBearer("legacy-token")
	web, err := f.st.GetInstanceFor(ctx, f.web.ID, f.prod.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.st.InsertMetrics(ctx, web.ID, []store.MetricRow{{T: now.Add(-2 * time.Minute).Unix(), Mem: 64 << 20, Resolution: 10, Replicas: 1}}))
	f.mgr.HTTPLogs = deploy.NewHTTPLogHub(10)
	f.mgr.HTTPLogs.SetHosts(map[string]string{"app.acme.dev": web.ID})
	f.mgr.HTTPLogs.Add(proxy.AccessLog{T: now.Add(-time.Minute).Format(time.RFC3339Nano), Method: "GET", Host: "app.acme.dev", Path: "/x", Status: 502, DurationMS: 12})
	f.mgr.HTTPLogs.Add(proxy.AccessLog{T: now.Add(-time.Minute).Format(time.RFC3339Nano), Method: "GET", Host: "app.acme.dev", Path: "/ok", Status: 200, DurationMS: 3})
	_, err = f.st.AddNetworkLog(ctx, &store.NetworkLog{EnvironmentID: f.prod.ID, ServiceID: f.web.ID, Kind: "dns", RecordedAt: now.Add(-time.Minute),
		Data: json.RawMessage(`{"qname":"api.example.com.","qtype":"A","rcode":"NXDOMAIN","zone":"external","status":"failed","duration_ms":3}`)})
	must(err)
	_, err = f.st.AddNetworkLog(ctx, &store.NetworkLog{EnvironmentID: f.prod.ID, ServiceID: f.web.ID, Kind: "network", RecordedAt: now.Add(-time.Minute),
		Data: json.RawMessage(`{"direction":"egress","protocol":"tcp","peer":"db","peer_kind":"service","dst_port":5432,"status":"refused","bytes_sent":10,"bytes_received":5}`)})
	must(err)
	start := now.Add(-time.Minute)
	must(f.st.InsertTraceSpans(ctx, []store.TraceSpan{
		{TraceID: "t1", SpanID: "s1", ProjectID: f.p.ID, EnvironmentID: f.prod.ID, ServiceID: f.web.ID, Name: "GET /x", Kind: "server", Status: "error",
			Component: "service", StartTime: start, EndTime: start.Add(50 * time.Millisecond), Attributes: map[string]any{"http.route": "/x", "http.host": "app.acme.dev"}},
		{TraceID: "t1", SpanID: "s2", ParentSpanID: "s1", ProjectID: f.p.ID, EnvironmentID: f.prod.ID, ServiceID: f.db.ID, Name: "SELECT", Kind: "client", Status: "ok",
			Component: "service", StartTime: start.Add(time.Millisecond), EndTime: start.Add(80 * time.Millisecond)},
	}))

	base := "/api/environments/" + f.prod.ID + "/avenql/"
	post := func(path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return req(h, "POST", base+path, body, auth)
	}
	type result struct {
		ResultType string `json:"resultType"`
		Unit       string `json:"unit"`
		Series     []struct {
			Labels map[string]string `json:"labels"`
			Values []*float64        `json:"values"`
		} `json:"series"`
		Rows []map[string]any `json:"rows"`
	}
	query := func(body string) result {
		t.Helper()
		w := post("query", body)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
		return decodeBody[result](t, w)
	}
	lastValue := func(r result) float64 {
		t.Helper()
		if len(r.Series) == 0 {
			t.Fatalf("no series: %+v", r)
		}
		for i := len(r.Series[0].Values) - 1; i >= 0; i-- {
			if v := r.Series[0].Values[i]; v != nil && *v != 0 {
				return *v
			}
		}
		return 0
	}

	mem := query(`{"query":"metric aven.memory.usage | sum by service | to MiB","since":"10m"}`)
	if mem.ResultType != "series" || mem.Unit != "MiB" || mem.Series[0].Labels["service"] != "web" || lastValue(mem) != 64 {
		t.Errorf("memory = %+v", mem)
	}
	reqs := query(`{"query":"http{service=web http_status>=500}"}`)
	if len(reqs.Rows) != 1 || reqs.Rows[0]["path"] != "/x" || reqs.Rows[0]["service"] != "web" {
		t.Errorf("failed requests = %+v", reqs.Rows)
	}
	dns := query(`{"query":"dns{rcode=NXDOMAIN} rollup count by domain","step":"0"}`)
	if len(dns.Series) != 1 || dns.Series[0].Labels["domain"] != "example.com" || *dns.Series[0].Values[0] != 1 {
		t.Errorf("dns = %+v", dns)
	}
	flows := query(`{"query":"flows{dropped=true dst_port=5432}","columns":["peer","byte_count"]}`)
	if len(flows.Rows) != 1 || flows.Rows[0]["peer"] != "db" || flows.Rows[0]["byte_count"] != float64(15) {
		t.Errorf("flows = %+v", flows.Rows)
	}
	traces := query(`{"query":"traces{service=db}"}`)
	if len(traces.Rows) != 1 || traces.Rows[0]["root_service"] != "web" || traces.Rows[0]["root_path"] != "/x" || traces.Rows[0]["span_count"] != float64(2) {
		t.Errorf("traces = %+v", traces.Rows)
	}
	p99 := query(`{"query":"spans{@http.route=/x} rollup histogram(duration) | p99","step":"0"}`)
	if v := lastValue(p99); v < 45 || v > 55 {
		t.Errorf("span p99 = %v", v)
	}

	// 오류 위치는 바이트가 아니라 글자 단위다.
	w := post("check", `{"query":"logs{서비스=api}"}`)
	var body struct {
		Code        string `json:"code"`
		Diagnostics []struct {
			Start, End int
			Fix        *struct{ Query string }
		}
	}
	if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Code != "E_FILTER_SYNTAX" || body.Diagnostics[0].Start != 5 {
		t.Errorf("check error: %d %s", w.Code, w.Body)
	}
	w = post("check", `{"query":"http rollup count by service | rate"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"unit":"{request}/s"`) {
		t.Errorf("check: %d %s", w.Code, w.Body)
	}
	if w := post("query", `{"query":"http","since":"yesterday"}`); w.Code != 400 {
		t.Errorf("bad since: %d", w.Code)
	}
	w = req(h, "GET", base+"schema", "", auth)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"services":["db","other","web"]`) || !strings.Contains(w.Body.String(), "aven.cpu.time") {
		t.Errorf("schema: %d %.400s", w.Code, w.Body)
	}
}

// 기간 뒤에 배포가 avenqlMaxDeployments개보다 많아도 기간 안에 돌던 배포를 읽는다.
func TestAvenQLDeploymentsBeforeNewerOnes(t *testing.T) {
	f, _ := authServer(t)
	ctx := f.ctx
	web, err := f.st.GetInstanceFor(ctx, f.web.ID, f.prod.ID)
	if err != nil {
		t.Fatal(err)
	}
	old := &store.Deployment{ServiceID: f.web.ID, EnvironmentID: f.prod.ID, InstanceID: web.ID, Trigger: "manual"}
	if err := f.st.CreateDeployment(ctx, old); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	until := time.Now()
	time.Sleep(2 * time.Millisecond)
	for range avenqlMaxDeployments + 1 {
		if err := f.st.CreateDeployment(ctx, &store.Deployment{ServiceID: f.web.ID, EnvironmentID: f.prod.ID, InstanceID: web.ID, Trigger: "manual"}); err != nil {
			t.Fatal(err)
		}
	}
	rd, err := f.srv.newAvenqlReader(ctx, f.prod)
	if err != nil {
		t.Fatal(err)
	}
	deps, err := rd.deployments(ctx, web, until.Add(-time.Hour), until)
	if err != nil || len(deps) != 1 || deps[0].ID != old.ID {
		t.Fatalf("deployments before %s = %v, %v; want only %s", until, deps, err, old.ID)
	}
}
