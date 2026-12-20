package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/proxy"
)

// IngressRoutesKey is the key of the routes in the ingress Secret.
const IngressRoutesKey = "routes.json"

// KubernetesIngress is the controller's side of the cluster ingress. It saves the routes in a
// Secret that the ingress Pods load into their Caddy, and waits until the ingress Pods serve them. The Pods keep serving the saved routes while the controller is down.
type KubernetesIngress struct {
	Client    *kubernetes.Client
	Namespace string
	Release   string
	Secret    string
	// Wait bounds how long Apply waits for the ingress Pods (0 means 30 seconds).
	Wait time.Duration

	mu sync.Mutex
}

// Apply saves routes and waits for the ingress Pods to load them. When a Pod's Caddy rejects them it
// restores the previous routes, so Pods that start later load routes that work.
func (k *KubernetesIngress) Apply(ctx context.Context, routes []proxy.Route) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	body, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	previous, err := k.Client.DataPlaneSecret(ctx, k.Namespace, k.Secret)
	if err != nil {
		return err
	}
	if !bytes.Equal(previous[IngressRoutesKey], body) {
		if err := k.Client.SaveDataPlaneSecret(ctx, k.Namespace, k.Secret, map[string][]byte{IngressRoutesKey: body}); err != nil {
			return err
		}
	}
	err = k.waitApplied(ctx, kubernetes.SettingsHash(body))
	if rejected, ok := err.(ingressRejected); ok && previous != nil && !bytes.Equal(previous[IngressRoutesKey], body) {
		if restoreErr := k.Client.SaveDataPlaneSecret(ctx, k.Namespace, k.Secret, previous); restoreErr != nil {
			return fmt.Errorf("%w; restoring the previous routes failed: %v", rejected, restoreErr)
		}
	}
	return err
}

type ingressRejected struct {
	pod, reason string
}

func (e ingressRejected) Error() string {
	return fmt.Sprintf("ingress Pod %s rejected the routes: %s", e.pod, e.reason)
}

// waitApplied waits until at least one ingress Pod and every ready ingress Pod serve the routes
// with hash. A Pod that rejected them fails the wait even before it is ready: a Pod that starts
// with routes Caddy rejects never becomes ready.
func (k *KubernetesIngress) waitApplied(ctx context.Context, hash string) error {
	wait := k.Wait
	if wait == 0 {
		wait = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		pods, err := k.Client.DataPlanePods(ctx, k.Namespace, k.Release, kubernetes.DataPlaneIngress)
		applied := 0
		var pending []string
		for _, pod := range pods {
			status, statusErr := kubernetes.FetchDataPlaneStatus(ctx, pod)
			switch {
			case statusErr == nil && status.Rejected == hash:
				return ingressRejected{pod: pod.Name, reason: status.Error}
			case statusErr == nil && status.Applied == hash:
				applied++
			case pod.Ready:
				pending = append(pending, pod.Name)
			}
		}
		if err == nil && applied > 0 && len(pending) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			switch {
			case err != nil:
				return err
			case applied == 0:
				return errors.New("no ingress Pod has loaded the routes yet")
			}
			return fmt.Errorf("ingress Pods %s have not loaded the routes yet", strings.Join(pending, ", "))
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// Connect is a Docker network operation; ingress Pods reach workloads through their Services.
func (k *KubernetesIngress) Connect(context.Context, string) error { return nil }

// FollowAccessLogs follows the Caddy access log of every ingress Pod.
func (k *KubernetesIngress) FollowAccessLogs(ctx context.Context, out func(proxy.AccessLog)) {
	k.Client.FollowDataPlaneLogs(ctx, k.Namespace, k.Release, kubernetes.DataPlaneIngress, "proxy", func(line string) {
		if entry, ok := proxy.ParseAccessLog(line); ok {
			out(entry)
		}
	})
}
