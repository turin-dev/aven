package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/secret"
)

const varMarker = "S3CR3T-MARKER-VALUE"

var quietLog = slog.New(slog.NewTextHandler(io.Discard, nil))

func testBox(t testing.TB, fill byte) *secret.Box {
	t.Helper()
	b, err := secret.NewBox(bytes.Repeat([]byte{fill}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type varFixture struct {
	env, inst, dep, thread, run, cluster, stack string
}

// fillVariables는 변수 값이 들어가는 모든 열에 varMarker를 쓴다.
func fillVariables(t testing.TB, s *Store) varFixture {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ps, err := s.ListProjects(ctx)
	must(err)
	p := ps[0]
	f := varFixture{env: p.DefaultEnvironmentID}
	svc := &Service{ProjectID: p.ID, Name: "web", SourceType: "image"}
	must(s.CreateService(ctx, svc))
	vars := map[string]string{"SECRET": varMarker, "PLAIN": "x"}
	in := &Instance{ServiceID: svc.ID, EnvironmentID: f.env, Variables: vars}
	must(s.CreateInstance(ctx, in))
	f.inst = in.ID
	img := "img:1"
	d := &Deployment{ServiceID: svc.ID, EnvironmentID: f.env, InstanceID: in.ID, Trigger: "manual", VarsRaw: vars,
		Env: map[string]string{"SECRET": varMarker}, BuildCacheKey: "cache-" + strings.Repeat("a", 58), Image: &img}
	must(s.CreateDeployment(ctx, d))
	f.dep = d.ID
	must(s.SetSharedVars(ctx, f.env, map[string]string{"SHARED": varMarker}))
	must(s.SealVariables(ctx, in.ID, vars, []string{"SECRET"}))
	old := varMarker
	hc := &HACluster{ProjectID: p.ID, EnvironmentID: f.env, RootServiceID: svc.ID, Kind: "postgres", PrimaryServiceID: svc.ID,
		Status: HAActive, Saved: HASaved{Vars: map[string]*string{"PGPASSWORD": &old}}}
	must(s.CreateHACluster(ctx, hc, nil))
	f.cluster = hc.ID
	must(s.CreateTemplate(ctx, &UserTemplate{Key: "tpl", Name: "tpl", Visibility: TemplatePrivate, Definition: json.RawMessage(`{"v":"` + varMarker + `"}`)}))
	st := &Stack{ProjectID: p.ID, Name: "stack"}
	must(s.CreateStack(ctx, st))
	f.stack = st.ID
	must(s.PutStackEnv(ctx, &StackEnv{StackID: st.ID, EnvironmentID: f.env, Source: json.RawMessage(`{"env":"A=` + varMarker + `"}`)}))
	th := &AgentThread{UserID: BuiltinUserID, Title: "t", Messages: `["` + varMarker + `"]`}
	must(s.CreateAgentThread(ctx, th))
	f.thread = th.ID
	run := &AgentRun{ThreadID: th.ID, Pending: `{"set":"` + varMarker + `"}`}
	must(s.CreateAgentRun(ctx, BuiltinUserID, run))
	run.Response = "answer " + varMarker
	must(s.UpdateAgentRun(ctx, BuiltinUserID, run, AgentRunEvent{Kind: "message", Data: `{"text":"` + varMarker + `"}`}))
	f.run = run.ID
	return f
}

// checkVariables는 fillVariables가 쓴 값이 그대로 읽히는지 본다.
func checkVariables(t *testing.T, s *Store, f varFixture) {
	t.Helper()
	ctx := context.Background()
	in, err := s.GetInstance(ctx, f.inst)
	if err != nil || in.Variables["SECRET"] != varMarker || in.Variables["PLAIN"] != "x" {
		t.Errorf("instance: %+v %v", in, err)
	}
	d, err := s.GetDeployment(ctx, f.dep)
	if err != nil || d.VarsRaw["SECRET"] != varMarker || d.Env["SECRET"] != varMarker {
		t.Errorf("deployment: %+v %v", d, err)
	}
	if v, err := s.GetSharedVars(ctx, f.env); err != nil || v["SHARED"] != varMarker {
		t.Errorf("shared: %v %v", v, err)
	}
	if in != nil {
		if sealed, err := s.SealedKeys(ctx, f.inst, in.Variables); err != nil || !sealed["SECRET"] || sealed["PLAIN"] {
			t.Errorf("sealed keys: %v %v", sealed, err)
		}
	}
	if c, err := s.GetHACluster(ctx, f.cluster); err != nil || c.Saved.Vars["PGPASSWORD"] == nil || *c.Saved.Vars["PGPASSWORD"] != varMarker {
		t.Errorf("cluster: %+v %v", c, err)
	}
	if tp, err := s.GetTemplateByKey(ctx, "tpl"); err != nil || !json.Valid(tp.Definition) || !strings.Contains(string(tp.Definition), varMarker) {
		t.Errorf("template: %+v %v", tp, err)
	}
	if e, err := s.GetStackEnv(ctx, f.stack, f.env); err != nil || !strings.Contains(string(e.Source), varMarker) {
		t.Errorf("stack: %+v %v", e, err)
	}
	if th, err := s.GetAgentThread(ctx, BuiltinUserID, f.thread); err != nil || !strings.Contains(th.Messages, varMarker) {
		t.Errorf("thread: %+v %v", th, err)
	}
	if r, err := s.GetAgentRun(ctx, BuiltinUserID, f.run); err != nil || !strings.Contains(r.Pending, varMarker) || r.Response != "answer "+varMarker {
		t.Errorf("run: %+v %v", r, err)
	}
	if ev, err := s.AgentRunEvents(ctx, BuiltinUserID, f.run, 0); err != nil || len(ev) != 1 || !strings.Contains(ev[0].Data, varMarker) {
		t.Errorf("events: %+v %v", ev, err)
	}
	if c, err := s.BuildCacheCandidates(ctx, d.ServiceID, "cache-"+strings.Repeat("a", 58)); err != nil || len(c) != 1 {
		t.Errorf("build cache: %v %v", c, err)
	}
}

// plainTextIn은 DB의 모든 표와 열에서 needle이 평문으로 든 곳을 찾는다.
func plainTextIn(t *testing.T, s *Store, needle string) []string {
	t.Helper()
	ctx := context.Background()
	keys, err := s.selectKeys(ctx, "sqlite_master", []string{"name"}, `type='table'`)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, k := range keys {
		table := fmt.Sprint(k[0])
		cols, err := s.tableColumns(ctx, table)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cols {
			var n int
			if err := s.q.QueryRowContext(ctx, `SELECT count(*) FROM "`+table+`" WHERE instr(CAST("`+c+`" AS TEXT), ?)>0`, needle).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n > 0 {
				out = append(out, table+"."+c)
			}
		}
	}
	return out
}

func openAt(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func dbFiles(t *testing.T, path string) []byte {
	t.Helper()
	var all []byte
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(path + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		all = append(all, b...)
	}
	return all
}

func backupsIn(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func newPlainDB(t *testing.T) (string, varFixture) {
	t.Helper()
	data, err := migratedDB()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "aven.db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s := openAt(t, path)
	f := fillVariables(t, s)
	// 덮어쓴 예전 값과 지운 행은 빈 공간에 남는다.
	ctx := context.Background()
	if err := s.SetSetting(ctx, "junk", strings.Repeat(varMarker, 5000)); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSetting(ctx, "junk"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return path, f
}

func TestEncryptVariables(t *testing.T) {
	ctx := context.Background()
	path, f := newPlainDB(t)
	backups := filepath.Join(filepath.Dir(path), "backups")
	if !bytes.Contains(dbFiles(t, path), []byte(varMarker)) {
		t.Fatal("precondition: plain text on disk")
	}
	s := openAt(t, path)
	if got := plainTextIn(t, s, varMarker); len(got) < 10 {
		t.Fatalf("precondition: plain text columns %v", got)
	}
	s.SetSecretBox(testBox(t, 1))
	checkVariables(t, s, f) // 암호화하기 전에도 읽힌다
	for i := 0; i < 2; i++ {
		if err := s.EncryptVariables(ctx, backups, quietLog); err != nil {
			t.Fatal(err)
		}
		checkVariables(t, s, f)
	}
	if got := plainTextIn(t, s, varMarker); len(got) != 0 {
		t.Errorf("plain text left in %v", got)
	}
	if n := bytes.Count(dbFiles(t, path), []byte(varMarker)); n != 0 {
		t.Errorf("plain text left in free pages or the WAL: %d", n)
	}
	st, err := s.variableEncryptionState(ctx)
	if err != nil || st.scrubPending || st.keyCheck == "" {
		t.Errorf("state %+v %v", st, err)
	}
	files := backupsIn(t, backups)
	if len(files) != 1 || filepath.Base(files[0]) != st.backup {
		t.Fatalf("backups %v, recorded %q", files, st.backup)
	}
	if fi, err := os.Stat(files[0]); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("backup mode %v %v", fi.Mode(), err)
	}
	// 사본은 암호화 전 상태 그대로다.
	old := openAt(t, files[0])
	checkVariables(t, old, f)

	// 다시 열어도 같은 키로 읽힌다.
	s.Close()
	s = openAt(t, path)
	s.SetSecretBox(testBox(t, 1))
	if err := s.CheckMasterKey(ctx); err != nil {
		t.Fatal(err)
	}
	checkVariables(t, s, f)
}

// 키를 넣은 뒤의 모든 쓰기는 암호문이다. 변수 값을 담는 열을 새로 만들었는데 암호화를 빠뜨리면 fillVariables에 넣을 때 여기서 걸린다.
func TestVariableWritesAreEncrypted(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	s.SetSecretBox(testBox(t, 1))
	dir := filepath.Join(t.TempDir(), "backups")
	if err := s.EncryptVariables(ctx, dir, quietLog); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a new database needs no copy: %v", err)
	}
	f := fillVariables(t, s)
	in, _ := s.GetInstance(ctx, f.inst)
	in.Variables["SECRET"] = varMarker
	if err := s.UpdateInstanceConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	d, _ := s.GetDeployment(ctx, f.dep)
	for i := 0; i < 2; i++ { // 읽은 배포를 다시 써도 build cache key를 두 번 바꾸지 않는다
		if err := s.UpdateDeployment(ctx, d); err != nil {
			t.Fatal(err)
		}
		d, _ = s.GetDeployment(ctx, f.dep)
	}
	c, _ := s.GetHACluster(ctx, f.cluster)
	if err := s.UpdateHACluster(ctx, c); err != nil {
		t.Fatal(err)
	}
	tp, _ := s.GetTemplateByKey(ctx, "tpl")
	if err := s.UpdateTemplate(ctx, tp); err != nil {
		t.Fatal(err)
	}
	th, _ := s.GetAgentThread(ctx, BuiltinUserID, f.thread)
	if err := s.SaveAgentThread(ctx, th); err != nil {
		t.Fatal(err)
	}
	checkVariables(t, s, f)
	if got := plainTextIn(t, s, varMarker); len(got) != 0 {
		t.Errorf("plain text written to %v", got)
	}
	// 키 없는 해시로 값을 대입해 볼 수 없다.
	if got := plainTextIn(t, s, SealHash(f.inst, "SECRET", varMarker)); len(got) != 0 {
		t.Errorf("unkeyed hash of a sealed value in %v", got)
	}
	if err := s.InterruptAgentRuns(ctx); err != nil {
		t.Fatal(err)
	}
	ev, err := s.AgentRunEvents(ctx, BuiltinUserID, f.run, 1)
	if err != nil || len(ev) != 1 || !strings.Contains(ev[0].Data, "server restarted") {
		t.Errorf("interrupted run: %+v %v", ev, err)
	}
	if plain, err := s.hasPlainVariables(ctx); err != nil || plain {
		t.Errorf("plain rows after normal use: %v %v", plain, err)
	}
}

// 다른 키나 키 없음은 빈 변수가 아니라 에러이고, 아무것도 바꾸지 않는다.
func TestWrongMasterKeyFailsLoudly(t *testing.T) {
	ctx := context.Background()
	path, f := newPlainDB(t)
	s := openAt(t, path)
	s.SetSecretBox(testBox(t, 1))
	if err := s.EncryptVariables(ctx, "", quietLog); err != nil {
		t.Fatal(err)
	}
	for name, box := range map[string]*secret.Box{"wrong key": testBox(t, 2), "no key": nil} {
		t.Run(name, func(t *testing.T) {
			want := ErrVariablesUnreadable
			if box == nil {
				want = ErrMasterKeyRequired
			}
			s.SetSecretBox(box)
			before := dbFiles(t, path)
			if err := s.CheckMasterKey(ctx); !errors.Is(err, want) {
				t.Errorf("CheckMasterKey: %v", err)
			}
			if err := s.EncryptVariables(ctx, "", quietLog); !errors.Is(err, want) {
				t.Errorf("EncryptVariables: %v", err)
			}
			if !bytes.Equal(before, dbFiles(t, path)) {
				t.Error("database changed")
			}
			errs := map[string]error{}
			_, errs["instance"] = s.GetInstance(ctx, f.inst)
			_, errs["instances"] = s.ListInstances(ctx)
			_, errs["deployment"] = s.GetDeployment(ctx, f.dep)
			_, errs["deployments"] = s.ListDeployments(ctx, f.inst, 10)
			_, errs["shared"] = s.GetSharedVars(ctx, f.env)
			_, errs["cluster"] = s.GetHACluster(ctx, f.cluster)
			_, errs["templates"] = s.ListTemplates(ctx)
			_, errs["stack"] = s.GetStackEnv(ctx, f.stack, f.env)
			_, errs["thread"] = s.GetAgentThread(ctx, BuiltinUserID, f.thread)
			_, errs["run"] = s.GetAgentRun(ctx, BuiltinUserID, f.run)
			_, errs["events"] = s.AgentRunEvents(ctx, BuiltinUserID, f.run, 0)
			for what, err := range errs {
				if !errors.Is(err, want) {
					t.Errorf("%s: %v", what, err)
				}
			}
		})
	}
	s.SetSecretBox(testBox(t, 1))
	checkVariables(t, s, f)
}

// 이미 암호화된 행이 섞여 있어도 된다. 다른 키로 암호화된 행이 있으면 아무것도 바꾸지 않고 멈추고, 사본도 남기지 않는다.
func TestEncryptVariablesMixedRows(t *testing.T) {
	ctx := context.Background()
	path, f := newPlainDB(t)
	backups := filepath.Join(filepath.Dir(path), "backups")
	s := openAt(t, path)
	right, wrong := testBox(t, 1), testBox(t, 2)
	set := func(v string) {
		t.Helper()
		if _, err := s.q.ExecContext(ctx, `UPDATE shared_variables SET data=?`, v); err != nil {
			t.Fatal(err)
		}
	}
	set(wrong.Seal(`{"SHARED":"other"}`))
	s.SetSecretBox(right)
	for i := 0; i < 2; i++ {
		if err := s.EncryptVariables(ctx, backups, quietLog); !errors.Is(err, ErrVariablesUnreadable) {
			t.Fatalf("want an error for a row sealed with another key, got %v", err)
		}
	}
	if enc, _ := s.VariablesEncrypted(ctx); enc {
		t.Error("marked as encrypted after a failure")
	}
	var raw string
	s.q.QueryRowContext(ctx, `SELECT variables FROM instances WHERE id=?`, f.inst).Scan(&raw)
	if !strings.Contains(raw, varMarker) {
		t.Errorf("failed conversion was not rolled back: %s", raw)
	}
	if files := backupsIn(t, backups); len(files) != 0 {
		t.Errorf("copies left after failures: %v", files)
	}
	sealed := right.Seal(`{"SHARED":"` + varMarker + `"}`)
	set(sealed)
	if err := s.EncryptVariables(ctx, backups, quietLog); err != nil {
		t.Fatal(err)
	}
	s.q.QueryRowContext(ctx, `SELECT data FROM shared_variables`).Scan(&raw)
	if raw != sealed {
		t.Error("an encrypted row was encrypted again")
	}
	checkVariables(t, s, f)
}

// 암호화를 커밋하기 전에 죽은 서버가 남긴 사본은 진짜 사본 이름을 쓰지 않고, 다음 시작 때 지워진다.
func TestEncryptVariablesRemovesInterruptedCopies(t *testing.T) {
	ctx := context.Background()
	path, f := newPlainDB(t)
	backups := filepath.Join(filepath.Dir(path), "backups")
	s := openAt(t, path)
	s.SetSecretBox(testBox(t, 1))
	if _, err := s.backupBeforeEncryption(ctx, backups); err != nil { // 여기서 죽었다
		t.Fatal(err)
	}
	left := backupsIn(t, backups)
	if len(left) != 1 || strings.HasSuffix(left[0], ".db") {
		t.Fatalf("unfinished copy looks like a finished one: %v", left)
	}
	os.WriteFile(left[0]+"-journal", nil, 0o600)
	if err := s.EncryptVariables(ctx, backups, quietLog); err != nil {
		t.Fatal(err)
	}
	files := backupsIn(t, backups)
	st, err := s.variableEncryptionState(ctx)
	if err != nil || len(files) != 1 || filepath.Base(files[0]) != st.backup || !strings.HasSuffix(st.backup, ".db") {
		t.Fatalf("backups %v, recorded %q, %v", files, st.backup, err)
	}
	checkVariables(t, openAt(t, files[0]), f)
}

func TestEncryptVariablesNeedsBackup(t *testing.T) {
	path, _ := newPlainDB(t)
	s := openAt(t, path)
	s.SetSecretBox(testBox(t, 1))
	notDir := filepath.Join(filepath.Dir(path), "file")
	os.WriteFile(notDir, nil, 0o600)
	if err := s.EncryptVariables(context.Background(), notDir, quietLog); err == nil {
		t.Fatal("converted without a copy of the old database")
	}
	if got := plainTextIn(t, s, varMarker); len(got) < 10 {
		t.Errorf("rows changed without a copy: %v", got)
	}
}

// 행 하나가 깨졌을 때도 빈 변수로 바꾸지 않는다.
func TestCorruptVariablesAreErrors(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	s.SetSecretBox(testBox(t, 1))
	f := fillVariables(t, s)
	var raw string
	s.q.QueryRowContext(ctx, `SELECT variables FROM instances WHERE id=?`, f.inst).Scan(&raw)
	for _, bad := range []string{raw[:len(raw)-8], secret.Prefix, `{"SECRET":"` + varMarker} {
		s.q.ExecContext(ctx, `UPDATE instances SET variables=? WHERE id=?`, bad, f.inst)
		in, err := s.GetInstance(ctx, f.inst)
		if err == nil {
			t.Fatalf("%q read as %v", bad, in.Variables)
		}
		if strings.Contains(err.Error(), varMarker) {
			t.Errorf("error leaks the value: %v", err)
		}
	}
	for _, empty := range []string{"", "{}", "null"} {
		s.q.ExecContext(ctx, `UPDATE instances SET variables=? WHERE id=?`, empty, f.inst)
		if in, err := s.GetInstance(ctx, f.inst); err != nil || in.Variables == nil || len(in.Variables) != 0 {
			t.Errorf("%q: %+v %v", empty, in, err)
		}
	}
}

// 이전 aven-server는 schema_version을 정수로 읽는다. 암호화한 DB에서는 그 읽기가 실패해 시작하지 않아야 한다.
func TestEncryptedDatabaseRefusesOldServers(t *testing.T) {
	ctx := context.Background()
	path, f := newPlainDB(t)
	s := openAt(t, path)
	old := func() error {
		var v int
		return s.db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v)
	}
	if err := old(); err != nil {
		t.Fatalf("before encryption: %v", err)
	}
	s.SetSecretBox(testBox(t, 1))
	if err := s.EncryptVariables(ctx, "", quietLog); err != nil {
		t.Fatal(err)
	}
	if err := old(); err == nil || !strings.Contains(err.Error(), "variables are encrypted") {
		t.Fatalf("an old server would start: %v", err)
	}
	// 이후의 마이그레이션도 표시를 유지한다.
	if _, err := s.db.ExecContext(ctx, `UPDATE schema_version SET version=?`, fmt.Sprint(len(migrations)-1)+sealedVersionNote); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = openAt(t, path)
	var raw string
	s.db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&raw)
	if v, sealed, err := parseSchemaVersion(raw); v != len(migrations) || !sealed || err != nil {
		t.Errorf("version after a later migration: %q", raw)
	}
	s.SetSecretBox(testBox(t, 1))
	checkVariables(t, s, f)
}

// 설치 스크립트는 이 문장으로 업그레이드가 변수를 암호화하는지 알아내고 master.key 백업을 경고한다.
func TestInstallersKnowEncryptionMark(t *testing.T) {
	for name, re := range map[string]string{
		"install-server.sh":  "ENC_MARK=\"([^\"]+)\"",
		"install-server.ps1": "\\$mark = '([^']+)'",
	} {
		b, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(re).FindSubmatch(b)
		if m == nil || !strings.Contains(sealedVersionNote, string(m[1])) {
			t.Errorf("%s does not look for the text in sealedVersionNote", name)
		}
	}
}

// VACUUM을 건너뛴 큰 DB는 표시를 남겨 다음 시작 때 다시 알린다.
func TestScrubPostponedForLargeDatabase(t *testing.T) {
	ctx := context.Background()
	path, _ := newPlainDB(t)
	s := openAt(t, path)
	s.SetSecretBox(testBox(t, 1))
	s.db.ExecContext(ctx, `UPDATE variable_encryption SET scrub_pending=1`)
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	s.scrubVariables(ctx, log, 1)
	if st, _ := s.variableEncryptionState(ctx); !st.scrubPending || !strings.Contains(out.String(), "too large") {
		t.Errorf("state %+v log %s", st, out.String())
	}
	if !bytes.Contains(dbFiles(t, path), []byte(varMarker)) {
		t.Fatal("precondition: old plain text in free pages")
	}
	if err := s.EncryptVariables(ctx, "", quietLog); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.variableEncryptionState(ctx); st.scrubPending || bytes.Contains(dbFiles(t, path), []byte(varMarker)) {
		t.Errorf("not scrubbed: %+v", st)
	}
}

func TestRestorePreEncryptionBackup(t *testing.T) {
	ctx := context.Background()
	path, f := newPlainDB(t)
	backups := filepath.Join(filepath.Dir(path), "backups")
	if enc, _, err := VariablesEncryptedAt(path); enc || err != nil {
		t.Fatalf("plain database: %v %v", enc, err)
	}
	if enc, _, err := VariablesEncryptedAt(path + ".missing"); enc || err != nil {
		t.Fatalf("missing database: %v %v", enc, err)
	}
	s := openAt(t, path)
	s.SetSecretBox(testBox(t, 1))
	if err := s.EncryptVariables(ctx, backups, quietLog); err != nil {
		t.Fatal(err)
	}
	s.Close()
	enc, name, err := VariablesEncryptedAt(path)
	if !enc || name == "" || err != nil {
		t.Fatalf("encrypted database: %v %q %v", enc, name, err)
	}
	for _, bad := range []string{"", ".", "../aven.db", "missing.db"} {
		if err := RestorePreEncryptionBackup(path, backups, bad); err == nil {
			t.Errorf("restored from %q", bad)
		}
	}
	if enc, _, _ := VariablesEncryptedAt(path); !enc {
		t.Fatal("a failed restore changed the database")
	}
	if err := RestorePreEncryptionBackup(path, backups, name); err != nil {
		t.Fatal(err)
	}
	if n := backupsIn(t, backups); len(n) != 1 {
		t.Errorf("copy should stay: %v", n)
	}
	s = openAt(t, path) // 키 없이 읽힌다: 이전 서버가 쓰던 상태다
	var v int
	if err := s.db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v); err != nil {
		t.Errorf("an old server cannot open the restored database: %v", err)
	}
	checkVariables(t, s, f)
}

// 마이그레이션 자체는 키 없이 돌고, 되돌린 schema_version에서 다시 돌려도 된다.
func TestVariableEncryptionMigrationRepeats(t *testing.T) {
	s := openTestStore(t)
	for i := 0; i < 2; i++ {
		if err := migrateVariableEncryption(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	if enc, err := s.VariablesEncrypted(context.Background()); enc || err != nil {
		t.Fatalf("%v %v", enc, err)
	}
	var n int
	if err := s.q.QueryRowContext(context.Background(), `SELECT count(*) FROM variable_encryption`).Scan(&n); err != nil || n != 1 || errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("rows %d %v", n, err)
	}
}

// 인스턴스 200개(변수 30개씩)의 목록을 평문과 암호문으로 읽는다.
func BenchmarkListInstances(b *testing.B) {
	for _, mode := range []string{"plain", "encrypted"} {
		b.Run(mode, func(b *testing.B) {
			ctx := context.Background()
			s, err := openMigratedCopy(b)
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			if mode == "encrypted" {
				s.SetSecretBox(testBox(b, 1))
			}
			ps, _ := s.ListProjects(ctx)
			vars := map[string]string{}
			for i := 0; i < 30; i++ {
				vars[fmt.Sprintf("VARIABLE_NAME_%d", i)] = strings.Repeat("v", 60)
			}
			for i := 0; i < 200; i++ {
				svc := &Service{ProjectID: ps[0].ID, Name: fmt.Sprintf("svc-%d", i), SourceType: "image"}
				if err := s.CreateService(ctx, svc); err != nil {
					b.Fatal(err)
				}
				if err := s.CreateInstance(ctx, &Instance{ServiceID: svc.ID, EnvironmentID: ps[0].DefaultEnvironmentID, Variables: vars}); err != nil {
					b.Fatal(err)
				}
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if l, err := s.ListInstances(ctx); err != nil || len(l) != 200 {
					b.Fatal(len(l), err)
				}
			}
		})
	}
}

// 배포 5000개를 암호화하고 DB를 다시 쓰는 데 걸리는 시간이다(업그레이드 때 한 번).
func BenchmarkEncryptVariables(b *testing.B) {
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		ctx := context.Background()
		s, err := openMigratedCopy(b)
		if err != nil {
			b.Fatal(err)
		}
		f := fillVariables(b, s)
		if _, err := s.q.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<5000)
			INSERT INTO deployments (id, service_id, environment_id, instance_id, status, trigger, created_at, vars_raw, env)
			SELECT 'dep_b'||i, 'svc', 'env', ?, 'removed', 'manual', '2026-01-01', json_object('A', hex(zeroblob(1500))), json_object('A', hex(zeroblob(1500))) FROM n`, f.inst); err != nil {
			b.Fatal(err)
		}
		s.SetSecretBox(testBox(b, 1))
		b.StartTimer()
		if err := s.EncryptVariables(ctx, filepath.Join(b.TempDir(), "b"), quietLog); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		s.Close()
	}
}
