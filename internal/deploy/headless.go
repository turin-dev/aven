package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

// ErrNoLocalRuntime means the Aven server runs without a local Docker engine
// (AVEN_LOCAL_RUNTIME=none, the Kubernetes control-plane install), so the local node cannot run
// containers, build images or serve domains.
var ErrNoLocalRuntime = errors.New("this Aven server has no local container runtime (AVEN_LOCAL_RUNTIME=none); run workloads on a Kubernetes or Docker node")

// noLocalRuntime is the local node's driver when the server has no Docker engine. Every operation
// fails or reports nothing, so code that still reaches the local node cannot start containers.
type noLocalRuntime struct{}

var _ Driver = noLocalRuntime{}

func (noLocalRuntime) Pull(context.Context, string, *node.RegistryAuth, func(string)) error {
	return ErrNoLocalRuntime
}
func (noLocalRuntime) ImageExists(context.Context, string) bool { return false }
func (noLocalRuntime) ImageDigest(context.Context, string) (string, error) {
	return "", ErrNoLocalRuntime
}
func (noLocalRuntime) ExposedPorts(context.Context, string) []int    { return nil }
func (noLocalRuntime) ImagesByRepo(context.Context, string) []string { return nil }
func (noLocalRuntime) RemoveImage(context.Context, string)           {}
func (noLocalRuntime) EnsureNamedNetwork(context.Context, string, map[string]string) error {
	return ErrNoLocalRuntime
}
func (noLocalRuntime) RemoveNetwork(context.Context, string, ...string) error { return nil }
func (noLocalRuntime) EnsureVolume(context.Context, string, map[string]string) error {
	return ErrNoLocalRuntime
}
func (noLocalRuntime) RemoveVolume(context.Context, string) error { return nil }
func (noLocalRuntime) Run(context.Context, node.RunSpec) error    { return ErrNoLocalRuntime }
func (noLocalRuntime) RunToCompletion(context.Context, node.RunSpec, func(string, string)) (int, error) {
	return -1, ErrNoLocalRuntime
}
func (noLocalRuntime) Start(context.Context, string) error        { return ErrNoLocalRuntime }
func (noLocalRuntime) Stop(context.Context, string, int) error    { return nil }
func (noLocalRuntime) Restart(context.Context, string, int) error { return ErrNoLocalRuntime }
func (noLocalRuntime) Remove(context.Context, string, int) error  { return nil }
func (noLocalRuntime) Inspect(context.Context, string) (*node.ContainerState, error) {
	return nil, node.ErrNoContainer
}
func (noLocalRuntime) InspectMany(context.Context, []string) (map[string]*node.ContainerState, error) {
	return map[string]*node.ContainerState{}, nil
}
func (noLocalRuntime) ListManaged(context.Context) (map[string]map[string]string, error) {
	return map[string]map[string]string{}, nil
}
func (noLocalRuntime) TailLogs(context.Context, string, int) []string { return nil }
func (noLocalRuntime) FollowLogs(context.Context, string, string, bool, func(node.LogLine)) error {
	return ErrNoLocalRuntime
}
func (noLocalRuntime) LogsSince(context.Context, string, string, string, bool, func(node.LogLine)) error {
	return ErrNoLocalRuntime
}
func (noLocalRuntime) Stats(context.Context, []string) ([]node.Stats, error) { return nil, nil }
func (noLocalRuntime) Probe(context.Context, string, string, string, int, string) (bool, string) {
	return false, ErrNoLocalRuntime.Error()
}
func (noLocalRuntime) ExportVolume(context.Context, string, string, io.Writer) error {
	return ErrNoLocalRuntime
}
func (noLocalRuntime) ImportVolume(context.Context, string, string, io.Reader) error {
	return ErrNoLocalRuntime
}

// moveOffLocalNode points an instance that still uses the local node, the default for new
// services, at the first node by name that can run Aven workloads. A server without a local
// runtime calls it before every deployment.
func (m *Manager) moveOffLocalNode(ctx context.Context, in *store.Instance) error {
	nodes, err := m.Store.ListNodes(ctx)
	if err != nil {
		return err
	}
	var target *store.Node
	for _, n := range nodes {
		if isLocal(n.ID) || !n.Deployable() || n.Draining {
			continue
		}
		if target == nil || n.Name < target.Name {
			target = n
		}
	}
	if target == nil {
		return fmt.Errorf("%w: %w; no node can run workloads yet, so add a Kubernetes cluster in Admin → Server nodes", ErrNodeUnavailable, ErrNoLocalRuntime)
	}
	cur, err := m.Store.GetInstance(ctx, in.ID)
	if err != nil {
		return err
	}
	cur.NodeID = target.ID
	if err := m.Store.UpdateInstanceConfig(ctx, cur); err != nil {
		return err
	}
	in.NodeID = target.ID
	m.log().Info("service moved off the Aven server, which has no local runtime", "instance", in.ID, "node", target.Name)
	return nil
}
