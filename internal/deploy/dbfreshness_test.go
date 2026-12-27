package deploy

import (
	"context"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

func TestCronGapHours(t *testing.T) {
	for expr, want := range map[string]int{
		"0 3 * * *": 24, "0 3 * * 1-5": 72, "0 */6 * * *": 6, "*/5 * * * *": 1, "0 3 * * 0": 168, "0 0 1 * *": 744, "*/10 9-17 * * *": 16, "0 0 30 2 *": 0, "bad": 0,
		"* * * 1,2,3 *": 6601, "*/5 8-17 * * 1-5": 63, "0 0 29 2 *": 35064,
	} {
		if got := cronGapHours(expr); got != want {
			t.Errorf("%s = %d, want %d", expr, got, want)
		}
	}
	twelve, off := 12, 0
	c := &store.DBBackupConfig{Enabled: true, Cron: "0 3 * * *"}
	if BackupAlertHours(c) != 26 {
		t.Errorf("automatic: %d", BackupAlertHours(c))
	}
	if c.AlertAfterHours = &twelve; BackupAlertHours(c) != 12 {
		t.Error("explicit hours ignored")
	}
	if c.AlertAfterHours = &off; BackupAlertHours(c) != 0 {
		t.Error("0 must turn the alert off")
	}
	if c.Enabled, c.AlertAfterHours = false, &twelve; BackupAlertHours(c) != 0 {
		t.Error("no alert without scheduled backups")
	}
}

func TestBackupFreshnessAlertsOncePerIncident(t *testing.T) {
	ctx := context.Background()
	f := newVerifyFixture(t, "postgres", "postgres:17-alpine")
	ten := 10
	cfg := &store.DBBackupConfig{Enabled: true, Cron: "0 3 * * *", Retention: 7, AlertAfterHours: &ten}
	set := func() {
		t.Helper()
		if err := f.st.SetDBBackupConfig(ctx, f.db.ID, cfg); err != nil {
			t.Fatal(err)
		}
	}
	set()
	t0 := time.Now().UTC().Truncate(time.Second)
	f.backup("postgres", []byte("old"), t0.Add(-100*time.Hour))
	check := func(name string, at time.Time, want string, stale bool) {
		t.Helper()
		f.m.backupFreshnessTick(ctx, at)
		if k := f.kinds(); k != want {
			t.Errorf("%s: events %q, want %q", name, k, want)
		}
		if fr, err := f.m.BackupFreshnessFor(ctx, f.db.ID); err != nil || fr.Stale != stale {
			t.Errorf("%s: %+v %v", name, fr, err)
		}
	}
	const one = "alert.backup_stale"
	const two = one + ",alert.backup_recovered"
	check("first look starts the clock", t0, "", false)
	check("within the window", t0.Add(9*time.Hour), "", false)
	check("fires", t0.Add(10*time.Hour), one, true)
	check("fires once", t0.Add(11*time.Hour), one, true)
	f.backup("postgres", []byte("new"), t0.Add(12*time.Hour))
	check("resolves", t0.Add(12*time.Hour+time.Minute), two, false)
	check("resolves once", t0.Add(13*time.Hour), two, false)
	check("second incident", t0.Add(23*time.Hour), two+","+one, true)
	cfg.Enabled = false
	set()
	check("turning backups off closes it", t0.Add(24*time.Hour), two+","+two, false)
	if ws, _ := f.st.ListDBBackupWatches(ctx); len(ws) != 0 {
		t.Errorf("watch left: %v", ws)
	}

	// 일부러 멈춘 데이터베이스는 알리지 않고, 다시 켠 때부터 센다.
	cfg.Enabled = true
	set()
	check("on again", t0.Add(100*time.Hour), two+","+two, false)
	f.st.SetInstanceStatus(ctx, f.db.ID, store.InstOffline, nil)
	check("stopped", t0.Add(200*time.Hour), two+","+two, false)
	f.st.SetInstanceStatus(ctx, f.db.ID, store.InstOnline, nil)
	check("started", t0.Add(201*time.Hour), two+","+two, false)
	check("stale after start", t0.Add(210*time.Hour), two+","+two+","+one, true)
}
