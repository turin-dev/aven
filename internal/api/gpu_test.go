package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/compose"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

func TestPatchInstanceGPUCount(t *testing.T) {
	f := newGHFixture(t)
	pv := map[string]string{"sid": f.web.ID, "eid": f.prod.ID}
	before, _ := f.st.GetInstanceFor(f.ctx, f.web.ID, f.prod.ID)
	for _, body := range []string{`{"gpus":2}`, `{"gpu_count":0}`, `{"gpu_count":-2}`, `{"gpu_count":17}`, `{"gpu_count":"all"}`, `{"gpu_count":1.5}`} {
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
	in, _ := f.st.GetInstanceFor(f.ctx, f.web.ID, f.prod.ID)
	in.NodeID = n.ID
	for raw, ok := range map[string]bool{"-1": false, "2": true} {
		if _, _, err := f.srv.iacSettings(f.ctx, f.web, in, map[string]json.RawMessage{"gpu_count": json.RawMessage(raw)}); (err == nil) != ok {
			t.Errorf("aven.ts gpu_count %s: %v", raw, err)
		}
	}
}

func TestSyncChecksGPUOnTargetNode(t *testing.T) {
	f := newSyncFixture(t)
	f.st.CreateJoinToken(f.ctx, "h", "cluster", time.Now().Add(time.Hour), store.NodeTraits{})
	n, err := f.st.ConsumeJoinToken(f.ctx, "h", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetNodeInfo(f.ctx, n.ID, store.NodeAddress{}, store.NodeInfo{Runtime: node.RuntimeKubernetes, RuntimeCapabilities: []string{node.RuntimeCapabilityAvenWorkloads}}); err != nil {
		t.Fatal(err)
	}
	stg, _ := f.st.GetInstanceFor(f.ctx, f.web.ID, f.stg.ID)
	if err := f.st.SetInstanceNode(f.ctx, stg.ID, n.ID); err != nil {
		t.Fatal(err)
	}
	body := `{"from":"` + f.prod.ID + `","services":["` + f.web.ID + `"],"include":{"settings":true}}`
	for _, c := range []struct{ count, want int }{{store.GPUAll, 400}, {2, 200}} {
		web, _ := f.st.GetInstanceFor(f.ctx, f.web.ID, f.prod.ID)
		web.GPUCount = &c.count
		if err := f.st.UpdateInstanceConfig(f.ctx, web); err != nil {
			t.Fatal(err)
		}
		if code, out := f.call(f.srv.syncEnvironment, "POST", "/x", body, map[string]string{"eid": f.stg.ID}); code != c.want {
			t.Errorf("gpu_count %d: %d %v", c.count, code, out)
		}
	}
}

func TestComposeGPUOnKubernetes(t *testing.T) {
	f := newGHFixture(t)
	f.st.CreateJoinToken(f.ctx, "h", "cluster", time.Now().Add(time.Hour), store.NodeTraits{})
	n, err := f.st.ConsumeJoinToken(f.ctx, "h", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetNodeInfo(f.ctx, n.ID, store.NodeAddress{}, store.NodeInfo{Runtime: node.RuntimeKubernetes, RuntimeCapabilities: []string{node.RuntimeCapabilityAvenWorkloads}}); err != nil {
		t.Fatal(err)
	}
	for gpus, wantErr := range map[string]bool{"all": true, "[{count: 2}]": false} {
		pl, err := compose.Parse(f.ctx, compose.Input{Stack: "t", YAML: "services:\n  llm:\n    image: ollama/ollama:latest\n    gpus: " + gpus + "\n"})
		if err != nil {
			t.Fatal(err)
		}
		f.srv.checkComposeGPU(f.ctx, f.prod, &composeLoaded{plan: pl, nodeID: n.ID})
		if pl.OK() == wantErr {
			t.Errorf("gpus %s: errors %+v", gpus, pl.Errors)
		}
	}
}
