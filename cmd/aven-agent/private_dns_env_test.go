package main

import (
	"net"
	"testing"

	"github.com/turin-dev/aven/internal/kubernetes"
)

// Environment names repeat across projects, so a workload resolves a private name only to its own
// environment's service.
func TestPrivateDNSAnswersOnlyTheSourceEnvironment(t *testing.T) {
	name := "web.production.aven.internal."
	resolver := &kubernetesPrivateDNS{
		records: map[string][]privateAddress{name: {
			{ip: net.ParseIP("10.96.0.10"), env: "env_alpha"},
			{ip: net.ParseIP("10.96.0.20"), env: "env_beta"},
		}},
		endpoints: map[string]kubernetes.WorkloadEndpoint{
			"10.244.0.5": {EnvironmentID: "env_alpha", ServiceID: "svc_api"},
			"10.244.0.6": {EnvironmentID: "env_gamma", ServiceID: "svc_other"},
		},
	}
	got, found := resolver.privateAddresses(name, "10.244.0.5")
	if !found || len(got) != 1 || !got[0].Equal(net.ParseIP("10.96.0.10")) {
		t.Fatalf("alpha workload got %v", got)
	}
	if got, found := resolver.privateAddresses(name, "10.244.0.6"); found {
		t.Fatalf("a workload of another environment got %v", got)
	}
	if got, _ := resolver.privateAddresses(name, "10.244.9.9"); len(got) != 2 {
		t.Fatalf("a Pod outside Aven got %v, want both addresses", got)
	}
}
