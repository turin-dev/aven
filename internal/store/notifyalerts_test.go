package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func alertStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "aven.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestMigrateNotificationAlertsRewritesBackupFailed(t *testing.T) {
	ctx := context.Background()
	st := alertStore(t)
	real := []string{"volume.backup.failed", "dbbackup.failed"}
	want := map[string][]string{}
	for _, tc := range []struct{ in, out []string }{
		{[]string{"deploy.failed", "backup.failed", "cron.failed"}, append(append([]string{"deploy.failed"}, real...), "cron.failed")},
		{[]string{"dbbackup.failed", "backup.failed"}, []string{"dbbackup.failed", "volume.backup.failed"}},
		{[]string{"backup.*", "*"}, []string{"backup.*", "*"}},
		{[]string{}, []string{}},
	} {
		c := &NotificationChannel{Kind: ChannelWebhook, Name: "x", Config: ChannelConfig{URL: "https://hooks.example.com/keep"}, Events: tc.in, Enabled: true}
		if err := st.CreateChannel(ctx, c); err != nil {
			t.Fatal(err)
		}
		want[c.ID] = tc.out
	}
	u := &User{Email: "a@example.com", Name: "a", Role: RoleMember}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserNotificationEvents(ctx, u.ID, []string{"backup.failed"}); err != nil {
		t.Fatal(err)
	}
	for _, tb := range []string{"backup_schedule_alerts", "domain_cert_alerts", "domain_cert_invalid"} {
		if _, err := st.q.ExecContext(ctx, "DROP TABLE "+tb); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Tx(ctx, func(tx *Store) error { return migrateNotificationAlerts(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	for id, w := range want {
		c, err := st.GetChannel(ctx, id)
		if err != nil || !slices.Equal(c.Events, w) || c.Config.URL != "https://hooks.example.com/keep" {
			t.Errorf("channel: %+v %v, want %v", c, err, w)
		}
	}
	if ev, _ := st.UserNotificationEvents(ctx, u.ID); !slices.Equal(ev, real) {
		t.Errorf("user events: %v", ev)
	}
}

func TestClaimBackupAlert(t *testing.T) {
	ctx := context.Background()
	st := alertStore(t)
	t0 := time.Date(2026, 6, 1, 3, 0, 0, 0, time.UTC)
	claim := func(id string, at time.Duration) bool {
		t.Helper()
		ok, err := st.ClaimBackupAlert(ctx, "dbbackup.failed", id, t0.Add(at))
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !claim("a", 0) || claim("a", time.Minute) || claim("a", 23*time.Hour) || !claim("a", 24*time.Hour) {
		t.Error("ongoing failure must alert at first and then daily")
	}
	if !claim("b", 0) {
		t.Error("targets are independent")
	}
	// 복구 뒤의 실패는 새 장애지만, 1시간 안에 되풀이되면 묶는다
	if err := st.RecoverBackupAlert(ctx, "dbbackup.failed", "b"); err != nil {
		t.Fatal(err)
	}
	if claim("b", 10*time.Minute) || !claim("b", 2*time.Hour) || claim("b", 4*time.Hour) {
		t.Error("failure after recovery")
	}
	if ok, _ := st.ClaimBackupAlert(ctx, "volume.backup.failed", "a", t0); !ok {
		t.Error("kinds are independent")
	}
}

func TestCertAlertStateFollowsDomain(t *testing.T) {
	ctx := context.Background()
	st := alertStore(t)
	p := &Project{Name: "n"}
	env, err := st.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{ProjectID: p.ID, Name: "web", SourceType: "image"}
	st.CreateService(ctx, svc)
	in := &Instance{ServiceID: svc.ID, EnvironmentID: env.ID, Spec: Spec{Domains: []Domain{{Host: "old.example.com", Kind: "generated"}}}}
	if err := st.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	claim := func(host string) bool {
		t.Helper()
		ok, err := st.ClaimCertAlert(ctx, host, in.ID, "fp", "14", now)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !claim("OLD.example.com") || claim("old.example.com") {
		t.Error("claimed once")
	}
	if ok, err := st.ClaimCertAlert(ctx, "old.example.com", "ins_other", "fp2", "14", now); ok || err != nil {
		t.Errorf("claim by another instance: %v %v", ok, err)
	}
	if _, _, err := st.MarkCertInvalid(ctx, "old.example.com", in.ID, now, time.Hour); err != nil {
		t.Fatal(err)
	}
	// 이름을 바꾸면 새로 시작하고, 도메인을 지우면 함께 지워진다
	in.Domains = []Domain{{Host: "new.example.com", Kind: "generated"}}
	if err := st.RenameInstanceDomain(ctx, in, "old.example.com", "new.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, checks, err := st.MarkCertInvalid(ctx, "new.example.com", in.ID, now, time.Hour); err != nil || checks != 1 {
		t.Errorf("invalid window survived the rename: %d %v", checks, err)
	}
	if !claim("new.example.com") {
		t.Error("claim survived the rename")
	}
	in.Domains = nil
	if err := st.UpdateInstanceConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	for _, tb := range []string{"domain_cert_alerts", "domain_cert_invalid"} {
		var n int
		if err := st.q.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+tb).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows left (%v)", tb, n, err)
		}
	}
	if claim("new.example.com") {
		t.Error("claimed for a removed domain")
	}
}
