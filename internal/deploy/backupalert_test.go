package deploy

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

// offlineHub는 연결된 노드가 하나도 없는 agent hub다.
type offlineHub struct{ *fakeHub }

func (offlineHub) Online(string) bool { return false }

func TestScheduledBackupStartFailuresAlertWithoutFlooding(t *testing.T) {
	ctx := context.Background()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	p := &store.Project{Name: "acme"}
	env, err := st.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	kind, image := "postgres", "postgres:17"
	svc := &store.Service{ProjectID: p.ID, Name: "db", SourceType: "database", DatabaseKind: &kind}
	if err := st.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &store.Instance{ServiceID: svc.ID, EnvironmentID: env.ID, Status: store.InstOffline, Spec: store.Spec{Image: &image}}
	if err := st.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	if err := st.SetDBBackupConfig(ctx, in.ID, &store.DBBackupConfig{Enabled: true, Cron: "* * * * *", Retention: 7}); err != nil {
		t.Fatal(err)
	}
	far := &store.Service{ProjectID: p.ID, Name: "far", SourceType: "image"}
	if err := st.CreateService(ctx, far); err != nil {
		t.Fatal(err)
	}
	farIn := &store.Instance{ServiceID: far.ID, EnvironmentID: env.ID, NodeID: "nod_far", Spec: store.Spec{Image: &image}}
	if err := st.CreateInstance(ctx, farIn); err != nil {
		t.Fatal(err)
	}
	cron := "* * * * *"
	v := &store.Volume{ProjectID: p.ID, EnvironmentID: env.ID, Name: "files", DockerName: "aven-files", MountPath: "/data", InstanceID: &farIn.ID, BackupCron: &cron}
	if err := st.CreateVolume(ctx, v); err != nil {
		t.Fatal(err)
	}
	newManager := func() *Manager {
		return &Manager{Store: st, Events: &events.Bus{Store: st}, Agents: offlineHub{&fakeHub{}}}
	}
	count := func(k string) (n int, last *store.Event) {
		t.Helper()
		evs, err := st.ListEvents(ctx, p.ID, "", 500)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evs {
			if e.Kind == k {
				if n == 0 {
					last = e
				}
				n++
			}
		}
		return n, last
	}
	tick := func(m *Manager, at time.Time) {
		m.dbBackupTick(ctx, at)
		m.volumeBackupTick(ctx, at)
	}
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	m := newManager()
	for i := range 30 {
		tick(m, start.Add(time.Duration(i)*time.Minute))
	}
	tick(newManager(), start.Add(31*time.Minute)) // 서버를 다시 시작해도 되풀이하지 않는다
	n, e := count("dbbackup.failed")
	if n != 1 || e.ServiceID == nil || *e.ServiceID != svc.ID || e.EnvironmentID == nil || !strings.Contains(e.Message, "offline") {
		t.Errorf("db: %d events, %+v", n, e)
	}
	if n, e = count("volume.backup.failed"); n != 1 || !strings.Contains(e.Message, "files") {
		t.Errorf("volume: %d events, %+v", n, e)
	}
	tick(m, start.Add(24*time.Hour))
	if n, _ := count("dbbackup.failed"); n != 2 {
		t.Errorf("daily reminder: %d events", n)
	}
	// 다시 시작된 뒤의 실패는 새 장애다
	m.scheduledDBBackupResult(ctx, in, start.Add(25*time.Hour), nil)
	tick(m, start.Add(26*time.Hour))
	if n, _ := count("dbbackup.failed"); n != 3 {
		t.Errorf("after recovery: %d events", n)
	}
	// 앞선 백업이 아직 도는 것은 실패가 아니다
	m.scheduledDBBackupResult(ctx, in, start.Add(60*time.Hour), ErrDBBusy)
	if n, _ := count("dbbackup.failed"); n != 3 {
		t.Errorf("busy: %d events", n)
	}
}
