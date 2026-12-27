package deploy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/platform"
	"github.com/turin-dev/aven/internal/store"
)

func tcpName(instanceID string) string {
	return "aven-tcp-" + strings.TrimPrefix(instanceID, "ins_")
}

// syncTCPProxy reconciles the per-instance public TCP proxy on the current home node and removes it from old nodes.
// Docker nodes publish the server-chosen public port with a forwarder container that targets the environment network's
// service alias (the port survives deployments); remote agents build the same forwarder from validated fields.
// Kubernetes agents publish a LoadBalancer Service port and forward it in-process to the instance's stable private Service.
func (m *Manager) syncTCPProxy(ctx context.Context, t *Target) error {
	in, err := m.Store.GetInstance(ctx, t.Instance.ID)
	if err != nil {
		return err
	}
	home := m.homeNode(ctx, in)
	want := in.TCPProxy != nil && in.TCPProxy.PublicPort > 0 && in.CurrentDeploymentID != nil && liveStatus(in.Status) && in.CronSchedule == nil
	seen := map[string]bool{}
	var errs []error
	for _, n := range append([]string{home}, m.instanceNodes(ctx, in)...) {
		n = nodeKey(n)
		if seen[n] {
			continue
		}
		seen[n] = true
		if !m.nodeOnline(n) {
			if n == home && want {
				errs = append(errs, fmt.Errorf("node %s: %w", n, agentprotocol.ErrOffline))
			}
			continue
		}
		if err := m.syncTCPOn(ctx, t, in, n, want && n == home); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) syncTCPOn(ctx context.Context, t *Target, in *store.Instance, nodeID string, want bool) error {
	if drv, ok := m.driverForNode(nodeID).(*kubernetesDriver); ok {
		n, err := m.Store.GetNode(ctx, nodeID)
		if err != nil {
			return err
		}
		if !node.HasRuntimeCapability(n.RuntimeCapabilities, node.RuntimeCapabilityKubernetesTCPProxy) {
			if want {
				return errors.New("Kubernetes TCP proxy is not enabled for this node; enable tcp.enabled in its Helm release")
			}
			return nil
		}
		if !want {
			return drv.call(ctx, agentprotocol.OpTCPRemove, agentprotocol.TCPRemoveRequest{InstanceID: in.ID}, nil)
		}
		request := agentprotocol.TCPProxyRequest{InstanceID: in.ID, ProjectID: t.Project.ID, EnvID: t.Env.ID,
			Network: EnvNetwork(t.Env.ID), Target: PrivateDomain(t.Service.Name, t.Env.Name),
			PublicPort: in.TCPProxy.PublicPort, ContainerPort: in.TCPProxy.ContainerPort,
			AllowCIDRs: m.TCPAllowFor(in.TCPProxy)}
		if len(request.AllowCIDRs) == 1 && request.AllowCIDRs[0] == node.TCPAllowAll {
			request.AllowCIDRs = nil
		}
		return drv.call(ctx, agentprotocol.OpTCPEnsure, request, nil)
	}
	drv := m.driverForNode(nodeID)
	if !want {
		return removeTCPProxy(ctx, drv, in.ID)
	}
	target := PrivateDomain(t.Service.Name, t.Env.Name)
	fwd := node.TCPForward{Port: in.TCPProxy.ContainerPort, Target: target, Allow: m.TCPAllowFor(in.TCPProxy)}
	if !isLocal(nodeID) {
		if err := m.ensureEnvNetwork(ctx, t.Env, nodeID); err != nil {
			return err
		}
		req := agentprotocol.TCPProxyRequest{InstanceID: in.ID, ProjectID: t.Project.ID, EnvID: t.Env.ID,
			Network: EnvNetwork(t.Env.ID), Target: target, PublicPort: in.TCPProxy.PublicPort, ContainerPort: in.TCPProxy.ContainerPort}
		if fwd.Restricted() {
			req.AllowCIDRs = fwd.Allow
		}
		return m.tcpEnsureRemote(ctx, nodeID, req)
	}
	name := tcpName(in.ID)
	sig := fwd.Signature(in.TCPProxy.PublicPort)
	st, err := inspectTCPProxy(ctx, drv, name)
	if err != nil {
		return err
	}
	if st != nil {
		if st.Running && st.Labels["aven.tcp"] == sig {
			return nil
		}
		if err := drv.Remove(ctx, name, 1); err != nil {
			return err
		}
	}
	if err := m.ensureEnvNetwork(ctx, t.Env, store.LocalNodeID); err != nil {
		return err
	}
	pub := fmt.Sprintf("%d:%d", in.TCPProxy.PublicPort, in.TCPProxy.ContainerPort)
	if m.Cfg.ProxyBind != "" {
		host := m.Cfg.ProxyBind
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		pub = host + ":" + pub
	}
	return drv.Run(ctx, node.RunSpec{
		Name: name, Image: node.TCPForwardImage, Network: EnvNetwork(t.Env.ID), Restart: "unless-stopped",
		Labels: map[string]string{node.LabelManaged: "true", node.LabelRole: node.RoleTCPProxy, node.LabelInstance: in.ID,
			node.LabelEnv: t.Env.ID, node.LabelProject: t.Project.ID, "aven.tcp": sig},
		Publish: []string{pub},
		Env:     fwd.Env(),
		Cmd:     fwd.Cmd(),
	})
}

func inspectTCPProxy(ctx context.Context, drv Driver, name string) (*node.ContainerState, error) {
	st, err := drv.Inspect(ctx, name)
	if errors.Is(err, node.ErrNoContainer) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if st != nil && (st.Labels[node.LabelManaged] != "true" || st.Labels[node.LabelRole] != node.RoleTCPProxy) {
		return nil, fmt.Errorf("container %s is not an Aven TCP proxy", name)
	}
	return st, nil
}

func removeTCPProxy(ctx context.Context, drv Driver, instanceID string) error {
	name := tcpName(instanceID)
	st, err := inspectTCPProxy(ctx, drv, name)
	if err != nil || st == nil {
		return err
	}
	return drv.Remove(ctx, name, 1)
}

// AllocateTCPPort는 로컬 노드에서 범위 안에서 쓰지 않는 공개 포트를 고른다.
func (m *Manager) AllocateTCPPort(ctx context.Context) (int, error) {
	return m.AllocateTCPPortFor(ctx, store.LocalNodeID)
}

// AllocateTCPPortFor는 노드에서 쓸 공개 포트를 고른다. 이미 배정된 포트는 모든 노드에서 겹치지 않게 피하고,
// 실제로 bind가 되는지도 확인한다: 로컬 노드는 직접, 원격 노드는 agent의 port.free로(모르는 옛 agent면 확인 없이 배정하고,
// 충돌은 agent가 publish할 때 드러난다).
func (m *Manager) AllocateTCPPortFor(ctx context.Context, nodeID string) (int, error) {
	// 호출자는 고른 포트를 나중에 인스턴스에 저장한다. 그 사이 다른 요청이 같은 포트를 고르지 않게 잠깐 예약한다.
	m.tcpAllocMu.Lock()
	defer m.tcpAllocMu.Unlock()
	insts, err := m.Store.ListInstances(ctx)
	if err != nil {
		return 0, err
	}
	used := map[int]bool{}
	for _, in := range insts {
		if in.TCPProxy != nil {
			used[in.TCPProxy.PublicPort] = true
		}
	}
	now := time.Now()
	for p, at := range m.tcpReserved {
		if now.Sub(at) > tcpReserveFor {
			delete(m.tcpReserved, p)
		} else {
			used[p] = true
		}
	}
	p, err := m.pickTCPPort(ctx, nodeID, used)
	if err == nil {
		if m.tcpReserved == nil {
			m.tcpReserved = map[int]time.Time{}
		}
		m.tcpReserved[p] = now
	}
	return p, err
}

// tcpReserveFor는 AllocateTCPPortFor가 고른 포트를 다른 요청에 주지 않는 시간이다(그 안에 인스턴스에 저장된다).
const tcpReserveFor = 2 * time.Minute

func (m *Manager) pickTCPPort(ctx context.Context, nodeID string, used map[int]bool) (int, error) {
	bind := m.Cfg.ProxyBind
	probes := 0
	for p := m.Cfg.TCPPortMin; p <= m.Cfg.TCPPortMax; p++ {
		if used[p] {
			continue
		}
		if !isLocal(nodeID) {
			if probes >= maxRemotePortProbes {
				return 0, errors.New("no free TCP proxy port (remote node refused the first candidates)")
			}
			probes++
			free, err := m.remotePortFree(ctx, nodeID, p)
			switch {
			case errors.Is(err, errPortProbeUnsupported):
				return p, nil
			case err != nil:
				return 0, err
			case free:
				return p, nil
			}
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(bind, fmt.Sprint(p)))
		if err != nil {
			continue
		}
		ln.Close()
		return p, nil
	}
	return 0, errors.New("no free TCP proxy port")
}

// maxRemotePortProbes는 원격 노드에서 port.free로 확인해 볼 후보 수의 상한이다(하나마다 agent 왕복 한 번).
const maxRemotePortProbes = 64

var errPortProbeUnsupported = errors.New("port.free is not supported by this agent")

// remotePortFree는 원격 노드 agent의 port.free다. 작업을 모르는 옛 agent면 errPortProbeUnsupported.
func (m *Manager) remotePortFree(ctx context.Context, nodeID string, port int) (bool, error) {
	if m.Agents == nil {
		return false, errPortProbeUnsupported
	}
	var res agentprotocol.PortFreeResult
	err := (&remoteDriver{hub: m.Agents, node: nodeID}).call(ctx, agentprotocol.OpPortFree, agentprotocol.PortFreeRequest{Port: port}, &res)
	if isUnknownOp(err, agentprotocol.OpPortFree) {
		return false, errPortProbeUnsupported
	}
	if err != nil {
		return false, fmt.Errorf("node %s: %w", nodeID, err)
	}
	return res.Free, nil
}

// TCPProxyEndpoint는 인스턴스의 TCP 프록시 접속 호스트와, 그 노드가 TCP 프록시를 열 수 있는지다.
//   - 로컬 노드: AVEN_TCP_PROXY_DOMAIN → 노드 tcp_hostname → 기존 방식(TCPProxyHost). 터널 모드면 열 수 없다.
//   - 원격 Docker 노드: 노드 tcp_hostname → 공인 주소(IPv6 우선). 터널 모드이거나 공인 주소가 없으면 열 수 없다.
//   - Kubernetes 노드: 설정한 TCP hostname 또는 TCP LoadBalancer Service에 할당된 주소.
func (m *Manager) TCPProxyEndpoint(ctx context.Context, in *store.Instance) (host string, available bool) {
	if in == nil {
		h := m.TCPProxyHost()
		return h, h != ""
	}
	return m.tcpEndpointOn(ctx, m.homeNode(ctx, in))
}

func (m *Manager) tcpEndpointOn(ctx context.Context, nodeID string) (string, bool) {
	if isLocal(nodeID) {
		var ing store.NodeIngress
		if m.Store != nil {
			if n, err := m.Store.LocalNode(ctx); err == nil {
				ing = n.NodeIngress
			}
		}
		if v := strings.TrimSpace(platform.Env("INGRESS_MODE")); v != "" {
			ing.IngressMode = v
		}
		if ing.Tunnel() {
			return "", false
		}
		h := m.TCPProxyHost()
		if m.Cfg.TCPProxyDomain == "" && strings.TrimSpace(ing.TCPHostname) != "" {
			h = strings.TrimSpace(ing.TCPHostname)
		}
		return h, h != ""
	}
	n, err := m.Store.GetNode(ctx, nodeID)
	if err != nil {
		return "", false
	}
	if n.Runtime == node.RuntimeKubernetes {
		if !node.HasRuntimeCapability(n.RuntimeCapabilities, node.RuntimeCapabilityKubernetesTCPProxy) {
			return "", false
		}
		if host := strings.TrimSpace(n.TCPHostname); host != "" {
			return host, true
		}
		if drv, ok := m.driverForNode(nodeID).(*kubernetesDriver); ok {
			var status agentprotocol.TCPProxyStatusResult
			if err := drv.call(ctx, agentprotocol.OpTCPStatus, struct{}{}, &status); err == nil {
				return strings.TrimSpace(status.Hostname), status.Available
			}
		}
		host := strings.TrimSpace(n.RuntimeTCPProxyHostname)
		return host, host != ""
	}
	if n.Tunnel() {
		return "", false
	}
	var v6, v4 string
	if n.Address.IPv6 != nil {
		v6 = *n.Address.IPv6
	}
	if n.Address.IPv4 != nil {
		v4 = *n.Address.IPv4
	}
	if v6 == "" && v4 == "" {
		return "", false
	}
	if h := strings.TrimSpace(n.TCPHostname); h != "" {
		return h, true
	}
	if v6 != "" {
		return v6, true
	}
	return v4, true
}

// tcpEnsureRemote asks a remote agent to run the forwarder. An agent that predates allowlists refuses
// the allow_cidrs field; that is reported as ErrTCPAllowUnsupported, never retried as an open proxy.
func (m *Manager) tcpEnsureRemote(ctx context.Context, nodeID string, req agentprotocol.TCPProxyRequest) error {
	err := (&remoteDriver{hub: m.Agents, node: nodeID}).tcpEnsure(ctx, req)
	if err != nil && strings.Contains(err.Error(), `unknown field "allow_cidrs"`) {
		return fmt.Errorf("node %s: %w", nodeID, node.ErrTCPAllowUnsupported)
	}
	return err
}

// TCPAllowFor is the client allowlist a TCP proxy enforces: its own list, else the server default.
func (m *Manager) TCPAllowFor(p *store.TCPProxy) []string {
	if p == nil {
		return nil
	}
	return node.EffectiveTCPAllow(p.AllowCIDRs, m.Cfg.TCPAllowDefault)
}

// SyncTCP는 API에서 TCP proxy 설정이 바뀌었을 때 부른다.
func (m *Manager) SyncTCP(ctx context.Context, instanceID string) error {
	t, err := m.Load(ctx, instanceID)
	if err != nil {
		return err
	}
	return m.syncTCPProxy(ctx, t)
}

// ReconcileTCPNode replaces a Kubernetes controller's local route inventory with current Aven state.
func (m *Manager) ReconcileTCPNode(ctx context.Context, nodeID string) error {
	n, err := m.Store.GetNode(ctx, nodeID)
	if err != nil {
		return err
	}
	if n.Runtime != node.RuntimeKubernetes || !node.HasRuntimeCapability(n.RuntimeCapabilities, node.RuntimeCapabilityKubernetesTCPProxy) {
		return nil
	}
	drv, ok := m.driverForNode(nodeID).(*kubernetesDriver)
	if !ok {
		return errors.New("Kubernetes TCP proxy driver is unavailable")
	}
	instances, err := m.Store.ListInstances(ctx)
	if err != nil {
		return err
	}
	routes := make([]agentprotocol.TCPProxyRequest, 0)
	for _, instance := range instances {
		if nodeKey(m.homeNode(ctx, instance)) != nodeKey(nodeID) || instance.TCPProxy == nil ||
			instance.CurrentDeploymentID == nil || !liveStatus(instance.Status) || instance.CronSchedule != nil {
			continue
		}
		target, err := m.Load(ctx, instance.ID)
		if err != nil {
			return err
		}
		request := agentprotocol.TCPProxyRequest{
			InstanceID: instance.ID, ProjectID: target.Project.ID, EnvID: target.Env.ID,
			Network: EnvNetwork(target.Env.ID), Target: PrivateDomain(target.Service.Name, target.Env.Name),
			PublicPort: instance.TCPProxy.PublicPort, ContainerPort: instance.TCPProxy.ContainerPort,
			AllowCIDRs: m.TCPAllowFor(instance.TCPProxy),
		}
		if len(request.AllowCIDRs) == 1 && request.AllowCIDRs[0] == node.TCPAllowAll {
			request.AllowCIDRs = nil
		}
		routes = append(routes, request)
	}
	return drv.call(ctx, agentprotocol.OpTCPReconcile, agentprotocol.TCPProxyReconcileRequest{Routes: routes}, nil)
}
