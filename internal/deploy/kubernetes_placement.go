package deploy

import (
	"context"
	"fmt"
	"slices"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

// checkKubernetesPlacement rejects multi-node placements that include a Kubernetes cluster.
// Replicas on different nodes share one private name through the WireGuard mesh, which
// Kubernetes clusters do not join yet, so such a placement would silently split traffic.
func checkKubernetesPlacement(primary *store.Node, placements []store.Placement) error {
	if primary == nil {
		return nil
	}
	other := false
	for _, p := range placements {
		if nodeKey(p.NodeID) != nodeKey(primary.ID) && p.Replicas > 0 {
			other = true
			break
		}
	}
	if !other {
		return nil
	}
	if primary.Runtime == node.RuntimeKubernetes {
		return fmt.Errorf("%w: Kubernetes cluster %s cannot share a service's replicas with other nodes; scale replicas inside the cluster instead", ErrNodeUnavailable, primary.Name)
	}
	return nil
}

// checkKubernetesPlacementNode is the per-node half of checkKubernetesPlacement for
// placement entries that are not the primary node.
func checkKubernetesPlacementNode(pn *store.Node) error {
	if pn != nil && pn.Runtime == node.RuntimeKubernetes {
		return fmt.Errorf("%w: Kubernetes cluster %s cannot share a service's replicas with other nodes; scale replicas inside the cluster instead", ErrNodeUnavailable, pn.Name)
	}
	return nil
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
	inMesh := map[string]bool{}
	if nodes, err := m.meshNodes(ctx); err == nil {
		for _, n := range nodes {
			inMesh[n.ID] = true
		}
	}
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
