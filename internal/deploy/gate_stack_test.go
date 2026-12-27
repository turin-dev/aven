package deploy

import (
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

// 승인을 기다리는 스택도 depends_on 순서를 지킨다: 앞 서비스가 live가 된 뒤에만 시작하고, 거절되면 건너뛴다.
func TestWaitingStackKeepsDependencyOrder(t *testing.T) {
	for _, reject := range []bool{true, false} {
		f := newGateFixture(t)
		f.protect(true)
		svc := &store.Service{ProjectID: f.svc.ProjectID, Name: "app", SourceType: "image"}
		if err := f.st.CreateService(f.ctx, svc); err != nil {
			t.Fatal(err)
		}
		img := "nginx:1"
		app := &store.Instance{ServiceID: svc.ID, EnvironmentID: f.env.ID, NodeID: store.LocalNodeID}
		app.Image = &img
		if err := f.st.CreateInstance(f.ctx, app); err != nil {
			t.Fatal(err)
		}
		lv, err := StackLevels([]StackMember{{Name: "db", Instance: f.in}, {Name: "app", Instance: app, Deps: []store.Dependency{{Service: "db"}}}})
		if err != nil {
			t.Fatal(err)
		}
		f.m.runStack(lv, "manual", "alice")
		db, err := f.st.LatestDeployment(f.ctx, f.in.ID)
		if err != nil {
			t.Fatal(err)
		}
		dep, err := f.st.LatestDeployment(f.ctx, app.ID)
		if err != nil {
			t.Fatal(err)
		}
		f.want(dep.ID, store.DepWaiting, store.WaitApproval, store.WaitDependency)
		if err := f.approve(dep.ID); err != nil {
			t.Fatal(err)
		}
		f.want(dep.ID, store.DepWaiting, store.WaitDependency)
		if reject {
			if err := f.m.Reject(f.ctx, db.ID, Decision{By: "admin"}); err != nil {
				t.Fatal(err)
			}
			f.m.GateOnce(f.ctx)
			f.want(dep.ID, store.DepSkipped)
			continue
		}
		// db를 대신한 새 배포가 live가 되어도 된다.
		time.Sleep(2 * time.Millisecond)
		newer := f.enqueue(EnqueueOpts{Trigger: "manual"})
		f.want(db.ID, store.DepRemoved)
		f.m.GateOnce(f.ctx)
		f.want(dep.ID, store.DepWaiting, store.WaitDependency)
		if err := f.st.SetDeploymentStatus(f.ctx, newer.ID, store.DepLive); err != nil {
			t.Fatal(err)
		}
		f.m.GateOnce(f.ctx)
		f.want(dep.ID, store.DepQueued)
	}
}
