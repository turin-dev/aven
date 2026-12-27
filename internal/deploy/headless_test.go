package deploy

import (
	"context"
	"errors"
	"testing"

	"github.com/turin-dev/aven/internal/store"
)

func TestNoLocalRuntimeMovesServicesToAWorkloadNode(t *testing.T) {
	f := newScaleFixture(t)
	ctx := context.Background()
	f.m.localDrv = nil
	f.m.Cfg.NoLocalRuntime = true
	if _, ok := f.m.driverForNode(store.LocalNodeID).(noLocalRuntime); !ok {
		t.Fatal("the local node must use the refusing driver without a local runtime")
	}

	in := f.in
	in.Placement = nil
	if err := f.st.UpdateInstanceConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	remote, err := f.st.GetNode(ctx, f.rid)
	if err != nil {
		t.Fatal(err)
	}
	remote.Schedulable = false
	if err := f.st.UpdateNode(ctx, remote); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Enqueue(ctx, in, EnqueueOpts{Trigger: "manual"}); !errors.Is(err, ErrNoLocalRuntime) {
		t.Fatalf("no workload node: err = %v, want ErrNoLocalRuntime", err)
	}

	remote.Schedulable = true
	if err := f.st.UpdateNode(ctx, remote); err != nil {
		t.Fatal(err)
	}
	d, err := f.m.Enqueue(ctx, in, EnqueueOpts{Trigger: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if d.NodeID != f.rid {
		t.Fatalf("deployment node = %s, want the remote node %s", d.NodeID, f.rid)
	}
	saved, err := f.st.GetInstance(ctx, in.ID)
	if err != nil || saved.NodeID != f.rid {
		t.Fatalf("instance node = %v (%v), want %s", saved, err, f.rid)
	}

	in.Placement = []store.Placement{{NodeID: f.rid, Replicas: 1}, {NodeID: store.LocalNodeID, Replicas: 1}}
	if _, err := f.m.Enqueue(ctx, in, EnqueueOpts{Trigger: "manual"}); !errors.Is(err, ErrNoLocalRuntime) {
		t.Fatalf("placement on the local node: err = %v, want ErrNoLocalRuntime", err)
	}
}
