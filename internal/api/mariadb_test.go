package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

type mariadbFixture struct {
	t             *testing.T
	st            *store.Store
	h             http.Handler
	run           *fakeRunner
	p             *store.Project
	env           *store.Environment
	owner, viewer func(*http.Request)
}

func newMariaDBFixture(t *testing.T) *mariadbFixture {
	t.Helper()
	ctx := context.Background()
	st := testStore(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	f := &mariadbFixture{t: t, st: st, run: &fakeRunner{}, p: &store.Project{Name: "shop"}}
	mgr := &deploy.Manager{Store: st, Docker: testDocker(), Cfg: deploy.Config{DataDir: t.TempDir()}, Log: log, Dispatch: func(string, string) {}}
	s := &Server{Store: st, Deploy: mgr, Events: &events.Bus{Store: st}, SessionKey: make([]byte, 32), Log: log, envOps: &fakeEnvOps{st: st}, dataExec: f.run}
	var err error
	if f.env, err = st.CreateProject(ctx, f.p); err != nil {
		t.Fatal(err)
	}
	owner := testUser(t, st, "mariadb-owner@example.com", store.RoleOwner)
	viewer := testUser(t, st, "mariadb-viewer@example.com", store.RoleViewer)
	if err := st.SetMember(ctx, f.p.ID, viewer.ID, store.RoleViewer); err != nil {
		t.Fatal(err)
	}
	f.owner, f.viewer = withCookie(testSessionCookie(t, s, owner)), withCookie(testSessionCookie(t, s, viewer))
	f.h = s.Handler()
	return f
}

func (f *mariadbFixture) call(auth func(*http.Request), method, path, body string) (int, map[string]any) {
	f.t.Helper()
	w := req(f.h, method, path, body, auth)
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// online은 kind 서비스를 만들고 실행 중인 배포를 붙인다. 돌려주는 것은 서비스 ID와 인스턴스 API 경로다.
func (f *mariadbFixture) online(kind string) (string, string, *store.Instance) {
	f.t.Helper()
	ctx := context.Background()
	code, out := f.call(f.owner, "POST", "/api/projects/"+f.p.ID+"/services", `{"source_type":"database","database_kind":"`+kind+`","name":"`+kind+`"}`)
	if code != 201 {
		f.t.Fatalf("create %s: %d %v", kind, code, out)
	}
	sid := out["id"].(string)
	in, err := f.st.GetInstanceFor(ctx, sid, f.env.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	d := &store.Deployment{ServiceID: sid, EnvironmentID: f.env.ID, InstanceID: in.ID, Status: store.DepLive, Trigger: "manual", NodeID: store.LocalNodeID,
		Containers: []string{"aven-" + kind + "-1"}, Image: in.Image, Env: map[string]string{"MARIADB_ROOT_PASSWORD": "my-secret", "MARIADB_DATABASE": "aven"}}
	if err := f.st.CreateDeployment(ctx, d); err != nil {
		f.t.Fatal(err)
	}
	f.st.SetInstanceStatus(ctx, in.ID, store.InstOnline, &d.ID)
	in, _ = f.st.GetInstanceFor(ctx, sid, f.env.ID)
	return sid, "/api/services/" + sid + "/instances/" + f.env.ID, in
}

func TestMariaDBCreate(t *testing.T) {
	f := newMariaDBFixture(t)
	body := `{"source_type":"database","database_kind":"mariadb","name":"db"}`
	if code, _ := f.call(f.viewer, "POST", "/api/projects/"+f.p.ID+"/services", body); code != 403 {
		t.Errorf("viewer create: %d", code)
	}
	code, out := f.call(f.owner, "POST", "/api/projects/"+f.p.ID+"/services", body)
	if code != 201 || out["database_kind"] != "mariadb" {
		t.Fatalf("create: %d %v", code, out)
	}
	in, err := f.st.GetInstanceFor(context.Background(), out["id"].(string), f.env.ID)
	if err != nil || in.Image == nil || !strings.HasPrefix(*in.Image, "mariadb:") || in.Variables["MARIADB_ROOT_PASSWORD"] == "" || in.HealthcheckType != "tcp" {
		t.Fatalf("instance: %+v %v", in, err)
	}
	vols, _ := f.st.ListVolumesByInstance(context.Background(), in.ID)
	if len(vols) != 1 || vols[0].MountPath != "/var/lib/mysql" {
		t.Errorf("volumes: %+v", vols)
	}
	data := mustGQL(t, f.h, f.owner, `mutation($p: String!) { serviceCreate(input: {projectId: $p, name: "gql-db", source: {databaseKind: "mariadb"}}) { id databaseKind } }`, map[string]any{"p": f.p.ID})
	if dig(data, "serviceCreate.databaseKind") != "mariadb" {
		t.Errorf("graphql: %v", data)
	}
	if code, out := f.call(f.owner, "GET", "/api/templates/mariadb", ""); code != 200 || out["key"] != "mariadb" {
		t.Errorf("template: %d %v", code, out)
	}
}

func TestMariaDBSourcePolicy(t *testing.T) {
	f := newMariaDBFixture(t)
	if err := f.st.SetAccessControlSettings(context.Background(), &store.AccessControlSettings{RestrictDeploymentSources: true, ApprovedGitHubOrgs: []string{"acme"}}); err != nil {
		t.Fatal(err)
	}
	_, path, _ := f.online("mariadb") // 내장 데이터베이스의 공식 이미지는 허용한다
	if code, out := f.call(f.owner, "PATCH", path, `{"image":"mariadb:11.4"}`); code != 200 {
		t.Errorf("another official version: %d %v", code, out)
	}
	if code, _ := f.call(f.owner, "PATCH", path, `{"image":"evil/mariadb:11.8"}`); code != 403 {
		t.Errorf("unofficial image: %d", code)
	}
}

// binlog PITR과 HA는 MySQL/다른 엔진 전용이다: 모든 진입점이 거부해야 한다.
func TestMariaDBRefusesPITRAndHA(t *testing.T) {
	f := newMariaDBFixture(t)
	_, path, in := f.online("mariadb")
	if code, out := f.call(f.owner, "GET", path+"/pitr", ""); code != 200 || out["supported"] != false || !strings.Contains(out["reason"].(string), "PostgreSQL and MySQL") {
		t.Errorf("status: %d %v", code, out)
	}
	for _, c := range [][3]string{
		{"PUT", "/pitr", `{"enabled":true}`},
		{"POST", "/pitr/base", ""},
		{"POST", "/pitr/restore", `{"target_time":"2026-12-01T00:00:00Z"}`},
	} {
		if code, out := f.call(f.owner, c[0], path+c[1], c[2]); code < 400 || code >= 500 {
			t.Errorf("%s %s: %d %v", c[0], c[1], code, out)
		}
	}
	if cfg, _ := f.st.GetDBPITRConfig(context.Background(), in.ID); cfg.Enabled {
		t.Error("point-in-time recovery was enabled")
	}
	if code, out := f.call(f.owner, "GET", path+"/ha", ""); code != 200 || out["eligible"] != false || !strings.Contains(out["problems"].([]any)[0].(string), "mariadb") {
		t.Errorf("ha status: %d %v", code, out)
	}
	if code, out := f.call(f.owner, "POST", path+"/ha", `{}`); code != 409 {
		t.Errorf("ha convert: %d %v", code, out)
	}
}

func TestMariaDBRestoreTargets(t *testing.T) {
	f := newMariaDBFixture(t)
	ctx := context.Background()
	mdb, _, mi := f.online("mariadb")
	my, _, _ := f.online("mysql")
	b := &store.DBBackup{ServiceID: mdb, EnvironmentID: f.env.ID, InstanceID: mi.ID, Kind: "mariadb", Status: "done", Trigger: "manual", ObjectKey: "x.sql.gz"}
	if err := f.st.CreateDBBackup(ctx, b); err != nil {
		t.Fatal(err)
	}
	b.Status = "done"
	if err := f.st.UpdateDBBackup(ctx, b); err != nil {
		t.Fatal(err)
	}
	path, body := "/api/db-backups/"+b.ID+"/restore", `{"service_id":"`+my+`"}`
	if code, _ := f.call(f.viewer, "POST", path, body); code != 403 {
		t.Errorf("viewer restore: %d", code)
	}
	if code, out := f.call(f.owner, "POST", path, body); code != 400 || !strings.Contains(out["error"].(string), "backup is mariadb but the target is mysql") {
		t.Errorf("mariadb backup into mysql: %d %v", code, out)
	}
}

func TestMariaDBDataBrowser(t *testing.T) {
	f := newMariaDBFixture(t)
	_, path, _ := f.online("mariadb")
	f.run.reply = func(stdin string) *node.ExecOutput {
		switch {
		case strings.Contains(stdin, "information_schema.tables"):
			return &node.ExecOutput{Stdout: []byte("schema\tname\tkind\trows\naven\tusers\ttable\t2\n")}
		case strings.Contains(stdin, "information_schema.COLUMNS"):
			return &node.ExecOutput{Stdout: []byte("name\ttype\tpk\nid\tint(11)\t1\nname\tvarchar(50)\t0\n")}
		}
		return &node.ExecOutput{Stdout: []byte("affected\n1\n")}
	}
	code, out := f.call(f.owner, "GET", path+"/data/tables", "")
	if code != 200 || out["kind"] != "mariadb" || dig(out, "tables.0.name") != "users" {
		t.Fatalf("tables: %d %v", code, out)
	}
	if env := strings.Join(f.run.last().Env, " "); !strings.Contains(env, "MYSQL_PWD=my-secret") || strings.Contains(strings.Join(f.run.last().Cmd, " "), "my-secret") {
		t.Errorf("credentials: %s", env)
	}
	edit := `{"pk":{"id":1},"set":{"name":"kim"}}`
	code, out = f.call(f.owner, "PATCH", path+"/data/tables/users/rows?schema=aven", edit)
	if code != 200 || out["affected"] != float64(1) || !strings.Contains(string(f.run.last().Stdin), "UPDATE `aven`.`users` SET") {
		t.Errorf("edit: %d %v %s", code, out, f.run.last().Stdin)
	}
	n := len(f.run.reqs)
	if code, _ := f.call(f.viewer, "PATCH", path+"/data/tables/users/rows?schema=aven", edit); code != 403 || len(f.run.reqs) != n {
		t.Errorf("viewer edit: %d", code)
	}
}
