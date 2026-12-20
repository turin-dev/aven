package main

import (
	"testing"

	"github.com/turin-dev/aven/internal/kubernetes"
)

func TestIngressPeersFormARing(t *testing.T) {
	pods := []kubernetes.DataPlanePod{{Name: "ingress-0", IP: "10.0.0.1"}, {Name: "ingress-1", IP: "10.0.0.2"}, {Name: "ingress-2", IP: "fd00::3"}}
	peers := ingressPeers("ingress-1", pods)
	if len(peers) != 2 || peers[0].ID != "ingress-2" || peers[0].Addr != "[fd00::3]:80" || peers[1].ID != "ingress-0" {
		t.Fatalf("peers = %+v", peers)
	}
}
