package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

// portHub는 port.free를 받는 agent다. busy 포트는 쓰는 중이라고 답하고, old면 작업을 모른다고 거부한다.
type portHub struct {
	old    bool
	busy   map[int]bool
	probed []int
}

func (h *portHub) Online(string) bool { return true }
func (h *portHub) Reply(context.Context, string, agentprotocol.Message) error {
	return nil
}
func (h *portHub) CallStream(_ context.Context, _, op string, req, res any, _ func(json.RawMessage)) error {
	if op != agentprotocol.OpPortFree || h.old {
		return &agentErr{`operation "` + op + `" is not allowed`}
	}
	p := req.(agentprotocol.PortFreeRequest).Port
	h.probed = append(h.probed, p)
	return setResult(res, agentprotocol.PortFreeResult{Free: !h.busy[p]})
}

func tcpFixture(t *testing.T) (*Manager, *store.Store, func(name string, addr store.NodeAddress) *store.Node) {
	t.Helper()
	ctx := context.Background()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := &Manager{Store: st, Cfg: Config{TCPPortMin: 20000, TCPPortMax: 20010, BaseDomain: "aven.example.com"}}
	mkNode := func(name string, addr store.NodeAddress) *store.Node {
		st.CreateJoinToken(ctx, "h-"+name, name, time.Now().Add(time.Hour), store.NodeTraits{})
		n, err := st.ConsumeJoinToken(ctx, "h-"+name, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetNodeInfo(ctx, n.ID, addr, store.NodeInfo{}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	return m, st, mkNode
}

func TestAllocateTCPPortRemoteProbe(t *testing.T) {
	ctx := context.Background()
	m, st, mkNode := tcpFixture(t)
	v6 := "2001:db8::1"
	n := mkNode("us", store.NodeAddress{IPv6: &v6})
	// 20000은 다른 인스턴스가 이미 가졌다(DB), 20001·20002는 노드에서 쓰는 중이다(port.free).
	p := &store.Project{Name: "acme"}
	env, err := st.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	sv := &store.Service{ProjectID: p.ID, Name: "db", SourceType: "image"}
	if err := st.CreateService(ctx, sv); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateInstance(ctx, &store.Instance{ServiceID: sv.ID, EnvironmentID: env.ID, Spec: store.Spec{TCPProxy: &store.TCPProxy{ContainerPort: 5432, PublicPort: 20000}}}); err != nil {
		t.Fatal(err)
	}
	hub := &portHub{busy: map[int]bool{20001: true, 20002: true}}
	m.Agents = hub
	got, err := m.AllocateTCPPortFor(ctx, n.ID)
	if err != nil || got != 20003 {
		t.Fatalf("allocate: %d %v (probed %v)", got, err, hub.probed)
	}
	if len(hub.probed) != 3 || hub.probed[0] != 20001 {
		t.Fatalf("probed: %v", hub.probed)
	}
	// 옛 agent: 확인 없이 첫 빈 후보
	m.Agents = &portHub{old: true}
	if got, err := m.AllocateTCPPortFor(ctx, n.ID); err != nil || got != 20001 {
		t.Fatalf("old agent: %d %v", got, err)
	}
	// 범위 전체가 쓰는 중
	all := map[int]bool{}
	for p := 20000; p <= 20010; p++ {
		all[p] = true
	}
	m.Agents = &portHub{busy: all}
	if _, err := m.AllocateTCPPortFor(ctx, n.ID); err == nil {
		t.Fatal("allocated a busy port")
	}
	// 로컬 노드는 직접 bind해 본다
	ln, err := net.Listen("tcp", "127.0.0.1:20001")
	if err == nil {
		defer ln.Close()
		m.Cfg.ProxyBind = "127.0.0.1"
		if got, err := m.AllocateTCPPortFor(ctx, store.LocalNodeID); err != nil || got == 20000 || got == 20001 {
			t.Fatalf("local: %d %v", got, err)
		}
	}
}

func TestTCPProxyEndpoint(t *testing.T) {
	ctx := context.Background()
	m, st, mkNode := tcpFixture(t)
	t.Setenv("AVEN_INGRESS_MODE", "")
	v6, v4 := "2001:db8::1", "203.0.113.9"
	us := mkNode("us", store.NodeAddress{IPv6: &v6})
	dual := mkNode("dual", store.NodeAddress{IPv6: &v6, IPv4: &v4})
	kr := mkNode("remote", store.NodeAddress{})
	tun := mkNode("tun", store.NodeAddress{IPv4: &v4})
	if err := st.SetNodeIngress(ctx, tun.ID, store.NodeIngress{IngressMode: store.IngressCloudflareTunnel}); err != nil {
		t.Fatal(err)
	}
	on := func(id string) *store.Instance { return &store.Instance{NodeID: id} }
	check := func(name string, in *store.Instance, wantHost string, wantOK bool) {
		t.Helper()
		h, ok := m.TCPProxyEndpoint(ctx, in)
		if h != wantHost || ok != wantOK {
			t.Errorf("%s: %q %v, want %q %v", name, h, ok, wantHost, wantOK)
		}
		if m.TCPProxyHostFor(ctx, in) != wantHost {
			t.Errorf("%s: TCPProxyHostFor differs", name)
		}
	}
	// 로컬: 지금 운영과 같은 설정(AVEN_TCP_PROXY_DOMAIN 없음) → AVEN_BASE_DOMAIN 그대로
	check("local default", on(store.LocalNodeID), "aven.example.com", true)
	check("nil instance", nil, "aven.example.com", true)
	check("us (IPv6 only)", on(us.ID), v6, true)
	check("dual (IPv6 first)", on(dual.ID), v6, true)
	check("remote (no address)", on(kr.ID), "", false)
	check("tunnel", on(tun.ID), "", false)

	// 노드 tcp_hostname이 있으면 그것이 먼저다(원격). 로컬은 AVEN_TCP_PROXY_DOMAIN이 우선.
	if err := st.SetNodeIngress(ctx, us.ID, store.NodeIngress{TCPHostname: "tcp-us.example.com"}); err != nil {
		t.Fatal(err)
	}
	check("us tcp_hostname", on(us.ID), "tcp-us.example.com", true)
	if err := st.SetNodeIngress(ctx, kr.ID, store.NodeIngress{TCPHostname: "tcp-kr.example.com"}); err != nil {
		t.Fatal(err)
	}
	check("remote tcp_hostname without public IP", on(kr.ID), "", false)
	if err := st.SetNodeIngress(ctx, store.LocalNodeID, store.NodeIngress{TCPHostname: "tcp-main.example.com"}); err != nil {
		t.Fatal(err)
	}
	check("local tcp_hostname", on(store.LocalNodeID), "tcp-main.example.com", true)
	m.Cfg.TCPProxyDomain = "env.example.com"
	check("local env wins", on(store.LocalNodeID), "env.example.com", true)
	t.Setenv("AVEN_INGRESS_MODE", store.IngressCloudflareTunnel)
	check("local tunnel (env)", on(store.LocalNodeID), "", false)
}

// tcpHub records tcpproxy.ensure requests; old refuses allow_cidrs like an agent built before it.
type tcpHub struct {
	old  bool
	reqs []agentprotocol.TCPProxyRequest
}

func (h *tcpHub) Online(string) bool                                         { return true }
func (h *tcpHub) Reply(context.Context, string, agentprotocol.Message) error { return nil }
func (h *tcpHub) CallStream(_ context.Context, _, op string, req, _ any, _ func(json.RawMessage)) error {
	r := req.(agentprotocol.TCPProxyRequest)
	if h.old && len(r.AllowCIDRs) > 0 {
		return &agentErr{`invalid payload: json: unknown field "allow_cidrs"`}
	}
	h.reqs = append(h.reqs, r)
	return nil
}

func TestTCPAllowRemote(t *testing.T) {
	m, _, _ := tcpFixture(t)
	req := agentprotocol.TCPProxyRequest{InstanceID: "ins_abcd", AllowCIDRs: []string{"10.0.0.0/8"}}

	m.Agents = &tcpHub{old: true}
	err := m.tcpEnsureRemote(context.Background(), "nod_x", req)
	if !errors.Is(err, node.ErrTCPAllowUnsupported) {
		t.Fatalf("old agent with a list: %v, want ErrTCPAllowUnsupported", err)
	}
	if got := m.Agents.(*tcpHub).reqs; len(got) != 0 {
		t.Fatalf("an open proxy was requested as a fallback: %+v", got)
	}
	// An old agent still serves proxies without a list.
	if err := m.tcpEnsureRemote(context.Background(), "nod_x", agentprotocol.TCPProxyRequest{InstanceID: "ins_abcd"}); err != nil {
		t.Fatalf("old agent without a list: %v", err)
	}

	hub := &tcpHub{}
	m.Agents = hub
	if err := m.tcpEnsureRemote(context.Background(), "nod_x", req); err != nil || len(hub.reqs) != 1 || hub.reqs[0].AllowCIDRs[0] != "10.0.0.0/8" {
		t.Fatalf("new agent: %v %+v", err, hub.reqs)
	}
}

func TestSyncTCPUsesCanonicalForwarder(t *testing.T) {
	ctx := context.Background()
	f := newScaleFixture(t)
	target, err := f.m.Load(ctx, f.in.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.in.TCPProxy = &store.TCPProxy{PublicPort: 25001, ContainerPort: 5432}
	old := "keel-tcp-" + strings.TrimPrefix(f.in.ID, "ins_")
	f.local.run(old)
	if err := f.m.syncTCPOn(ctx, target, f.in, store.LocalNodeID, true); err != nil {
		t.Fatal(err)
	}
	name := tcpName(f.in.ID)
	if f.log.index("local:run:"+name) < 0 || !f.local.running[old] {
		t.Fatalf("unexpected forwarder selection: %v", f.log.list())
	}
	// The fake reports a running container without ownership labels at the canonical name.
	for _, want := range []bool{true, false} {
		if err := f.m.syncTCPOn(ctx, target, f.in, store.LocalNodeID, want); err == nil || !f.local.running[name] {
			t.Fatalf("accepted unowned container (want=%v): %v", want, err)
		}
	}
}

func TestTCPAllowForUsesDefault(t *testing.T) {
	m := &Manager{Cfg: Config{TCPAllowDefault: []string{"192.0.2.0/24"}}}
	if got := m.TCPAllowFor(&store.TCPProxy{}); len(got) != 1 || got[0] != "192.0.2.0/24" {
		t.Errorf("default: %v", got)
	}
	if got := m.TCPAllowFor(&store.TCPProxy{AllowCIDRs: []string{node.TCPAllowAll}}); len(got) != 1 || got[0] != node.TCPAllowAll {
		t.Errorf("explicit allow-all: %v", got)
	}
}
