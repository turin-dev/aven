package deploy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"

	"github.com/turin-dev/aven/internal/applogin"
	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
)

// 도메인의 aven 로그인(applogin): 세션과 권한은 API 서버가 확인한다(SetAppLogin). 로컬 노드의 확인 요청은 wake handler로,
// 원격 노드의 요청은 agent의 app_login으로 들어온다. 서버 함수가 아직 없으면 모두 막는다.
type appLoginState struct {
	backend atomic.Pointer[applogin.Backend]
	gate    applogin.Gate
}

// SetAppLogin은 로그인과 권한을 확인하는 함수를 연결한다(api.Server.AppLogin).
func (m *Manager) SetAppLogin(b applogin.Backend) { m.appLogin.backend.Store(&b) }

func (m *Manager) callAppLogin(ctx context.Context, c applogin.Call) (applogin.Reply, error) {
	b := m.appLogin.backend.Load()
	if b == nil || *b == nil {
		return applogin.Reply{}, applogin.ErrUnavailable
	}
	rep, err := (*b)(ctx, c)
	if err != nil && ctx.Err() == nil {
		m.log().Warn("app login check", "host", c.Host, "action", c.Action, "err", err)
	}
	return rep, err
}

// initAppLogin은 로컬 노드의 gate를 준비한다(WakeHandler가 부른다).
func (m *Manager) initAppLogin() *applogin.Gate {
	m.appLogin.gate.Backend = m.callAppLogin
	return &m.appLogin.gate
}

// AppLoginNode는 원격 노드가 물은 로그인 확인이다. 그 노드가 서비스하는 도메인만 물을 수 있다.
func (m *Manager) AppLoginNode(ctx context.Context, nodeID string, c applogin.Call) (applogin.Reply, error) {
	st, err := m.Store.GetDomainState(ctx, c.Domain)
	if err != nil {
		return applogin.Reply{}, errors.New("unknown domain")
	}
	in, err := m.Store.GetInstance(ctx, st.InstanceID)
	if err != nil {
		return applogin.Reply{}, errors.New("unknown domain")
	}
	if !slices.Contains(m.AppLoginNodes(ctx, in), nodeKey(nodeID)) {
		return applogin.Reply{}, errors.New("domain is not served by this node")
	}
	rep, err := m.callAppLogin(ctx, c)
	if err != nil {
		return applogin.Reply{}, applogin.ErrUnavailable // 내부 오류는 노드에 알리지 않는다
	}
	return rep, nil
}

// AppLoginNodes는 인스턴스의 도메인을 서비스하거나 다음 배포부터 서비스할 노드다.
func (m *Manager) AppLoginNodes(ctx context.Context, in *store.Instance) []string {
	out := append(m.servingNodes(ctx, in), nodeKey(in.NodeID))
	for _, p := range in.Placement {
		out = append(out, nodeKey(p.NodeID))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// AppLoginSupported는 노드가 aven 로그인을 강제할 수 있는지 확인한다(없으면 그 이유).
func (m *Manager) AppLoginSupported(ctx context.Context, nodeID string) error {
	if isLocal(nodeID) {
		if m.Cfg.WakeAddr == "" {
			return errors.New("Aven login needs the wake handler of this server, which is not running (see the aven-server log)")
		}
		return nil
	}
	n, err := m.Store.GetNode(ctx, nodeID)
	if err != nil {
		return err
	}
	if !m.nodeOnline(n.ID) {
		return fmt.Errorf("node %s is offline; Aven login can only be turned on while the node is connected, otherwise it would keep serving the app openly", n.Name)
	}
	if !n.AppLogin {
		return fmt.Errorf("node %s runs an aven-agent that does not support Aven login; upgrade the agent first", n.Name)
	}
	return nil
}

// SyncProxyNodes는 SyncProxy와 같고 노드별 오류를 돌려준다(성공한 노드는 nil).
func (m *Manager) SyncProxyNodes(ctx context.Context) map[string]error {
	m.syncDomainIPv6Async()
	return m.syncProxy(ctx)
}

// appLoginRoute는 도메인의 login 설정을 라우트 값으로 바꾼다.
func appLoginRoute(dm store.Domain) *proxy.AppLogin {
	if dm.Login == nil || !dm.Login.Enabled {
		return nil
	}
	return &proxy.AppLogin{PublicPaths: dm.Login.PublicPaths, Identity: dm.Login.IdentityHeaders}
}
