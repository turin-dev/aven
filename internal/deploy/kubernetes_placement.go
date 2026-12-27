package deploy

import (
	"context"
	"fmt"
	"slices"

	"github.com/turin-dev/aven/internal/store"
)

// CheckMixedPlacement allows a Kubernetes cluster to share a service's replicas with other nodes
// only when every node with replicas joined the node mesh. The mesh keeps one private name for
// replicas on several nodes; without it, the replicas on each side would answer for the name alone.
func (m *Manager) CheckMixedPlacement(ctx context.Context, nodeIDs []string) error {
	keys := map[string]bool{}
	cluster := false
	for _, id := range nodeIDs {
		keys[nodeKey(id)] = true
		cluster = cluster || m.isKubernetesNode(ctx, id)
	}
	if len(keys) < 2 || !cluster {
		return nil
	}
	inMesh := m.MeshNodeIDs(ctx)
	for key := range keys {
		if !inMesh[key] {
			return fmt.Errorf("%w: node %s is not in the node mesh, and a service with replicas on a Kubernetes cluster can span nodes only when all of them joined the mesh (agent chart mesh.enabled)", ErrNodeUnavailable, key)
		}
	}
	return nil
}

// MeshNodeIDs returns the nodes that joined the node mesh.
func (m *Manager) MeshNodeIDs(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	nodes, err := m.meshNodes(ctx)
	if err != nil {
		return out
	}
	for _, n := range nodes {
		out[n.ID] = true
	}
	return out
}

// crossRuntimeNeighbors lists services in the deployment's environment that run on a
// different side of the Kubernetes boundary. Private DNS names do not resolve across
// that boundary because clusters do not join the node mesh.
func (m *Manager) crossRuntimeNeighbors(ctx context.Context, d *store.Deployment) []string {
	if m.Store == nil || d == nil {
		return nil
	}
	here := m.isKubernetesNode(ctx, d.NodeID)
	insts, err := m.Store.ListInstancesByEnv(ctx, d.EnvironmentID)
	if err != nil {
		return nil
	}
	// Nodes that both joined the mesh reach each other's services by their private names.
	inMesh := m.MeshNodeIDs(ctx)
	var out []string
	for _, in := range insts {
		if in.ID == d.InstanceID || in.CurrentDeploymentID == nil {
			continue
		}
		home := m.homeNode(ctx, in)
		if m.isKubernetesNode(ctx, home) == here && (!here || nodeKey(home) == nodeKey(d.NodeID)) {
			continue
		}
		if inMesh[nodeKey(home)] && inMesh[nodeKey(d.NodeID)] {
			continue
		}
		name := in.ServiceID
		if svc, err := m.Store.GetService(ctx, in.ServiceID); err == nil {
			name = svc.Name
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}
