package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/catalog"
	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

// confFixture는 postgres 서비스 하나와 권한 계층을 갖춘 서버다(소켓을 열지 않는다).
type confFixture struct {
	st   *store.Store
	srv  *Server
	h    http.Handler
	p    *store.Project
	prod *store.Environment
	in   *store.Instance
	base string
}

func newConfFixture(t *testing.T) *confFixture {
	t.Helper()
	ctx := context.Background()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &confFixture{st: st, p: &store.Project{Name: "acme"}}
	mgr := &deploy.Manager{Store: st, Docker: testDocker(), Cfg: deploy.Config{DataDir: t.TempDir()}, Dispatch: func(_, _ string) {}}
	f.srv = &Server{Store: st, Deploy: mgr, Events: &events.Bus{Store: st}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		AdminPassword: "password123", APIToken: "legacy-token", SessionKey: []byte("0123456789abcdef0123456789abcdef")}
	f.h = f.srv.Handler()
	if f.prod, err = st.CreateProject(ctx, f.p); err != nil {
		t.Fatal(err)
	}
	kind := "postgres"
	svc := &store.Service{ProjectID: f.p.ID, Name: "db", SourceType: "database", DatabaseKind: &kind}
	if err := st.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	f.in = &store.Instance{ServiceID: svc.ID, EnvironmentID: f.prod.ID, NodeID: store.LocalNodeID}
	def, _ := catalog.DatabaseService(kind)
	def.ApplyToInstance(f.in)
	if err := st.CreateInstance(ctx, f.in); err != nil {
		t.Fatal(err)
	}
	f.base = "/api/services/" + svc.ID + "/instances/" + f.prod.ID
	return f
}

func (f *confFixture) call(t *testing.T, method, path, body string, auth func(*http.Request), want int) map[string]any {
	t.Helper()
	w := req(f.h, method, path, body, auth)
	if w.Code != want {
		t.Errorf("%s %s %s: %d %s, want %d", method, path, body, w.Code, w.Body, want)
	}
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func TestBackupConfidencePermissions(t *testing.T) {
	ctx := context.Background()
	f := newConfFixture(t)
	viewer := testUser(t, f.st, "viewer@example.com", store.RoleMember)
	if err := f.st.SetMember(ctx, f.p.ID, viewer.ID, store.RoleViewer); err != nil {
		t.Fatal(err)
	}
	stranger := testUser(t, f.st, "stranger@example.com", store.RoleMember)
	va, sa := withCookie(testSessionCookie(t, f.srv, viewer)), withCookie(testSessionCookie(t, f.srv, stranger))
	for _, p := range []string{"/db-verifications", "/db-restores", "/db-backups/freshness"} {
		f.call(t, "GET", f.base+p, "", va, 200)
		f.call(t, "GET", f.base+p, "", sa, 404)
		f.call(t, "GET", f.base+p, "", nil, 401)
	}
	f.call(t, "POST", f.base+"/db-verifications", "", va, 403)
	f.call(t, "PUT", f.base+"/db-verifications/config", `{"enabled":true}`, va, 403)
	f.call(t, "POST", f.base+"/db-verifications", "", sa, 404)
	f.call(t, "PUT", f.base+"/db-verifications/config", `{"enabled":true}`, sa, 404)
	if cfg, _ := f.st.GetDBVerifyConfig(ctx, f.in.ID); cfg.Enabled {
		t.Error("a refused request changed the schedule")
	}
}

func TestDBVerificationAPI(t *testing.T) {
	ctx := context.Background()
	f := newConfFixture(t)
	admin := withBearer("legacy-token")
	out := f.call(t, "GET", f.base+"/db-verifications", "", admin, 200)
	if out["supported"] != true || len(out["runs"].([]any)) != 0 || out["config"].(map[string]any)["enabled"] != false {
		t.Errorf("status: %v", out)
	}
	f.call(t, "POST", f.base+"/db-verifications", "", admin, 409) // 성공한 백업이 없다
	f.call(t, "PUT", f.base+"/db-verifications/config", `{"enabled":true,"cron":"nope"}`, admin, 400)
	if out = f.call(t, "PUT", f.base+"/db-verifications/config", `{"enabled":true,"cron":"0 6 * * *"}`, admin, 200); out["cron"] != "0 6 * * *" {
		t.Errorf("config: %v", out)
	}
	entries, err := f.st.ListAudit(ctx, 50)
	if err != nil || len(entries) == 0 || entries[0].Kind != "database.verify_schedule" {
		t.Errorf("audit: %+v %v", entries, err)
	}

	// Docker가 없으면 백업이 있어도 검증은 실패로 끝나고 요청은 202다.
	b := &store.DBBackup{ServiceID: f.in.ServiceID, EnvironmentID: f.prod.ID, InstanceID: f.in.ID, Kind: "postgres", Status: "done", Trigger: "manual", ObjectKey: "missing"}
	if err := f.st.CreateDBBackup(ctx, b); err != nil {
		t.Fatal(err)
	}
	f.call(t, "POST", f.base+"/db-verifications", `{"backup_id":"dbb_other"}`, admin, 400)
	if out = f.call(t, "POST", f.base+"/db-verifications", "", admin, 202); out["status"] != "queued" || out["backup_id"] != b.ID {
		t.Errorf("start: %v", out)
	}
	for i := 0; ; i++ {
		vs, _ := f.st.ListDBVerifications(ctx, f.in.ID)
		if len(vs) == 1 && vs[0].Status == store.VerifyFailed {
			break
		}
		if i > 200 {
			t.Fatalf("runs: %+v", vs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestDBVerificationRemoteNodeIsUnsupported(t *testing.T) {
	ctx := context.Background()
	f := newConfFixture(t)
	f.st.CreateJoinToken(ctx, "h", "remote", time.Now().Add(time.Hour), store.NodeTraits{})
	n, err := f.st.ConsumeJoinToken(ctx, "h", "")
	if err != nil {
		t.Fatal(err)
	}
	dep := &store.Deployment{ServiceID: f.in.ServiceID, EnvironmentID: f.prod.ID, InstanceID: f.in.ID, Status: store.DepLive, Trigger: "manual", NodeID: n.ID}
	if err := f.st.CreateDeployment(ctx, dep); err != nil {
		t.Fatal(err)
	}
	f.st.SetInstanceStatus(ctx, f.in.ID, store.InstOnline, &dep.ID)
	admin := withBearer("legacy-token")
	out := f.call(t, "GET", f.base+"/db-verifications", "", admin, 200)
	if reason, _ := out["reason"].(string); out["supported"] != false || !strings.Contains(reason, "remote node") {
		t.Errorf("status: %v", out)
	}
	f.call(t, "POST", f.base+"/db-verifications", "", admin, 400)
	f.call(t, "PUT", f.base+"/db-verifications/config", `{"enabled":true}`, admin, 400)
	f.call(t, "PUT", f.base+"/db-verifications/config", `{"enabled":false}`, admin, 200)
}

func TestBackupAlertConfigAndRestoreHistoryAPI(t *testing.T) {
	ctx := context.Background()
	f := newConfFixture(t)
	admin := withBearer("legacy-token")
	cfg := f.base + "/db-backups/config"
	if out := f.call(t, "PUT", cfg, `{"enabled":true,"cron":"0 3 * * *"}`, admin, 200); out["alert_after_hours"] != nil {
		t.Errorf("default must be automatic: %v", out)
	}
	if out := f.call(t, "GET", f.base+"/db-backups/freshness", "", admin, 200); out["enabled"] != true || out["automatic"] != true || out["alert_after_hours"] != 26.0 {
		t.Errorf("freshness: %v", out)
	}
	for _, bad := range []string{"-1", "8761", `"12"`, "1.5"} {
		f.call(t, "PUT", cfg, `{"alert_after_hours":`+bad+"}", admin, 400)
	}
	f.call(t, "PUT", cfg, `{"alert_after_hours":48}`, admin, 200)
	if out := f.call(t, "PUT", cfg, `{"retention":3}`, admin, 200); out["alert_after_hours"] != 48.0 { // 없는 필드는 그대로 둔다
		t.Errorf("alert lost: %v", out)
	}
	if out := f.call(t, "PUT", cfg, `{"alert_after_hours":null}`, admin, 200); out["alert_after_hours"] != nil {
		t.Errorf("null must restore automatic: %v", out)
	}

	b := &store.DBBackup{ServiceID: f.in.ServiceID, EnvironmentID: f.prod.ID, InstanceID: f.in.ID, Kind: "postgres", Status: "done", Trigger: "manual"}
	if err := f.st.CreateDBBackup(ctx, b); err != nil {
		t.Fatal(err)
	}
	f.call(t, "GET", "/api/db-backups/"+b.ID+"/restore", "", admin, 404)
	j := &store.DBRestoreJob{Type: store.RestoreJobBackup, BackupID: b.ID, SourceInstanceID: f.in.ID, TargetInstanceID: f.in.ID, TargetServiceID: f.in.ServiceID, Status: "running", StartedAt: time.Now().UTC()}
	if err := f.st.CreateDBRestoreJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.InterruptDBRestoreJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if out := f.call(t, "GET", "/api/db-backups/"+b.ID+"/restore", "", admin, 200); out["status"] != "failed" || out["interrupted"] != true {
		t.Errorf("restore after restart: %v", out)
	}
	w := req(f.h, "GET", f.base+"/db-restores", "", admin)
	var jobs []store.DBRestoreJob
	if err := json.Unmarshal(w.Body.Bytes(), &jobs); err != nil || len(jobs) != 1 || jobs[0].ID != j.ID || !jobs[0].Interrupted {
		t.Errorf("history: %s", w.Body)
	}
}
