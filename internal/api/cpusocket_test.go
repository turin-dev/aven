package api

import (
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/sysstat"
)

func TestPatchCPUSocket(t *testing.T) {
	f := newGHFixture(t)
	f.st.CreateJoinToken(f.ctx, "h", "dual", time.Now().Add(time.Hour), store.NodeTraits{})
	n, err := f.st.ConsumeJoinToken(f.ctx, "h", "")
	if err != nil {
		t.Fatal(err)
	}
	pv := map[string]string{"sid": f.web.ID, "eid": f.prod.ID}
	patch := func(body string, want int) map[string]any {
		t.Helper()
		code, out := f.call(f.srv.patchInstance, "PATCH", "/x", body, pv)
		if code != want {
			t.Fatalf("PATCH %s: %d %v, want %d", body, code, out, want)
		}
		return out
	}
	info := func(i store.NodeInfo) {
		t.Helper()
		if err := f.st.SetNodeInfo(f.ctx, n.ID, store.NodeAddress{}, i); err != nil {
			t.Fatal(err)
		}
	}
	on := `{"node_id":"` + n.ID + `","cpu_socket":`

	info(store.NodeInfo{}) // 소켓을 보고하지 않는 옛 agent
	patch(on+`1}`, 400)
	info(store.NodeInfo{Runtime: node.RuntimeKubernetes, RuntimeCapabilities: []string{node.RuntimeCapabilityAvenWorkloads}})
	patch(on+`1}`, 400)

	info(store.NodeInfo{CPUSockets: []sysstat.CPUSocket{{ID: 0, CPUs: "0-5"}, {ID: 1, CPUs: "6-11"}}})
	patch(on+`-1}`, 400)
	patch(on+`2}`, 400)
	if out := patch(on+`1}`, 200); out["cpu_socket"] != float64(1) {
		t.Errorf("cpu_socket: %v", out["cpu_socket"])
	}
	in, err := f.st.GetInstanceFor(f.ctx, f.web.ID, f.prod.ID)
	if err != nil || in.CPUSocket == nil || *in.CPUSocket != 1 {
		t.Fatalf("stored: %+v %v", in.CPUSocket, err)
	}
	if out := patch(`{"cpu_socket":null}`, 200); out["cpu_socket"] != nil {
		t.Errorf("cleared cpu_socket: %v", out["cpu_socket"])
	}
}

func TestPatchNodeCPUPlan(t *testing.T) {
	f := newGHFixture(t)
	f.st.CreateJoinToken(f.ctx, "h", "dual", time.Now().Add(time.Hour), store.NodeTraits{})
	n, err := f.st.ConsumeJoinToken(f.ctx, "h", "")
	if err != nil {
		t.Fatal(err)
	}
	pv := map[string]string{"nid": n.ID}
	patch := func(body string, want int) {
		t.Helper()
		if code, out := f.call(f.srv.patchNode, "PATCH", "/x", body, pv); code != want {
			t.Fatalf("PATCH %s: %d %v, want %d", body, code, out, want)
		}
	}
	patch(`{"cpu_plan":{"build":"0-5"}}`, 400) // CPU를 보고하지 않는 옛 agent
	if err := f.st.SetNodeInfo(f.ctx, n.ID, store.NodeAddress{}, store.NodeInfo{CPUSockets: []sysstat.CPUSocket{{ID: 0, CPUs: "0-5"}, {ID: 1, CPUs: "6-11"}}}); err != nil {
		t.Fatal(err)
	}
	patch(`{"cpu_plan":{"build":"0-12"}}`, 400)
	patch(`{"cpu_plan":{"build":"0-6","services":"6-11"}}`, 400)
	patch(`{"cpu_plan":{"build":"0,1-5","services":"6-11"}}`, 200)
	want := store.NodeCPUPlan{Build: "0-5", Services: "6-11"}
	if got := f.srv.Deploy.CPUPlan(f.ctx, n.ID); got != want {
		t.Errorf("plan %+v, want %+v", got, want)
	}
	patch(`{"name":"dual-2"}`, 200)
	if got := f.srv.Deploy.CPUPlan(f.ctx, n.ID); got != want {
		t.Errorf("an unrelated change altered the plan: %+v", got)
	}
	patch(`{"cpu_plan":{}}`, 200)
	if got := f.srv.Deploy.CPUPlan(f.ctx, n.ID); got != (store.NodeCPUPlan{}) {
		t.Errorf("cleared plan: %+v", got)
	}
}
