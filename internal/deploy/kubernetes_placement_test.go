package deploy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

func TestCheckMixedPlacementNeedsTheMesh(t *testing.T) {
	f := newScaleFixture(t)
	ctx := context.Background()
	st := f.st
	st.CreateJoinToken(ctx, "h-k", "cluster", time.Now().Add(time.Hour), store.NodeTraits{})
	cluster, err := st.ConsumeJoinToken(ctx, "h-k", "")
	if err != nil {
		t.Fatal(err)
	}
	clusterInfo := store.NodeInfo{Runtime: node.RuntimeKubernetes, RuntimeCapabilities: []string{node.RuntimeCapabilityAvenWorkloads}}
	if err := st.SetNodeInfo(ctx, cluster.ID, store.NodeAddress{}, clusterInfo); err != nil {
		t.Fatal(err)
	}

	if err := f.m.CheckMixedPlacement(ctx, []string{cluster.ID}); err != nil {
		t.Fatalf("replicas on one cluster: %v", err)
	}
	if err := f.m.CheckMixedPlacement(ctx, []string{f.rid, store.LocalNodeID}); err != nil {
		t.Fatalf("Docker-only placement: %v", err)
	}
	if err := f.m.CheckMixedPlacement(ctx, []string{cluster.ID, f.rid}); !errors.Is(err, ErrNodeUnavailable) {
		t.Fatalf("cluster and Docker node outside the mesh: err = %v", err)
	}

	private := func(ip string) store.NodeAddress { return store.NodeAddress{Private: &ip} }
	clusterInfo.MeshPort = 7443
	if err := st.SetNodeInfo(ctx, cluster.ID, private("10.0.0.40"), clusterInfo); err != nil {
		t.Fatal(err)
	}
	if err := st.SetNodeInfo(ctx, f.rid, private("10.0.0.41"), store.NodeInfo{Runtime: node.RuntimeDocker, MeshPort: 7443}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{cluster.ID, f.rid} {
		if err := st.RecordNodeCert(ctx, "serial-"+id, id, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.m.CheckMixedPlacement(ctx, []string{cluster.ID, f.rid}); err != nil {
		t.Fatalf("cluster and Docker node in the mesh: %v", err)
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
