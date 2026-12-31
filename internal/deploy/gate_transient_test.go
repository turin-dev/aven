package deploy

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

// 시작 직전에 저장소를 읽지 못한 배포는 버리지 않고, 읽을 수 있게 되면 이어서 배포한다.
func TestStartRetriesAfterReadError(t *testing.T) {
	for _, superseded := range []bool{false, true} {
		f := newGateFixture(t)
		f.box(1)
		d := f.enqueue(EnqueueOpts{Trigger: "manual"})
		if superseded {
			time.Sleep(2 * time.Millisecond)
			f.enqueue(EnqueueOpts{Trigger: "manual"})
			if err := f.st.SetDeploymentStatus(f.ctx, d.ID, store.DepQueued); err != nil {
				t.Fatal(err)
			}
		}
		in, err := f.st.GetInstance(f.ctx, f.in.ID)
		if err != nil {
			t.Fatal(err)
		}
		setVars := func(box byte) {
			t.Helper()
			f.box(box)
			in.Variables = map[string]string{"A": "b"}
			if err := f.st.UpdateInstanceConfig(f.ctx, in); err != nil {
				t.Fatal(err)
			}
			f.box(1)
		}
		setVars(2)
		f.m.execute(d.ID)
		if superseded {
			f.want(d.ID, store.DepRemoved)
			continue
		}
		f.want(d.ID, store.DepWaiting, store.WaitStatusCheck)
		f.m.GateOnce(f.ctx)
		f.want(d.ID, store.DepWaiting, store.WaitStatusCheck) // 아직 읽을 수 없다
		setVars(1)
		f.m.GateOnce(f.ctx)
		f.want(d.ID, store.DepQueued)
		if f.m.startRetry.isUnchecked(d.ID) {
			t.Fatal("the retry reason was not cleared")
		}
	}
}

// worker가 꺼낸 배포를 읽지도 waiting으로 바꾸지도 못했으면, DB가 돌아온 뒤 이어서 배포한다. 그사이 더 새 배포가 생겼으면 대체된다.
func TestStartRetriesWhenDatabaseIsDown(t *testing.T) {
	for _, superseded := range []bool{false, true} {
		f := newGateFixture(t)
		raw, err := sql.Open("sqlite", filepath.Join(f.dir, "k.db")+"?_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		d := f.enqueue(EnqueueOpts{Trigger: "manual"})
		if _, err := raw.Exec("ALTER TABLE deployments RENAME TO deployments_gone"); err != nil {
			t.Fatal(err)
		}
		f.m.execute(d.ID)
		f.m.GateOnce(f.ctx) // 아직 DB를 쓸 수 없다
		if _, err := raw.Exec("ALTER TABLE deployments_gone RENAME TO deployments"); err != nil {
			t.Fatal(err)
		}
		f.want(d.ID, store.DepQueued)
		want := store.DepQueued
		if superseded {
			time.Sleep(2 * time.Millisecond)
			f.enqueue(EnqueueOpts{Trigger: "manual"})
			want = store.DepRemoved
		}
		f.queued = nil
		f.m.GateOnce(f.ctx)
		f.want(d.ID, want)
		if released := len(f.queued) == 1 && f.queued[0] == d.ID; released == superseded {
			t.Fatalf("superseded=%v queued %v", superseded, f.queued)
		}
	}
}

// 시작하지 않기로 했지만 그 상태를 쓰지 못한 배포는 queued로 멈추지 않고, 쓸 수 있게 되면 원래 결정대로 처리된다.
func TestStartRetriesAfterWriteError(t *testing.T) {
	for _, c := range []struct {
		name    string
		prepare func(f *gateFixture)
		run     func(f *gateFixture, id string)
		want    store.DeployStatus
		reasons []string
	}{
		{"frozen", func(f *gateFixture) { f.protect(false, frozenNow()) }, func(f *gateFixture, id string) { f.m.execute(id) }, store.DepWaiting, []string{store.WaitFreeze}},
		{"blocked", func(f *gateFixture) {
			if err := f.st.SetOwnerHold(f.ctx, &store.OwnerHold{Scope: store.HoldDeploy, TargetID: f.svc.ID}); err != nil {
				f.t.Fatal(err)
			}
		}, func(f *gateFixture, id string) { f.m.execute(id) }, store.DepSkipped, nil},
		{"superseded", func(f *gateFixture) {
			time.Sleep(2 * time.Millisecond)
			f.enqueue(EnqueueOpts{Trigger: "manual"})
		}, func(f *gateFixture, id string) { f.m.supersedeQueued(id) }, store.DepRemoved, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newGateFixture(t)
			raw, err := sql.Open("sqlite", filepath.Join(f.dir, "k.db")+"?_pragma=busy_timeout(5000)")
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			d := f.enqueue(EnqueueOpts{Trigger: "manual"})
			c.prepare(f)
			f.queued = nil
			if _, err := raw.Exec("CREATE TRIGGER deny_status BEFORE UPDATE OF status ON deployments BEGIN SELECT RAISE(FAIL, 'write failed'); END"); err != nil {
				t.Fatal(err)
			}
			c.run(f, d.ID)
			f.m.GateOnce(f.ctx) // 아직 쓸 수 없다
			f.want(d.ID, store.DepQueued)
			if _, err := raw.Exec("DROP TRIGGER deny_status"); err != nil {
				t.Fatal(err)
			}
			var notified []store.DeployStatus
			f.m.StatusHook = func(d store.Deployment) { notified = append(notified, d.Status) }
			f.m.GateOnce(f.ctx)
			f.want(d.ID, c.want, c.reasons...)
			if len(notified) == 0 || notified[len(notified)-1] != c.want {
				t.Fatalf("notified %v, want last %s", notified, c.want)
			}
			if len(f.queued) != 0 {
				t.Fatalf("queued %v", f.queued)
			}
		})
	}
}

// 차단된 서비스는 저장소 오류와 달리 기다리지 않고 건너뛴다.
func TestStartSkipsBlockedService(t *testing.T) {
	f := newGateFixture(t)
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	if err := f.st.SetOwnerHold(f.ctx, &store.OwnerHold{Scope: store.HoldDeploy, TargetID: f.svc.ID}); err != nil {
		t.Fatal(err)
	}
	f.m.execute(d.ID)
	f.want(d.ID, store.DepSkipped)
}

// stackPair는 app이 db에 의존하는 스택이다.
func stackPair(t *testing.T, f *gateFixture) (*store.Instance, [][]StackMember) {
	t.Helper()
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
	return app, lv
}

func (f *gateFixture) setStatus(id string, s store.DeployStatus) {
	f.t.Helper()
	if err := f.st.SetDeploymentStatus(f.ctx, id, s); err != nil {
		f.t.Error(err)
	}
}

// 앞 서비스의 배포가 더 새 배포로 대체되어 live가 됐으면 다음 단계를 진행한다.
func TestStackContinuesWhenDependencyIsReplaced(t *testing.T) {
	f := newGateFixture(t)
	app, lv := stackPair(t, f)
	replaced := false
	f.m.Dispatch = func(instanceID, id string) {
		if instanceID == f.in.ID && !replaced {
			replaced = true
			time.Sleep(2 * time.Millisecond)
			f.enqueue(EnqueueOpts{Trigger: "manual"})
			f.setStatus(id, store.DepRemoved)
			return
		}
		f.setStatus(id, store.DepLive)
	}
	f.m.runStack(lv, "manual", "alice")
	d, err := f.st.LatestDeployment(f.ctx, app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != store.DepLive {
		t.Fatalf("app is %s, want live", d.Status)
	}
}

// 기다리는 동안 저장소를 잠깐 읽지 못해도 다음 단계를 건너뛰지 않는다.
func TestStackSurvivesReadError(t *testing.T) {
	f := newGateFixture(t)
	app, lv := stackPair(t, f)
	raw, err := sql.Open("sqlite", filepath.Join(f.dir, "k.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	restored := make(chan error, 1)
	f.m.Dispatch = func(instanceID, id string) {
		f.setStatus(id, store.DepLive)
		if instanceID != f.in.ID {
			return
		}
		if _, err := raw.Exec("ALTER TABLE deployments RENAME TO deployments_gone"); err != nil {
			t.Error(err)
		}
		go func() {
			time.Sleep(300 * time.Millisecond)
			_, err := raw.Exec("ALTER TABLE deployments_gone RENAME TO deployments")
			restored <- err
		}()
	}
	f.m.runStack(lv, "manual", "alice")
	if err := <-restored; err != nil {
		t.Fatal(err)
	}
	d, err := f.st.LatestDeployment(f.ctx, app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != store.DepLive {
		t.Fatalf("app is %s, want live", d.Status)
	}
}
