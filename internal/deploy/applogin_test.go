package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/applogin"
	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
)

func TestSyncProxyCarriesAppLogin(t *testing.T) {
	ctx := context.Background()
	f := newScaleFixture(t)
	var got []proxy.Route
	f.m.localProxy = func(_ context.Context, rs []proxy.Route) error { got = rs; return nil }
	f.live(t)
	in, _ := f.st.GetInstance(ctx, f.in.ID)
	in.Domains[0].Login = &store.DomainLogin{Enabled: true, PublicPaths: []string{"/hooks/*"}, IdentityHeaders: true}
	in.Domains[0].Paths = []store.PathRule{{Path: "/api/*"}}
	if err := f.st.UpdateInstanceConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	f.m.SyncProxy(ctx)
	if len(got) != 2 || got[0].AppLogin == nil || !got[0].AppLogin.Identity || got[0].AppLogin.PublicPaths[0] != "/hooks/*" {
		t.Fatalf("live routes: %+v", got)
	}
	// 잠든 서비스도 로그인을 거친 뒤에 깨운다.
	f.m.Cfg.WakeAddr = proxy.WakeDial
	d, _ := f.st.GetInstance(ctx, f.in.ID)
	f.st.SetInstanceStatus(ctx, d.ID, store.InstSleeping, d.CurrentDeploymentID)
	f.m.SyncProxy(ctx)
	if len(got) != 1 || got[0].Upstreams[0] != proxy.WakeDial || got[0].AppLogin == nil {
		t.Fatalf("sleeping route: %+v", got)
	}
}

// 옛 agent에는 보호된 호스트를 공개하지 않고 잠가서 보내고, 업그레이드되면 다음 sync에서 바로 푼다.
func TestApplyRemoteProxyLocksAppLoginOnOldAgent(t *testing.T) {
	ctx := context.Background()
	const N = "nod_ccccccccccccc"
	routes := []proxy.Route{
		{Hosts: []string{"a.example.org"}, Upstreams: []string{"aven-web-abcdefgh-1:8080"}, AppLogin: &proxy.AppLogin{}, CheckToken: "0123456789abcdef0123456789abcdef",
			ACMERelay: &proxy.ACMERelay{Self: "a", Next: "b"}},
		{Hosts: []string{"b.example.org"}, Upstreams: []string{"aven-web-abcdefgh-1:8080"}},
	}
	hub := &proxyHub{old: true}
	m := &Manager{Agents: hub}
	if err := m.applyRemoteProxy(ctx, N, routes); err != nil {
		t.Fatal(err)
	}
	last := hub.calls[len(hub.calls)-1]
	if last[0].AppLogin != nil || last[0].Auth == nil || last[1].Auth != nil {
		t.Fatalf("old agent: %+v", last)
	}
	for _, c := range hub.calls {
		if c[0].AppLogin == nil && c[0].Auth == nil {
			t.Fatal("the protected host was sent without protection")
		}
	}
	if routes[0].AppLogin == nil || routes[0].Auth != nil {
		t.Fatal("caller's routes were modified")
	}
	hub.old, hub.calls = false, nil
	if err := m.applyRemoteProxy(ctx, N, routes); err != nil || len(hub.calls) != 1 || hub.calls[0][0].AppLogin == nil {
		t.Fatalf("after upgrade: %v %+v", err, hub.calls)
	}
}

func TestAppLoginNodeAndSupport(t *testing.T) {
	ctx := context.Background()
	f := newScaleFixture(t)
	f.live(t)
	call := applogin.Call{Action: applogin.ActionCheck, Domain: "web.example.com", Host: "web.example.com"}
	if _, err := f.m.AppLoginNode(ctx, f.rid, call); err == nil {
		t.Error("answered without a backend")
	}
	f.m.SetAppLogin(func(context.Context, applogin.Call) (applogin.Reply, error) {
		return applogin.Reply{Result: applogin.ResultAllow}, nil
	})
	if r, err := f.m.AppLoginNode(ctx, f.rid, call); err != nil || r.Result != applogin.ResultAllow {
		t.Errorf("serving node: %v %v", r, err)
	}
	if _, err := f.m.AppLoginNode(ctx, "nod_other", call); err == nil {
		t.Error("answered a node that does not serve the domain")
	}
	call.Domain = "unknown.example.com"
	if _, err := f.m.AppLoginNode(ctx, f.rid, call); err == nil {
		t.Error("unknown domain")
	}
	f.m.SetAppLogin(func(context.Context, applogin.Call) (applogin.Reply, error) {
		return applogin.Reply{}, errors.New("sqlite: secret detail")
	})
	call.Domain = "web.example.com"
	if _, err := f.m.AppLoginNode(ctx, f.rid, call); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("internal error: %v", err)
	}

	if err := f.m.AppLoginSupported(ctx, store.LocalNodeID); err == nil {
		t.Error("local node without a wake handler")
	}
	if err := f.m.AppLoginSupported(ctx, f.rid); err == nil || !strings.Contains(err.Error(), "upgrade") {
		t.Errorf("old agent: %v", err)
	}
	if err := f.st.SetNodeInfo(ctx, f.rid, store.NodeAddress{}, store.NodeInfo{AppLogin: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.m.AppLoginSupported(ctx, f.rid); err != nil {
		t.Errorf("new agent: %v", err)
	}
	f.m.Agents = &nodesHub{nodes: map[string]*fakeNode{}}
	if err := f.m.AppLoginSupported(ctx, f.rid); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Errorf("offline: %v", err)
	}
}

type replyHub struct {
	proxyHub
	last agentprotocol.Message
}

func (h *replyHub) Reply(_ context.Context, _ string, m agentprotocol.Message) error {
	h.last = m
	return nil
}

func TestHandleAgentAppLoginRequest(t *testing.T) {
	f := newScaleFixture(t)
	f.live(t)
	hub := &replyHub{}
	f.m.Agents = hub
	f.m.SetAppLogin(func(_ context.Context, c applogin.Call) (applogin.Reply, error) {
		return applogin.Reply{Result: applogin.ResultAllow, User: applogin.User{ID: c.Token}}, nil
	})
	p, _ := json.Marshal(applogin.Call{Action: applogin.ActionCheck, Domain: "web.example.com", Host: "web.example.com", Token: "t"})
	f.m.HandleAgentRequest(f.rid, agentprotocol.Message{ID: "1", Operation: agentprotocol.OpAppLogin, Payload: p})
	var r applogin.Reply
	if json.Unmarshal(hub.last.Payload, &r); hub.last.Error != "" || r.Result != applogin.ResultAllow || r.User.ID != "t" {
		t.Fatalf("%+v", hub.last)
	}
	f.m.HandleAgentRequest("nod_other", agentprotocol.Message{ID: "2", Operation: agentprotocol.OpAppLogin, Payload: p})
	if hub.last.Error == "" {
		t.Fatal("another node got an answer")
	}
}

func TestWakeHandlerAnswersLoginChecks(t *testing.T) {
	m := &Manager{HTTPLogs: NewHTTPLogHub(10)}
	h := m.WakeHandler()
	check := func() int {
		r := httptest.NewRequest(http.MethodGet, "http://"+applogin.Host+applogin.CheckPath, nil)
		for k, v := range map[string]string{applogin.HeaderHost: "a.example.com", applogin.HeaderDomain: "a.example.com", applogin.HeaderMethod: "POST", applogin.HeaderURI: "/", applogin.HeaderScheme: "https"} {
			r.Header.Set(k, v)
		}
		r.AddCookie(&http.Cookie{Name: applogin.SessionCookie, Value: strings.Repeat("A", 43)})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := check(); c != 503 {
		t.Fatalf("before the API server is ready: %d", c)
	}
	m.SetAppLogin(func(context.Context, applogin.Call) (applogin.Reply, error) {
		return applogin.Reply{Result: applogin.ResultAllow}, nil
	})
	if c := check(); c != 204 {
		t.Fatalf("allowed: %d", c)
	}
}
