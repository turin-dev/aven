package deploy

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/store"
)

func livenessKinds(t *testing.T, f *scaleFixture) string {
	t.Helper()
	evs, err := f.st.ListEvents(context.Background(), f.svc.ProjectID, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := len(evs) - 1; i >= 0; i-- {
		if strings.HasPrefix(evs[i].Kind, "service.") {
			out = append(out, evs[i].Kind)
		}
	}
	return strings.Join(out, ",")
}

func (f *scaleFixture) setLiveness(t *testing.T, mode string) {
	t.Helper()
	in, err := f.st.GetInstance(context.Background(), f.in.ID)
	if err != nil {
		t.Fatal(err)
	}
	in.LivenessCheck = mode
	if err := f.st.UpdateInstanceConfig(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	f.in = in
}

func ticks(f *scaleFixture, n int) {
	for range n {
		f.m.livenessTick(context.Background())
		f.m.liveness.restarts.Wait()
	}
}

func TestLivenessNotifiesOnceAndRecovers(t *testing.T) {
	f := newScaleFixture(t)
	f.m.Events = &events.Bus{Store: f.st, Log: f.m.Log}
	d := f.live(t)
	ticks(f, 2)
	f.remote.probeFail = true
	ticks(f, 2)
	if got := f.m.UnhealthyReplicas(f.in); len(got) != 0 {
		t.Fatalf("unhealthy after two failures: %+v", got)
	}
	ticks(f, 4)
	got := f.m.UnhealthyReplicas(f.in)
	if len(got) != 1 || got[0].Container != d.Extra[0].Containers[0] || got[0].NodeID != f.rid || got[0].Detail != "connection refused" {
		t.Fatalf("unhealthy: %+v", got)
	}
	if f.log.index("remote:restart:"+got[0].Container) >= 0 {
		t.Fatal("default mode must not restart")
	}
	f.remote.probeFail = false
	ticks(f, 2)
	if got := f.m.UnhealthyReplicas(f.in); len(got) != 0 {
		t.Fatalf("still unhealthy: %+v", got)
	}
	if k := livenessKinds(t, f); k != "service.unhealthy,service.recovered" {
		t.Fatalf("events: %s", k)
	}
}

func TestLivenessRestartsUntilLimit(t *testing.T) {
	f := newScaleFixture(t)
	f.m.Events = &events.Bus{Store: f.st, Log: f.m.Log}
	f.in.RestartMaxRetries = 2
	if err := f.st.UpdateInstanceConfig(context.Background(), f.in); err != nil {
		t.Fatal(err)
	}
	d := f.live(t)
	f.setLiveness(t, store.LivenessRestart)
	f.local.probeFail = true
	ticks(f, 30)
	n := 0
	for _, op := range f.log.list() {
		if op == "local:restart:"+d.Containers[0] {
			n++
		}
		if strings.HasPrefix(op, "remote:restart:") {
			t.Fatal("healthy replica restarted")
		}
	}
	if n != 2 {
		t.Fatalf("restarts = %d, want 2", n)
	}
	if k := livenessKinds(t, f); k != "service.unhealthy,service.restarted,service.restarted,service.unhealthy" {
		t.Fatalf("events: %s", k)
	}
	if f.m.draining(d.Containers[0]) {
		t.Fatal("container left marked as draining")
	}
}

func TestLivenessSkips(t *testing.T) {
	for name, prep := range map[string]func(t *testing.T, f *scaleFixture, d *store.Deployment){
		"off": func(t *testing.T, f *scaleFixture, _ *store.Deployment) { f.setLiveness(t, store.LivenessOff) },
		"no healthcheck": func(t *testing.T, f *scaleFixture, d *store.Deployment) {
			d.Spec.HealthcheckType = "none"
			f.st.UpdateDeployment(context.Background(), d)
		},
		"draining": func(_ *testing.T, f *scaleFixture, d *store.Deployment) { f.m.markDrain(d.Containers[0]) },
		"paused": func(_ *testing.T, f *scaleFixture, _ *store.Deployment) {
			f.m.mu.Lock()
			f.m.paused[f.in.ID] = true
			f.m.mu.Unlock()
		},
		"stopped container": func(_ *testing.T, f *scaleFixture, d *store.Deployment) { f.local.remove(d.Containers[0]) },
		"sleeping": func(_ *testing.T, f *scaleFixture, _ *store.Deployment) {
			f.st.SetInstanceStatus(context.Background(), f.in.ID, store.InstSleeping, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newScaleFixture(t)
			f.m.Events = &events.Bus{Store: f.st, Log: f.m.Log}
			d := f.live(t)
			f.local.probeFail = true
			prep(t, f, d)
			ticks(f, 5)
			if k := livenessKinds(t, f); k != "" {
				t.Fatalf("events: %s", k)
			}
		})
	}
}

func TestLivenessGraceAfterStart(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	r := &livenessRecord{graceUntil: now.Add(time.Minute)}
	for range 5 {
		if a := r.observe(false, "refused", true, 3, now); a != livenessNone || r.fails != 0 {
			t.Fatalf("failure counted during startup: %v %+v", a, r)
		}
	}
	// 한 번 응답하면 시작이 끝난 것이다.
	r.observe(true, "", true, 3, now)
	r.observe(false, "refused", true, 3, now)
	r.observe(false, "refused", true, 3, now)
	if a := r.observe(false, "refused", true, 3, now); a != livenessUnhealthy {
		t.Fatalf("after startup: %v", a)
	}
}

// agent가 검사하지 못한 것은 앱의 실패가 아니다.
func TestLivenessIgnoresProbeErrors(t *testing.T) {
	f := newScaleFixture(t)
	f.m.Events = &events.Bus{Store: f.st, Log: f.m.Log}
	f.live(t)
	f.setLiveness(t, store.LivenessRestart)
	f.remote.probeFail = true
	ticks(f, 2)
	f.remote.probeErr = context.DeadlineExceeded
	ticks(f, 10)
	if k := livenessKinds(t, f); k != "" {
		t.Fatalf("events: %s", k)
	}
	f.remote.probeErr = nil // 이어서 센다
	ticks(f, 1)
	if k := livenessKinds(t, f); k != "service.unhealthy" {
		t.Fatalf("events: %s", k)
	}
}

// 끝나지 않는 재시작이 있어도 다른 replica를 계속 검사한다.
func TestLivenessRestartDoesNotBlockChecks(t *testing.T) {
	f := newScaleFixture(t)
	f.m.Events = &events.Bus{Store: f.st, Log: f.m.Log}
	d := f.live(t)
	f.setLiveness(t, store.LivenessRestart)
	f.local.probeFail, f.local.restartCh = true, make(chan struct{})
	for range 4 {
		f.m.livenessTick(context.Background())
	}
	f.remote.probeFail = true
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 3 {
			f.m.livenessTick(context.Background())
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("checks wait for the restart")
	}
	found := false
	for _, u := range f.m.UnhealthyReplicas(f.in) {
		found = found || u.Container == d.Extra[0].Containers[0]
	}
	if !found {
		t.Error("the other replica was not checked")
	}
	close(f.local.restartCh)
	f.m.liveness.restarts.Wait()
	n := 0
	for _, op := range f.log.list() {
		if strings.HasPrefix(op, "local:restart:") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("restarts = %d, want one at a time", n)
	}
}

// 저장소를 잠깐 읽지 못해도 재시작 한도가 처음으로 돌아가지 않는다.
func TestLivenessKeepsRecordsWhenUnreadable(t *testing.T) {
	f := newScaleFixture(t)
	d := f.live(t)
	f.local.probeFail = true
	ticks(f, 3)
	rec := f.m.liveness.recs[d.Containers[0]]
	rec.restarts, rec.gaveUp = 10, true
	raw, err := sql.Open("sqlite", filepath.Join(f.dir, "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec("ALTER TABLE deployments RENAME TO deployments_gone"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.GetDeployment(context.Background(), d.ID); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected a read error, got %v", err)
	}
	ticks(f, 1)
	if _, err := raw.Exec("ALTER TABLE deployments_gone RENAME TO deployments"); err != nil {
		t.Fatal(err)
	}
	if r := f.m.liveness.recs[d.Containers[0]]; r == nil || !r.gaveUp {
		t.Fatalf("record lost: %+v", r)
	}
}
