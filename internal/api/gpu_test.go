package api

import (
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

func TestPatchInstanceGPUCount(t *testing.T) {
	f := newGHFixture(t)
	pv := map[string]string{"sid": f.web.ID, "eid": f.prod.ID}
	before, _ := f.st.GetInstanceFor(f.ctx, f.web.ID, f.prod.ID)
	for _, body := range []string{`{"gpu_count":0}`, `{"gpu_count":-2}`, `{"gpu_count":17}`, `{"gpu_count":"all"}`, `{"gpu_count":1.5}`} {
		if code, _ := f.call(f.srv.patchInstance, "PATCH", "/x", body, pv); code != 400 {
			t.Errorf("%s: %d", body, code)
		}
	}
	for body, want := range map[string]float64{`{"gpu_count":-1}`: -1, `{"gpu_count":2}`: 2} {
		if code, out := f.call(f.srv.patchInstance, "PATCH", "/x", body, pv); code != 200 || out["gpu_count"] != want {
			t.Fatalf("%s: %d %v", body, code, out["gpu_count"])
		}
	}
	in, _ := f.st.GetInstanceFor(f.ctx, f.web.ID, f.prod.ID)
	if pc := strings.Join(PendingChanges(in, &store.Deployment{ReqSpec: before.Spec, VarsRaw: in.Variables}), ","); !strings.Contains(pc, "gpu_count") {
		t.Errorf("pending changes: %s", pc)
	}
	if code, out := f.call(f.srv.patchInstance, "PATCH", "/x", `{"gpu_count":null}`, pv); code != 200 || out["gpu_count"] != nil {
		t.Errorf("reset: %d %v", code, out["gpu_count"])
	}
}

func TestPatchInstanceGPULimits(t *testing.T) {
	f := newGHFixture(t)
	pv := map[string]string{"sid": f.web.ID, "eid": f.prod.ID}
	for _, c := range []struct {
		body string
		code int
	}{
		{`{"gpu_memory_mb":8192}`, 400}, // GPU가 없다
		{`{"gpu_count":1,"gpu_memory_mb":8192,"gpu_percent":50}`, 200},
		{`{"gpu_memory_mb":100}`, 400},
		{`{"gpu_percent":0}`, 400},
		{`{"gpu_percent":101}`, 400},
		{`{"gpu_count":-1}`, 400}, // VRAM 상한은 모든 GPU와 함께 쓸 수 없다
		{`{"gpu_count":-1,"gpu_memory_mb":null}`, 200},
		{`{"gpu_count":null}`, 400}, // 비율이 남아 있다
		{`{"gpu_count":null,"gpu_percent":null}`, 200},
	} {
		if code, out := f.call(f.srv.patchInstance, "PATCH", "/x", c.body, pv); code != c.code {
			t.Errorf("%s: %d %v", c.body, code, out["error"])
		}
	}
}

func TestPatchInstanceGPUOnKubernetes(t *testing.T) {
	f := newGHFixture(t)
	f.st.CreateJoinToken(f.ctx, "h", "cluster", time.Now().Add(time.Hour), store.NodeTraits{})
	n, err := f.st.ConsumeJoinToken(f.ctx, "h", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetNodeInfo(f.ctx, n.ID, store.NodeAddress{}, store.NodeInfo{Runtime: node.RuntimeKubernetes, RuntimeCapabilities: []string{node.RuntimeCapabilityAvenWorkloads}}); err != nil {
		t.Fatal(err)
	}
	pv := map[string]string{"sid": f.web.ID, "eid": f.prod.ID}
	for body, want := range map[string]int{
		`{"node_id":"` + n.ID + `","gpu_count":2}`: 200, `{"node_id":"` + n.ID + `","gpu_count":-1}`: 400,
		`{"node_id":"` + n.ID + `","gpu_count":1,"gpu_memory_mb":1024}`: 400, `{"node_id":"` + n.ID + `","gpu_count":1,"gpu_percent":50}`: 400,
	} {
		if code, out := f.call(f.srv.patchInstance, "PATCH", "/x", body, pv); code != want {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
}
