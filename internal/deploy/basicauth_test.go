package deploy

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/agent"
	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/edge"
	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// routeHub는 원격 노드가 받은 라우트를 기억하는 nodesHub다.
type routeHub struct {
	*nodesHub
	routes []proxy.Route
}

func (h *routeHub) CallStream(ctx context.Context, id, op string, req, res any, out func(json.RawMessage)) error {
	if op == agentprotocol.OpProxyApply {
		h.routes = req.(agentprotocol.ProxyRequest).Routes
	}
	return h.nodesHub.CallStream(ctx, id, op, req, res, out)
}

type edgeSink struct{}

func (edgeSink) Configure(map[string]edge.Policy) {}

// caddyJSON은 라우트로 만든 Caddy 설정이다(엣지 엔진이 붙은 노드).
func caddyJSON(t *testing.T, rs []proxy.Route) string {
	t.Helper()
	c := proxy.New(proxy.Config{TLS: proxy.TLSAuto})
	c.SetEdge(edgeSink{})
	b, err := c.Build(rs)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// authFixture는 로컬과 원격 노드에 replica가 있는 서비스에 보호된 도메인 doms를 붙인다.
func authFixture(t *testing.T, doms []store.Domain) (f *scaleFixture, local *[]proxy.Route, hub *routeHub) {
	t.Helper()
	f = newScaleFixture(t)
	local = &[]proxy.Route{}
	f.m.localProxy = func(_ context.Context, rs []proxy.Route) error { *local = rs; return nil }
	hub = &routeHub{nodesHub: f.m.Agents.(*nodesHub)}
	f.m.Agents = hub
	f.m.Cfg.ExternalUpstreams = []string{"grafana-1:3000"}
	f.in.Domains = doms
	if err := f.st.UpdateInstanceConfig(context.Background(), f.in); err != nil {
		t.Fatal(err)
	}
	f.live(t)
	return f, local, hub
}

func protectedDomains(user string) []store.Domain {
	ba := func() *store.BasicAuth { return &store.BasicAuth{Username: user, HasPassword: true} }
	port := 3000
	return []store.Domain{
		{Host: "web.example.com", Kind: "custom", BasicAuth: ba(), Paths: []store.PathRule{{Path: "/api/*", TargetPort: &port}, {Path: "/healthz"}}},
		{Host: "web.aven.example.com", Kind: "generated", BasicAuth: ba()},
		{Host: "*.wild.example.com", Kind: "custom", BasicAuth: ba()},
		{Host: "plain.example.com", Kind: "custom", TLS: "off", BasicAuth: ba()},
		{Host: "old.example.com", Kind: "custom", BasicAuth: ba(), Redirect: &store.Redirect{To: "secret-target.example.net"}},
		{Host: "dash.example.com", Kind: "custom", BasicAuth: ba(), Upstream: "grafana-1:3000"},
		{Host: "dash2.example.com", Kind: "custom", BasicAuth: ba(), Upstream: "grafana-1:3000", UpstreamPaths: []string{"/api/v1"}},
	}
}

// 해시가 없거나 쓸 수 없으면 어떤 노드·경로에서도 보호 없이 열리지 않는다.
func TestBasicAuthWithoutUsableHashIsNeverServed(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, user, hash string }{
		{"missing hash", "admin", ""},
		{"corrupt hash", "admin", "not-a-bcrypt-hash"},
		{"empty username", "", "$2a$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234"},
		{"username the agent refuses", "a b", "$2a$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234"},
	} {
		for _, mode := range []string{"live", "edge", "sleeping"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				doms := protectedDomains(tc.user)
				f, local, hub := authFixture(t, doms)
				if tc.hash != "" {
					for _, d := range doms {
						f.st.SetSetting(ctx, store.DomainAuthKey(f.in.ID, d.Host), tc.hash)
					}
				}
				switch mode {
				case "edge":
					s, _ := f.st.GetEdgeSettings(ctx, f.in.ID)
					s.CDN.Enabled = true
					if err := f.st.SaveEdgeSettings(ctx, f.in.ID, s); err != nil {
						t.Fatal(err)
					}
				case "sleeping":
					f.m.Cfg.WakeAddr = proxy.WakeDial
					f.st.SetInstanceStatus(ctx, f.in.ID, store.InstSleeping, nil)
				}
				if err := f.m.SyncProxy(ctx); err != nil {
					t.Fatal(err)
				}
				nodes := map[string][]proxy.Route{"local": *local, "remote": hub.routes}
				for node, rs := range nodes {
					if node == "remote" && mode == "sleeping" {
						continue // 잠든 서비스는 주 노드에만 라우트가 있다
					}
					var hosts []string
					for _, r := range rs {
						hosts = append(hosts, r.Hosts[0])
						if r.Path == "" && r.Auth == nil {
							t.Errorf("%s: %s published without auth", node, r.Hosts[0])
						}
					}
					for _, d := range doms {
						if d.Upstream == "" && !slices.Contains(hosts, d.Host) {
							t.Errorf("%s: %s must stay routed (a wildcard of another service could catch it)", node, d.Host)
						}
					}
					s := caddyJSON(t, rs)
					// WakeDial은 인증서 확인(ask) 서버도 쓰므로 스트림 설정이 붙은 서비스 라우트만 본다.
					for _, open := range []string{"aven-web-", "grafana-1", "secret-target", `"stream_close_delay"`, proxy.EdgeSocket} {
						if strings.Contains(s, open) {
							t.Errorf("%s: %q reachable without a usable password: %s", node, open, s)
						}
					}
					if !strings.Contains(s, `"status_code":503`) {
						t.Errorf("%s: no 503 for the locked host: %s", node, s)
					}
					if tc.hash == "not-a-bcrypt-hash" && strings.Contains(s, tc.hash) {
						t.Errorf("%s: corrupt hash leaked into the config", node)
					}
				}
				// 라우트 하나라도 거부되면 agent는 전체를 거부하고 예전(열린) 설정을 유지한다.
				if err := agent.ValidateRoutes(hub.routes); err != nil {
					t.Errorf("agent refuses the whole route set: %v", err)
				}
			})
		}
	}
}

// 해시를 읽지 못해도(DB 오류) 열지 않는다.
func TestBasicAuthUnreadableHashFailsClosed(t *testing.T) {
	doms := []store.Domain{{Host: "web.example.com", Kind: "custom", BasicAuth: &store.BasicAuth{Username: "admin", HasPassword: true}}}
	f, _, _ := authFixture(t, doms)
	h, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	f.st.SetSetting(context.Background(), store.DomainAuthKey(f.in.ID, "web.example.com"), string(h))
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // GetSetting이 오류를 돌려준다
	rt := f.m.hostRoute(ctx, f.in, doms[0])
	if rt.Auth == nil {
		t.Fatal("host published without auth after a read error")
	}
	rt.Upstreams = []string{"aven-web-abcdefgh-1:80"}
	if s := caddyJSON(t, []proxy.Route{rt}); strings.Contains(s, "aven-web-") {
		t.Fatalf("container reachable: %s", s)
	}
}

// 정상 해시와 보호하지 않은 도메인은 예전처럼 그대로 나간다.
func TestBasicAuthUsableHashIsPublishedUnchanged(t *testing.T) {
	ctx := context.Background()
	f, local, hub := authFixture(t, []store.Domain{
		{Host: "web.example.com", Kind: "custom", BasicAuth: &store.BasicAuth{Username: "admin", HasPassword: true}},
		{Host: "open.example.com", Kind: "custom"},
	})
	h, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	f.st.SetSetting(ctx, store.DomainAuthKey(f.in.ID, "web.example.com"), string(h))
	f.m.SyncProxy(ctx)
	for node, rs := range map[string][]proxy.Route{"local": *local, "remote": hub.routes} {
		if len(rs) != 2 {
			t.Fatalf("%s: %+v", node, rs)
		}
		for _, r := range rs {
			switch r.Hosts[0] {
			case "web.example.com":
				if r.Auth == nil || r.Auth.User != "admin" || r.Auth.Hash != string(h) {
					t.Errorf("%s: auth %+v", node, r.Auth)
				}
			default:
				if r.Auth != nil {
					t.Errorf("%s: unprotected host got auth", node)
				}
			}
		}
	}
}
