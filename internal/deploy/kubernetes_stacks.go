package deploy

import (
	"context"
	"errors"
	"time"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

// ReconcileKubernetesStacks applies the persisted desired state for one connected Kubernetes node.
func (m *Manager) ReconcileKubernetesStacks(ctx context.Context, nodeID string) error {
	if m.Agents == nil || !m.Agents.Online(nodeID) {
		return ErrNodeUnavailable
	}
	n, err := m.Store.GetNode(ctx, nodeID)
	if err != nil {
		return err
	}
	if n.Runtime != node.RuntimeKubernetes || !node.HasRuntimeCapability(n.RuntimeCapabilities, node.RuntimeCapabilityKubernetesObjects) {
		return errors.New("node does not provide Kubernetes resource management")
	}

	m.kubernetesStacksMu.Lock()
	defer m.kubernetesStacksMu.Unlock()
	stacks, err := m.Store.ListKubernetesStacks(ctx, nodeID)
	if err != nil {
		return err
	}
	var failures []error
	for _, stack := range stacks {
		if err := m.reconcileKubernetesStack(ctx, stack); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (m *Manager) reconcileKubernetesStack(ctx context.Context, stack *store.KubernetesStack) error {
	if stack == nil {
		return nil
	}
	if m.Agents == nil || !m.Agents.Online(stack.NodeID) {
		return ErrNodeUnavailable
	}
	manifest := stack.Manifest
	if stack.Status == "deleting" {
		manifest = ""
		refs, err := kubernetes.ObjectRefsFromManifest([]byte(stack.Manifest))
		if err != nil {
			_ = m.Store.SetKubernetesStackSyncState(ctx, stack.NodeID, stack.ID, stack.Generation, "deleting", err.Error(), stack.ManagedRefs, false)
			return err
		}
		for _, ref := range refs {
			stack.ManagedRefs = append(stack.ManagedRefs, store.KubernetesStackObjectRef{APIVersion: ref.APIVersion, Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name})
		}
	}
	previous := make([]agentprotocol.KubernetesObjectRef, 0, len(stack.ManagedRefs))
	for _, ref := range stack.ManagedRefs {
		previous = append(previous, agentprotocol.KubernetesObjectRef{APIVersion: ref.APIVersion, Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name})
	}
	request := agentprotocol.KubernetesStackReconcileRequest{
		Namespace: stack.Namespace, OwnerID: stack.ID, Manifest: manifest, Previous: previous,
		AllowClusterScoped: stack.AllowClusterScoped,
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var response agentprotocol.KubernetesStackReconcileResponse
	err := m.Agents.CallStream(callCtx, stack.NodeID, agentprotocol.OpKubernetesReconcile, request, &response, nil)
	if err != nil {
		status := "pending"
		if stack.Status == "deleting" {
			status = "deleting"
		}
		_ = m.Store.SetKubernetesStackSyncState(ctx, stack.NodeID, stack.ID, stack.Generation, status, err.Error(), stack.ManagedRefs, false)
		return err
	}
	managed := make([]store.KubernetesStackObjectRef, 0, len(response.ManagedRefs))
	for _, ref := range response.ManagedRefs {
		managed = append(managed, store.KubernetesStackObjectRef{APIVersion: ref.APIVersion, Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name})
	}
	if stack.Status == "deleting" && response.Error == "" && len(managed) == 0 {
		return m.Store.DeleteKubernetesStack(ctx, stack.NodeID, stack.ID)
	}
	status, applied := "ready", true
	if stack.Status == "deleting" {
		status, applied = "deleting", false
	} else if response.Error != "" {
		status, applied = "error", false
	}
	if err := m.Store.SetKubernetesStackSyncState(ctx, stack.NodeID, stack.ID, stack.Generation, status, response.Error, managed, applied); err != nil {
		return err
	}
	if response.Error != "" {
		return errors.New(response.Error)
	}
	return nil
}

// KubernetesStackLoop retries pending stacks and repairs drift on connected Kubernetes nodes.
func (m *Manager) KubernetesStackLoop(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = time.Minute
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			nodes, err := m.Store.ListNodes(ctx)
			if err != nil {
				m.log().Warn("list nodes for Kubernetes stacks", "err", err)
				continue
			}
			for _, n := range nodes {
				if n.Runtime != node.RuntimeKubernetes || !node.HasRuntimeCapability(n.RuntimeCapabilities, node.RuntimeCapabilityKubernetesObjects) || m.Agents == nil || !m.Agents.Online(n.ID) {
					continue
				}
				if err := m.ReconcileKubernetesStacks(ctx, n.ID); err != nil && ctx.Err() == nil {
					m.log().Warn("reconcile Kubernetes stacks", "node", n.ID, "err", err)
				}
			}
		}
	}
}
