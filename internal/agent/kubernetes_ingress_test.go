package agent

import (
	"context"
	"testing"

	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/proxy"
)

// Routes of sleeping services point at the ingress Pod's sidecar and are marked as wake routes, so
// Caddy sends the wake secret the controller requires.
func TestKubernetesProxyRoutesMarkWakeRoutes(t *testing.T) {
	h := &Handler{Kubernetes: &kubernetes.Client{}, KubernetesNamespace: "aven-system"}
	routes, err := h.kubernetesProxyRoutes(context.Background(), []proxy.Route{
		{Hosts: []string{"sleepy.example.com"}, Upstreams: []string{WakeUpstream}},
		{Hosts: []string{"app.example.com"}, Upstreams: []string{"aven-web-abc-1:80"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !routes[0].Wake || routes[0].Upstreams[0] != "127.0.0.1:5381" {
		t.Fatalf("wake route = %+v", routes[0])
	}
	if routes[1].Wake || routes[1].Upstreams[0] != "aven-web-abc-1.aven-system:80" {
		t.Fatalf("app route = %+v", routes[1])
	}
}
