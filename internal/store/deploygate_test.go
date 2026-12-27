package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/secret"
)

func TestFreezeWindows(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	berlin := func(ws ...FreezeWindow) *EnvironmentProtection {
		return &EnvironmentProtection{Timezone: "Europe/Berlin", FreezeWindows: ws}
	}
	night := FreezeWindow{Days: []int{5}, Start: "22:00", End: "06:00"} // Friday night
	weekend := []FreezeWindow{{Days: []int{5}, Start: "18:00", End: "00:00"}, {Days: []int{6, 0}, Start: "00:00", End: "00:00"}, {Days: []int{1}, Start: "00:00", End: "08:00"}}
	for _, c := range []struct {
		name  string
		p     *EnvironmentProtection
		now   string
		until string // "" = not frozen
	}{
		{"before", berlin(night), "2026-01-09T20:59:00Z", ""},
		{"start", berlin(night), "2026-01-09T21:00:00Z", "2026-01-10T05:00:00Z"},
		{"after midnight", berlin(night), "2026-01-10T04:59:59Z", "2026-01-10T05:00:00Z"},
		{"end is open", berlin(night), "2026-01-10T05:00:00Z", ""},
		{"other night", berlin(night), "2026-01-10T22:00:00Z", ""},
		{"summer time", berlin(night), "2026-07-10T20:00:00Z", "2026-07-11T04:00:00Z"},
		// 2026-03-29 02:00 → 03:00: the night is an hour shorter.
		{"clock change", berlin(FreezeWindow{Days: []int{6}, Start: "22:00", End: "06:00"}), "2026-03-28T21:00:00Z", "2026-03-29T04:00:00Z"},
		{"adjacent windows merge", berlin(weekend...), "2026-01-09T17:00:00Z", "2026-01-12T07:00:00Z"},
		{"same day", berlin(FreezeWindow{Days: []int{3}, Start: "09:00", End: "17:00"}), "2026-01-07T12:00:00Z", "2026-01-07T16:00:00Z"},
		{"none", berlin(), "2026-01-07T12:00:00Z", ""},
	} {
		until, frozen, err := c.p.FrozenAt(at(c.now))
		if err != nil || frozen != (c.until != "") || frozen && !until.Equal(at(c.until)) {
			t.Errorf("%s: until=%s frozen=%v err=%v, want %q", c.name, until, frozen, err, c.until)
		}
	}
	if _, _, err := (&EnvironmentProtection{Timezone: "No/Where", FreezeWindows: []FreezeWindow{night}}).FrozenAt(time.Now()); err == nil {
		t.Error("an unreadable timezone must not look like no freeze")
	}
}

func TestProtectionNormalize(t *testing.T) {
	ok := &EnvironmentProtection{FreezeWindows: []FreezeWindow{{Days: []int{6, 0, 6}, Start: "00:00", End: "00:00"}}}
	if err := ok.Normalize(); err != nil || ok.Timezone != "UTC" || len(ok.FreezeWindows[0].Days) != 2 || ok.FreezeWindows[0].Days[0] != 0 {
		t.Fatalf("%v %+v", err, ok)
	}
	for name, p := range map[string]*EnvironmentProtection{
		"timezone":   {Timezone: "Mars/Base"},
		"local":      {Timezone: "Local"},
		"no days":    {FreezeWindows: []FreezeWindow{{Start: "10:00", End: "11:00"}}},
		"bad day":    {FreezeWindows: []FreezeWindow{{Days: []int{7}, Start: "10:00", End: "11:00"}}},
		"bad time":   {FreezeWindows: []FreezeWindow{{Days: []int{1}, Start: "24:00", End: "11:00"}}},
		"whole week": {FreezeWindows: []FreezeWindow{{Days: []int{0, 1, 2, 3, 4, 5, 6}, Start: "00:00", End: "00:00"}}},
	} {
		if p.Normalize() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestDeployGateMigrationKeepsWaitingForCI(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	p := &Project{Name: "acme"}
	env, err := s.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{ProjectID: p.ID, Name: "web", SourceType: "image"}
	if err := s.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &Instance{ServiceID: svc.ID, EnvironmentID: env.ID}
	if err := s.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	d := &Deployment{ServiceID: svc.ID, EnvironmentID: env.ID, InstanceID: in.ID, Trigger: "github", Status: DepWaiting}
	if err := s.CreateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := s.Tx(ctx, func(tx *Store) error { return migrateDeployGates(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	if g, err := s.GetDeployGate(ctx, d.ID); err != nil || g.CI != GatePending || g.Approval != "" || len(g.Salt) != 64 {
		t.Fatalf("%+v %v", g, err)
	}
	// The salt is the key of the approval fingerprint: with it, a copy of the database is enough to guess variables.
	s.SetSecretBox(testBox(t, 1))
	if err := s.EncryptVariables(ctx, "", quietLog); err != nil {
		t.Fatal(err)
	}
	raw := func() (v string) {
		s.q.QueryRowContext(ctx, `SELECT salt FROM deployment_gates WHERE deployment_id=?`, d.ID).Scan(&v)
		return v
	}
	if !strings.HasPrefix(raw(), secret.Prefix) {
		t.Fatalf("existing salt stored in plain text: %s", raw())
	}
	g, err := s.GetDeployGate(ctx, d.ID)
	if err != nil || len(g.Salt) != 64 {
		t.Fatalf("%+v %v", g, err)
	}
	if err := s.SaveDeployGate(ctx, g); err != nil || !strings.HasPrefix(raw(), secret.Prefix) {
		t.Fatalf("saved salt: %s %v", raw(), err)
	}
}

func TestSaveCIRunIgnoresLateProgress(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	save := func(attempt int, status, conclusion string) string {
		t.Helper()
		if err := s.SaveCIRun(ctx, &CIRun{Repo: "Acme/App", SHA: "a", Kind: CIWorkflowRun, RunID: 1, Attempt: attempt, Status: status, Conclusion: conclusion}); err != nil {
			t.Fatal(err)
		}
		rs, err := s.ListCIRuns(ctx, "acme/app", "a")
		if err != nil || len(rs) != 1 {
			t.Fatalf("%v %v", rs, err)
		}
		return rs[0].Status + "/" + rs[0].Conclusion
	}
	save(1, "completed", "success")
	if got := save(1, "in_progress", ""); got != "completed/success" {
		t.Errorf("late in_progress reopened a finished run: %s", got)
	}
	if got := save(2, "queued", ""); got != "queued/" {
		t.Errorf("a new attempt must be waited for: %s", got)
	}
}

// CI is checked again right before the release, so its records must last as long as the deployment waits.
func TestCIRunsOutliveRetentionWhileWaiting(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	p := &Project{Name: "p"}
	env, err := s.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{ProjectID: p.ID, Name: "web", SourceType: "repo"}
	if err := s.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &Instance{ServiceID: svc.ID, EnvironmentID: env.ID}
	if err := s.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	waiting := "waiting"
	if err := s.CreateDeployment(ctx, &Deployment{ServiceID: svc.ID, EnvironmentID: env.ID, InstanceID: in.ID, Trigger: "gitlab", Status: DepWaiting, CommitSHA: &waiting}); err != nil {
		t.Fatal(err)
	}
	save := func(sha string) {
		t.Helper()
		if err := s.SaveCIRun(ctx, &CIRun{Repo: "r", SHA: sha, Kind: CIPipeline, RunID: 1, Status: "completed", Conclusion: "success"}); err != nil {
			t.Fatal(err)
		}
	}
	save(waiting)
	save("done")
	if _, err := s.q.ExecContext(ctx, "UPDATE ci_runs SET updated_at=?", ts(time.Now().Add(-2*ciRunRetention))); err != nil {
		t.Fatal(err)
	}
	save("new")
	for sha, want := range map[string]int{waiting: 1, "done": 0, "new": 1} {
		if rs, err := s.ListCIRuns(ctx, "r", sha); err != nil || len(rs) != want {
			t.Errorf("%s: %v %v, want %d", sha, rs, err, want)
		}
	}
}
