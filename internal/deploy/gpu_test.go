package deploy

import (
	"context"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/sysstat"
)

func TestRunSpecPassesGPUs(t *testing.T) {
	f := newScaleFixture(t)
	d := f.live(t)
	tg, err := f.m.Load(context.Background(), f.in.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s := f.m.runSpec(tg, d, 0); s.GPUs != 0 {
		t.Fatalf("GPUs without gpu_count: %d", s.GPUs)
	}
	for _, n := range []int{2, store.GPUAll} {
		d.Spec.GPUCount = &n
		if s := f.m.runSpec(tg, d, 0); s.GPUs != n {
			t.Fatalf("GPUs = %d, want %d", s.GPUs, n)
		}
	}
}

func TestRunSpecPassesGPULimits(t *testing.T) {
	f := newScaleFixture(t)
	d := f.live(t)
	tg, err := f.m.Load(context.Background(), f.in.ID)
	if err != nil {
		t.Fatal(err)
	}
	one, mem, pct := 1, 8192, 50
	d.Spec.GPUCount, d.Spec.GPUMemoryMB, d.Spec.GPUPercent = &one, &mem, &pct
	if s := f.m.runSpec(tg, d, 0); s.GPUs != 1 || s.GPUMemoryMB != mem || s.GPUPercent != pct {
		t.Fatalf("spec: %d GPUs, %d MB, %d%%", s.GPUs, s.GPUMemoryMB, s.GPUPercent)
	}
}

// drain은 GPU 서비스를 GPU가 충분한 노드로만 옮기고, 그런 노드가 없으면 건너뛴다.
func TestDrainKeepsGPUServicesOnGPUNodes(t *testing.T) {
	f := newScaleFixture(t)
	ctx := context.Background()
	if err := f.st.CreateJoinToken(ctx, "h-gpu", "gpu", time.Now().Add(time.Hour), store.NodeTraits{}); err != nil {
		t.Fatal(err)
	}
	gn, err := f.st.ConsumeJoinToken(ctx, "h-gpu", "")
	if err != nil {
		t.Fatal(err)
	}
	f.m.Agents.(*nodesHub).nodes[gn.ID] = newFakeNode("gpu", f.log)
	two := 2
	f.in.Placement, f.in.Replicas, f.in.NodeID, f.in.GPUCount = nil, 1, f.rid, &two
	if err := f.st.UpdateInstanceConfig(ctx, f.in); err != nil {
		t.Fatal(err)
	}
	report := func(n int) {
		t.Helper()
		if err := f.st.SetNodeInfo(ctx, gn.ID, store.NodeAddress{}, store.NodeInfo{GPUs: make([]sysstat.GPU, n)}); err != nil {
			t.Fatal(err)
		}
	}

	report(1)
	moves, skips, err := f.m.DrainNode(ctx, f.rid, "")
	if err != nil || len(moves) != 0 || len(skips) != 1 {
		t.Fatalf("too few GPUs: moves %+v skips %+v err %v", moves, skips, err)
	}
	if in, _ := f.st.GetInstance(ctx, f.in.ID); in.NodeID != f.rid {
		t.Fatalf("skipped instance moved to %s", in.NodeID)
	}
	report(2)
	moves, skips, err = f.m.DrainNode(ctx, f.rid, "")
	if err != nil || len(skips) != 0 || len(moves) != 1 || moves[0].To != gn.ID {
		t.Fatalf("enough GPUs: moves %+v skips %+v err %v", moves, skips, err)
	}
}

func TestDrainMovesGPUServicesToClusters(t *testing.T) {
	f := newScaleFixture(t)
	ctx := context.Background()
	if err := f.st.CreateJoinToken(ctx, "h-k8s", "cluster", time.Now().Add(time.Hour), store.NodeTraits{}); err != nil {
		t.Fatal(err)
	}
	cn, err := f.st.ConsumeJoinToken(ctx, "h-k8s", "")
	if err != nil {
		t.Fatal(err)
	}
	f.m.Agents.(*nodesHub).nodes[cn.ID] = newFakeNode("cluster", f.log)
	if err := f.st.SetNodeInfo(ctx, cn.ID, store.NodeAddress{}, store.NodeInfo{Runtime: node.RuntimeKubernetes, RuntimeCapabilities: []string{node.RuntimeCapabilityAvenWorkloads}}); err != nil {
		t.Fatal(err)
	}
	two, half := 2, 50
	f.in.Placement, f.in.Replicas, f.in.NodeID, f.in.GPUCount, f.in.GPUPercent = nil, 1, f.rid, &two, &half
	if err := f.st.UpdateInstanceConfig(ctx, f.in); err != nil {
		t.Fatal(err)
	}
	if moves, skips, err := f.m.DrainNode(ctx, f.rid, ""); err != nil || len(moves) != 0 || len(skips) != 1 {
		t.Fatalf("MPS limit: moves %+v skips %+v err %v", moves, skips, err)
	}
	f.in.GPUPercent = nil
	if err := f.st.UpdateInstanceConfig(ctx, f.in); err != nil {
		t.Fatal(err)
	}
	if moves, skips, err := f.m.DrainNode(ctx, f.rid, ""); err != nil || len(skips) != 0 || len(moves) != 1 || moves[0].To != cn.ID {
		t.Fatalf("fixed count: moves %+v skips %+v err %v", moves, skips, err)
	}
}
