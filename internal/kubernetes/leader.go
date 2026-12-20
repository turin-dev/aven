package kubernetes

import (
	"context"
	"encoding/json"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
)

// WaitForLeadership blocks until this replica holds the Lease name in namespace, so only one of
// several controller replicas talks to the Aven server and changes the cluster. It keeps renewing
// the Lease in the background and calls lost when the replica stops leading before ctx ends. The
// Lease is released when ctx ends, so a standby takes over without waiting for it to expire; the
// returned channel closes once that is done.
func (c *Client) WaitForLeadership(ctx context.Context, namespace, name, identity string, lost func()) (<-chan struct{}, error) {
	lock := &resourcelock.LeaseLock{
		LeaseMeta:  metav1.ObjectMeta{Name: name, Namespace: namespace},
		Client:     c.core.CoordinationV1(),
		LockConfig: resourcelock.ResourceLockConfig{Identity: identity},
	}
	leading := make(chan struct{})
	elector, err := leaderelection.NewLeaderElector(leaderelection.LeaderElectionConfig{
		Lock:            lock,
		LeaseDuration:   15 * time.Second,
		RenewDeadline:   10 * time.Second,
		RetryPeriod:     2 * time.Second,
		ReleaseOnCancel: true,
		Name:            name,
		Callbacks: leaderelection.LeaderCallbacks{
			OnStartedLeading: func(context.Context) { close(leading) },
			OnStoppedLeading: func() {
				if ctx.Err() == nil {
					lost()
				}
			},
		},
	})
	if err != nil {
		return nil, err
	}
	released := make(chan struct{})
	go func() {
		elector.Run(ctx)
		close(released)
	}()
	select {
	case <-leading:
		return released, nil
	case <-ctx.Done():
		return released, ctx.Err()
	}
}

// LeaderLabel marks the controller Pod that currently leads; the controller's Service selects it.
const LeaderLabel = "aven.dev/controller-leader"

// MarkLeader sets or removes LeaderLabel on a controller Pod.
func (c *Client) MarkLeader(ctx context.Context, namespace, pod string, leading bool) error {
	var value any // null removes the label
	if leading {
		value = "true"
	}
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"labels": map[string]any{LeaderLabel: value}}})
	if err != nil {
		return err
	}
	_, err = c.core.CoreV1().Pods(namespace).Patch(ctx, pod, types.MergePatchType, patch, metav1.PatchOptions{FieldManager: "aven-leader"})
	return err
}
