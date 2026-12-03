package deploy

import (
	"errors"
	"testing"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

func TestCheckKubernetesPlacement(t *testing.T) {
	cluster := &store.Node{ID: "nod_cluster", Name: "k8s", Runtime: node.RuntimeKubernetes}
	docker := &store.Node{ID: "nod_docker", Name: "kr1", Runtime: node.RuntimeDocker}

	if err := checkKubernetesPlacement(cluster, nil); err != nil {
		t.Fatalf("single cluster placement: %v", err)
	}
	if err := checkKubernetesPlacement(cluster, []store.Placement{{NodeID: cluster.ID, Replicas: 3}}); err != nil {
		t.Fatalf("replicas inside one cluster: %v", err)
	}
	err := checkKubernetesPlacement(cluster, []store.Placement{{NodeID: cluster.ID, Replicas: 1}, {NodeID: docker.ID, Replicas: 1}})
	if !errors.Is(err, ErrNodeUnavailable) {
		t.Fatalf("cluster primary with another node: got %v", err)
	}
	if err := checkKubernetesPlacement(docker, []store.Placement{{NodeID: docker.ID, Replicas: 1}, {NodeID: "local", Replicas: 1}}); err != nil {
		t.Fatalf("docker-only placement: %v", err)
	}
	if err := checkKubernetesPlacementNode(cluster); !errors.Is(err, ErrNodeUnavailable) {
		t.Fatalf("cluster as secondary placement node: got %v", err)
	}
	if err := checkKubernetesPlacementNode(docker); err != nil {
		t.Fatalf("docker secondary placement node: %v", err)
	}
}

func TestKubernetesWorkloadCapabilityGatesScheduling(t *testing.T) {
	n := &store.Node{Runtime: node.RuntimeKubernetes, Schedulable: true, RuntimeCapabilities: []string{node.RuntimeCapabilityKubernetesObjects}}
	if n.Deployable() {
		t.Fatal("cluster without aven.workloads must not be deployable")
	}
	n.RuntimeCapabilities = append(n.RuntimeCapabilities, node.RuntimeCapabilityAvenWorkloads)
	if !n.Deployable() {
		t.Fatal("cluster advertising aven.workloads should be deployable")
	}
}
