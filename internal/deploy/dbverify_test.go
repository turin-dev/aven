package deploy

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

// fakeDockerScript는 호출을 calls에 적고 run의 결과를 파일(out, err, code)로 정하는 docker다. down 파일이 있으면 응답하지 않는다.
const fakeDockerScript = `#!/bin/sh
D="$AVEN_FAKE_DOCKER"
echo "$*" >> "$D/calls"
[ -e "$D/down" ] && { echo "Cannot connect to the Docker daemon" >&2; exit 1; }
case "$1 $2" in
"volume inspect")
  for n do :; done
  [ -e "$D/vol-$n" ] || { echo "Error: No such volume: $n" >&2; exit 1; }
  echo '{"aven.managed":"true"}' ;;
"volume create") for n do :; done; : > "$D/vol-$n" ;;
"volume rm") for n do :; done; rm -f "$D/vol-$n" ;;
"run --rm")
  env > "$D/env"
  if [ -e "$D/block" ]; then while [ -e "$D/block" ]; do sleep 0.05; done; fi
  cat > "$D/stdin"
  cat "$D/out" 2>/dev/null
  cat "$D/err" >&2 2>/dev/null
  [ -e "$D/down-after" ] && mv "$D/down-after" "$D/down"
  exit "$(cat "$D/code" 2>/dev/null || echo 0)" ;;
"stop -t"|"rm -f") echo "Error: No such container" >&2; exit 1 ;;
esac
`

type verifyFixture struct {
	*scaleFixture
	t   *testing.T
	db  *store.Instance
	dir string // 가짜 docker의 상태
}

func newVerifyFixture(t *testing.T, kind, image string) *verifyFixture {
	t.Helper()
	ctx := context.Background()
	f := &verifyFixture{scaleFixture: newScaleFixture(t), t: t, dir: t.TempDir()}
	bin := filepath.Join(f.dir, "docker")
	if err := os.WriteFile(bin, []byte(fakeDockerScript), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AVEN_FAKE_DOCKER", f.dir)
	verifyJobs.cleanup.Lock() // Init already started cleanVerifications, which reads m.Docker
	f.m.Docker = &node.Docker{Bin: bin}
	verifyJobs.cleanup.Unlock()
	f.m.Events = &events.Bus{Store: f.st}
	svc := &store.Service{ProjectID: f.env.ProjectID, Name: "maindb", SourceType: "database", DatabaseKind: &kind}
	if err := f.st.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	f.db = &store.Instance{ServiceID: svc.ID, EnvironmentID: f.env.ID, NodeID: store.LocalNodeID,
		Variables: map[string]string{"POSTGRES_USER": "app", "POSTGRES_DB": "shop", "POSTGRES_PASSWORD": "prod-s3cret", "MYSQL_ROOT_PASSWORD": "prod-s3cret"}}
	f.db.Image = &image
	if err := f.st.CreateInstance(ctx, f.db); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetInstanceStatus(ctx, f.db.ID, store.InstOnline, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.st.CreateVolume(ctx, &store.Volume{ProjectID: f.env.ProjectID, EnvironmentID: f.env.ID, InstanceID: &f.db.ID, Name: "maindb-data", MountPath: "/var/lib/data"}); err != nil {
		t.Fatal(err)
	}
	f.reload()
	return f
}

func (f *verifyFixture) reload() {
	f.t.Helper()
	in, err := f.st.GetInstance(context.Background(), f.db.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	f.db = in
}

func (f *verifyFixture) set(name, data string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(data), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *verifyFixture) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(f.dir, name))
	return string(b)
}

// backup은 끝난 백업을 저장소 파일과 함께 만든다.
func (f *verifyFixture) backup(kind string, data []byte, at time.Time) *store.DBBackup {
	f.t.Helper()
	ctx := context.Background()
	b := &store.DBBackup{ServiceID: f.db.ServiceID, EnvironmentID: f.db.EnvironmentID, InstanceID: f.db.ID, Kind: kind, Status: "done", Trigger: "manual",
		SizeBytes: int64(len(data)), FinishedAt: &at, FileName: "b.dump"}
	b.ObjectKey = "maindb/" + store.NewID("x")
	if err := f.st.CreateDBBackup(ctx, b); err != nil {
		f.t.Fatal(err)
	}
	st, err := f.m.BackupStorageFor(ctx, "")
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := st.Put(ctx, b.ObjectKey, bytes.NewReader(data)); err != nil {
		f.t.Fatal(err)
	}
	return b
}

func (f *verifyFixture) verify() *store.DBVerification {
	f.t.Helper()
	v, err := f.m.StartDBVerification(context.Background(), f.db, "manual", "")
	if err != nil {
		f.t.Fatal(err)
	}
	return f.wait(v.ID)
}

// wait는 검증이 끝나고 인스턴스 자리가 풀릴 때까지 기다린다.
func (f *verifyFixture) wait(id string) *store.DBVerification {
	f.t.Helper()
	for i := 0; i < 400; i++ {
		vs, err := f.st.ListDBVerifications(context.Background(), f.db.ID)
		if err != nil {
			f.t.Fatal(err)
		}
		verifyJobs.Lock()
		_, busy := verifyJobs.active[f.db.ID]
		verifyJobs.Unlock()
		for _, v := range vs {
			if v.ID == id && v.FinishedAt != nil && !busy {
				return v
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	f.t.Fatal("verification did not finish")
	return nil
}

func (f *verifyFixture) kinds() string {
	f.t.Helper()
	es, err := f.st.ListEvents(context.Background(), f.env.ProjectID, "", 100)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for i := len(es) - 1; i >= 0; i-- {
		if k := es[i].Kind; strings.HasPrefix(k, "dbbackup.") || strings.HasPrefix(k, "alert.") || strings.HasPrefix(k, "pitr.") {
			out = append(out, k)
		}
	}
	return strings.Join(out, ",")
}

const passedOutput = "AVENVERIFY step start\nAVENVERIFY step restore\nAVENVERIFY step check\nAVENVERIFY tables 3\nAVENVERIFY rows 42\nAVENVERIFY step done\n"

func TestDBVerificationPassesInIsolation(t *testing.T) {
	f := newVerifyFixture(t, "postgres", "postgres:17-alpine")
	f.backup("postgres", []byte("older"), time.Now().Add(-time.Hour))
	time.Sleep(5 * time.Millisecond)
	latest := f.backup("postgres", []byte("latest dump"), time.Now())
	f.set("out", passedOutput)
	v := f.verify()
	if v.Status != store.VerifyPassed || v.BackupID != latest.ID || v.Step != "done" || v.Counts["tables"] != 3 || v.Counts["rows"] != 42 || v.DurationMS == nil || v.CleanupPending {
		t.Fatalf("verification: %+v", v)
	}
	if got := f.read("stdin"); got != "latest dump" {
		t.Errorf("container received %q", got)
	}
	calls := f.read("calls")
	name := verifyName(v.ID)
	for _, want := range []string{"--network none", "--memory 768m", "--cpus 1", "source=" + name + ",target=" + verifyDir, "--name " + name, "volume rm -f " + name} {
		if !strings.Contains(calls, want) {
			t.Errorf("docker calls miss %q:\n%s", want, calls)
		}
	}
	_, flags, _ := strings.Cut(calls, "run --rm")
	flags, _, _ = strings.Cut(flags, "--entrypoint") // 뒤는 스크립트다
	vols, _ := f.st.ListVolumesByInstance(context.Background(), f.db.ID)
	for _, bad := range []string{vols[0].DockerName, EnvNetwork(f.env.ID), " -p ", "--network-alias", "--label " + node.LabelService} {
		if strings.Contains(flags, bad) {
			t.Errorf("verification container is not isolated: found %q", bad)
		}
	}
	if env := f.read("env"); strings.Contains(env, "prod-s3cret") || !strings.Contains(env, "POSTGRES_USER=app") || !strings.Contains(env, "POSTGRES_DB=shop") {
		t.Errorf("container env: %s", env)
	}
	if k := f.kinds(); k != "dbbackup.verified" {
		t.Errorf("events: %s", k)
	}
}

func TestDBVerificationOutcomes(t *testing.T) {
	f := newVerifyFixture(t, "postgres", "postgres:17-alpine")
	b := f.backup("postgres", []byte("dump"), time.Now())
	for _, c := range []struct{ name, code, out, err, status, msg string }{
		{"restore error", "1", "AVENVERIFY step restore\n", "pg_restore: error: bad", store.VerifyFailed, "pg_restore: error: bad"},
		{"low disk", "75", "", "not enough free disk space", store.VerifySkipped, "disk"},
		{"memory limit", "76", "", "ran out of its memory limit", store.VerifySkipped, "memory"},
		{"image", "78", "", "no docker-entrypoint.sh", store.VerifySkipped, "entrypoint"},
		{"docker cannot start it", "125", "", "docker: pull access denied", store.VerifySkipped, "pull access denied"},
		{"killed", "137", "", "", store.VerifySkipped, "killed"},
		{"no result", "0", "AVENVERIFY step check\n", "", store.VerifyFailed, "without checking"},
	} {
		f.set("code", c.code)
		f.set("out", c.out)
		f.set("err", c.err)
		v := f.verify()
		if v.Status != c.status || v.Error == nil || !strings.Contains(*v.Error, c.msg) || v.CleanupPending {
			t.Errorf("%s: %+v err=%v", c.name, v, derefStr(v.Error))
		}
	}
	// 기록한 크기와 다른(잘린) 파일은 도구가 성공이라고 해도 실패다.
	f.set("code", "0")
	f.set("out", passedOutput)
	st, _ := f.m.BackupStorageFor(context.Background(), "")
	st.Put(context.Background(), b.ObjectKey, strings.NewReader("du"))
	if v := f.verify(); v.Status != store.VerifyFailed || !strings.Contains(*v.Error, "truncated") {
		t.Errorf("truncated file: %+v %s", v, derefStr(v.Error))
	}
	if k := f.kinds(); strings.Count(k, "dbbackup.verify_failed") != 3 || strings.Count(k, "dbbackup.verify_skipped") != 5 {
		t.Errorf("events: %s", k)
	}
}

func TestDBVerificationGunzipsMySQL(t *testing.T) {
	f := newVerifyFixture(t, "mysql", "mysql:8.4")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Write([]byte("CREATE DATABASE shop;"))
	gz.Close()
	f.backup("mysql", buf.Bytes(), time.Now())
	f.set("out", passedOutput)
	if v := f.verify(); v.Status != store.VerifyPassed {
		t.Fatalf("%+v %s", v, derefStr(v.Error))
	}
	if f.read("stdin") != "CREATE DATABASE shop;" {
		t.Errorf("stdin %q", f.read("stdin"))
	}
	// entrypoint는 비밀번호 없는 root로 초기화하므로 MYSQL_PWD가 환경에 있으면 안 된다.
	if env := f.read("env"); strings.Contains(env, "\nMYSQL_PWD=") || !strings.Contains(env, "MYSQL_ROOT_PASSWORD=") || strings.Contains(env, "prod-s3cret") {
		t.Errorf("env: %s", env)
	}
}

func TestDBVerificationRefusals(t *testing.T) {
	ctx := context.Background()
	f := newVerifyFixture(t, "postgres", "postgres:17-alpine")
	if _, err := f.m.StartDBVerification(ctx, f.db, "manual", ""); !errors.Is(err, ErrVerifyNoBackup) {
		t.Errorf("no backup: %v", err)
	}
	b := f.backup("postgres", []byte("dump"), time.Now())
	if _, err := f.m.StartDBVerification(ctx, f.db, "manual", "dbb_other"); err == nil {
		t.Error("a backup of another database was accepted")
	}
	f.set("out", passedOutput)
	f.set("block", "")
	v, err := f.m.StartDBVerification(ctx, f.db, "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.StartDBVerification(ctx, f.db, "manual", ""); !errors.Is(err, ErrVerifyBusy) {
		t.Errorf("second verification: %v", err)
	}
	if err := f.m.DeleteDBBackup(ctx, b); !errors.Is(err, ErrBackupInUse) {
		t.Errorf("delete while verifying: %v", err)
	}
	if got := pruneDBBackupPlan([]*store.DBBackup{{ID: "new", Status: "done"}, b}, 1); len(got) != 0 {
		t.Errorf("backup in use was pruned")
	}
	os.Remove(filepath.Join(f.dir, "block"))
	f.wait(v.ID)

	remote := *f.db
	remote.NodeID = f.rid
	if _, err := f.m.StartDBVerification(ctx, &remote, "manual", ""); !errors.Is(err, ErrVerifyRemote) {
		t.Errorf("remote node: %v", err)
	}
	web := *f.in
	web.NodeID = store.LocalNodeID
	if _, err := f.m.StartDBVerification(ctx, &web, "manual", ""); !errors.Is(err, ErrVerifyUnsupported) {
		t.Errorf("not a database: %v", err)
	}
}

// Docker가 응답하지 않아 못 지운 임시 자원은 기록에 남아 나중에 지워진다.
func TestDBVerificationCleanupIsRetried(t *testing.T) {
	ctx := context.Background()
	f := newVerifyFixture(t, "postgres", "postgres:17-alpine")
	f.backup("postgres", []byte("dump"), time.Now())
	f.set("out", passedOutput)
	f.set("down-after", "")
	v := f.verify()
	vol := filepath.Join(f.dir, "vol-"+verifyName(v.ID))
	if _, err := os.Stat(vol); err != nil || !v.CleanupPending {
		t.Fatalf("cleanup must stay pending while docker is down: %+v %v", v, err)
	}
	f.m.cleanVerifications(ctx)
	if vs, _ := f.st.ListDBVerificationsToClean(ctx); len(vs) != 1 {
		t.Fatalf("pending: %d", len(vs))
	}
	os.Remove(filepath.Join(f.dir, "down"))
	f.m.cleanVerifications(ctx)
	if vs, _ := f.st.ListDBVerificationsToClean(ctx); len(vs) != 0 {
		t.Errorf("still pending: %d", len(vs))
	}
	if _, err := os.Stat(vol); !os.IsNotExist(err) {
		t.Errorf("temporary volume left: %v", err)
	}
}

func TestRecoverDBJobsAfterRestart(t *testing.T) {
	ctx := context.Background()
	f := newVerifyFixture(t, "postgres", "postgres:17-alpine")
	v := &store.DBVerification{ServiceID: f.db.ServiceID, EnvironmentID: f.db.EnvironmentID, InstanceID: f.db.ID, BackupID: "dbb_x", Kind: "postgres",
		Trigger: "manual", Status: store.VerifyRunning, CleanupPending: true}
	if err := f.st.CreateDBVerification(ctx, v); err != nil {
		t.Fatal(err)
	}
	f.set("vol-"+verifyName(v.ID), "")
	at := time.Now().UTC().Truncate(time.Second)
	for _, j := range []*store.DBRestoreJob{
		{Type: store.RestoreJobBackup, BackupID: "dbb_restart", SourceInstanceID: f.db.ID, TargetInstanceID: f.db.ID, TargetServiceID: f.db.ServiceID, InPlace: true, Status: "running", StartedAt: at},
		{Type: store.RestoreJobPITR, SourceInstanceID: f.db.ID, TargetInstanceID: f.db.ID, TargetServiceID: f.db.ServiceID, TargetTime: &at, Status: "running", Step: "WAL 재생", StartedAt: at},
	} {
		if err := f.st.CreateDBRestoreJob(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	f.m.recoverDBJobs(ctx)
	r, err := f.m.LastRestoreOf(ctx, "dbb_restart")
	if err != nil || r == nil || r.Status != "failed" || !r.Interrupted || r.Error == "" || r.FinishedAt == nil {
		t.Errorf("backup restore: %+v %v", r, err)
	}
	p, err := f.m.LastPITRRestoreOf(ctx, f.db.ID)
	if err != nil || p == nil || p.Status != "failed" || !p.Interrupted || p.Step != "WAL 재생" || !p.TargetTime.Equal(at) {
		t.Errorf("pitr restore: %+v %v", p, err)
	}
	if k := f.kinds(); !strings.Contains(k, "dbbackup.restore_failed") || !strings.Contains(k, "pitr.restore_failed") {
		t.Errorf("events: %s", k)
	}
	for i := 0; ; i++ {
		vs, _ := f.st.ListDBVerifications(ctx, f.db.ID)
		if len(vs) == 1 && vs[0].Status == store.VerifyInterrupted && !vs[0].CleanupPending {
			break
		}
		if i > 200 {
			t.Fatalf("not recovered: %+v", vs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "vol-"+verifyName(v.ID))); !os.IsNotExist(err) {
		t.Errorf("temporary volume left: %v", err)
	}
	// 두 번째 재시작은 이미 끝난 작업을 다시 알리지 않는다.
	before := f.kinds()
	f.m.recoverDBJobs(ctx)
	if f.kinds() != before {
		t.Error("finished jobs were reported again")
	}
}

func TestDBVerifyTickSkipsOncePerReason(t *testing.T) {
	ctx := context.Background()
	f := newVerifyFixture(t, "postgres", "postgres:17-alpine")
	if err := f.st.SetDBVerifyConfig(ctx, f.db.ID, &store.DBVerifyConfig{Enabled: true, Cron: "0 5 * * *"}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 5, 1, 5, 0, 0, 0, time.UTC)
	f.m.dbVerifyTick(ctx, at.Add(time.Minute)) // 일정이 아니다
	f.m.dbVerifyTick(ctx, at)
	f.m.dbVerifyTick(ctx, at.AddDate(0, 0, 1))
	vs, _ := f.st.ListDBVerifications(ctx, f.db.ID)
	if len(vs) != 2 || vs[0].Status != store.VerifySkipped || vs[0].Trigger != "schedule" {
		t.Fatalf("runs: %+v", vs)
	}
	if k := f.kinds(); k != "dbbackup.verify_skipped" {
		t.Errorf("events: %s", k)
	}
	f.backup("postgres", []byte("dump"), time.Now())
	f.set("out", passedOutput)
	f.m.dbVerifyTick(ctx, at.AddDate(0, 0, 2))
	vs, _ = f.st.ListDBVerifications(ctx, f.db.ID)
	if v := f.wait(vs[0].ID); v.Status != store.VerifyPassed {
		t.Errorf("scheduled run: %+v", v)
	}
}

// ---- 스크립트 ----

// runVerifyScript는 검증 스크립트를 가짜 DB 도구로 실행한다.
func runVerifyScript(t *testing.T, shell []string, kind string, stubs map[string]string, env map[string]string) (int, string, string) {
	t.Helper()
	dir, bin := t.TempDir(), t.TempDir()
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(bin, "meminfo"), []byte("MemTotal: 9 kB\nMemAvailable:   8000000 kB\n"), 0o600)
	_, spec, err := verifySpec(&store.DBVerification{ID: "dbv_abc", Kind: kind}, "img", map[string]string{"POSTGRES_USER": "app"}, 1024)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(shell[0], append(shell[1:], "-c", spec.Cmd[1])...)
	cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "STATE=" + dir}
	for k, v := range spec.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Env = append(cmd.Env, "VERIFY_DIR="+dir, "VERIFY_MEMINFO="+filepath.Join(bin, "meminfo"), "VERIFY_NEED_KB=1", "VERIFY_RESERVE_KB=1")
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var out, errb bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader("BACKUP DATA"), &out, &errb
	cmd.WaitDelay = 10 * time.Second
	err = cmd.Run()
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		t.Fatalf("%v: %s", err, errb.String())
	}
	return cmd.ProcessState.ExitCode(), out.String(), errb.String()
}

func TestVerifyScripts(t *testing.T) {
	server := "echo started; exec sleep 60\n"
	sqlClient := `for a do case "$a" in 'SELECT 1') echo 1; exit 0 ;; -f) f=1 ;; *schemata*) echo shop; exit 0 ;; esac; done
in=$(cat); [ -n "$f" ] && { printf '10\n5\n'; exit 0; }
case "$in" in *information_schema*) printf 'c1;\nc2;\n' ;; c1*) printf '10\n5\n' ;; *) printf '%s' "$in" > "$STATE/restored" ;; esac
`
	stubs := map[string]map[string]string{
		"postgres": {"docker-entrypoint.sh": server, "psql": sqlClient, "pg_restore": "cat > \"$STATE/restored\"\n"},
		"mysql":    {"docker-entrypoint.sh": server, "mysql": sqlClient, "mysqldump": "exit 9\n"},
		"redis": {"redis-server": "cp \"$STATE/dump.rdb\" \"$STATE/restored\"; " + server,
			"redis-cli": `case "$*" in *ping) echo PONG ;; *keyspace) printf '# Keyspace\r\ndb0:keys=12,expires=0,avg_ttl=0\r\ndb3:keys=3,expires=1,avg_ttl=5\r\n' ;; esac`},
		"mongo": {"mongod": server, "mongorestore": "cat > \"$STATE/restored\"\n",
			"mongosh": `case "$*" in *ping*) echo 1 ;; *) echo "AVENVERIFY collections 2"; echo "AVENVERIFY documents 7" ;; esac`},
	}
	want := map[string]map[string]int64{
		"postgres": {"tables": 2, "rows": 15}, "mysql": {"databases": 1, "tables": 2, "rows": 15},
		"redis": {"databases": 2, "keys": 15}, "mongo": {"collections": 2, "documents": 7},
	}
	shells := map[string][]string{"sh": {"sh"}}
	for name, sh := range map[string][]string{"dash": {"dash"}, "bash": {"bash"}, "busybox": {"busybox", "sh"}} {
		if _, err := exec.LookPath(sh[0]); err == nil {
			shells[name] = sh
		}
	}
	for shell, argv := range shells {
		for kind, st := range stubs {
			t.Run(shell+"/"+kind, func(t *testing.T) {
				code, out, errs := runVerifyScript(t, argv, kind, st, nil)
				step, counts := parseVerifyOutput(out)
				if code != 0 || step != "done" {
					t.Fatalf("code %d step %q\n%s\n%s", code, step, out, errs)
				}
				for k, n := range want[kind] {
					if counts[k] != n {
						t.Errorf("%s = %d, want %d", k, counts[k], n)
					}
				}
			})
		}
		t.Run(shell+"/failures", func(t *testing.T) {
			pg := func(name, body string) map[string]string {
				m := map[string]string{name: body}
				for k, v := range stubs["postgres"] {
					if k != name {
						m[k] = v
					}
				}
				return m
			}
			if code, _, errs := runVerifyScript(t, argv, "postgres", pg("pg_restore", "echo 'pg_restore: error' >&2; exit 1\n"), nil); code != 1 || !strings.Contains(errs, "pg_restore: error") {
				t.Errorf("failed restore: %d %s", code, errs)
			}
			dead := pg("docker-entrypoint.sh", "echo 'initdb failed'; exit 1\n")
			dead["psql"] = "exit 2\n"
			if code, _, errs := runVerifyScript(t, argv, "postgres", dead, nil); code != 1 || !strings.Contains(errs, "initdb failed") {
				t.Errorf("dead server: %d %s", code, errs)
			}
			if code, _, errs := runVerifyScript(t, argv, "postgres", stubs["postgres"], map[string]string{"VERIFY_NEED_KB": "999999999999"}); code != verifyExitResources || !strings.Contains(errs, "disk") {
				t.Errorf("low disk: %d %s", code, errs)
			}
			if code, _, errs := runVerifyScript(t, argv, "postgres", stubs["postgres"], map[string]string{"VERIFY_NEED_MEM_KB": "8000001"}); code != verifyExitResources || !strings.Contains(errs, "memory") {
				t.Errorf("low memory: %d %s", code, errs)
			}
			// 복원하는 동안 디스크가 줄면 도구가 끝나지 않아도 멈춘다.
			if code, _, errs := runVerifyScript(t, argv, "postgres", pg("pg_restore", "exec sleep 60\n"), map[string]string{"VERIFY_RESERVE_KB": "999999999999"}); code != verifyExitResources || !strings.Contains(errs, "fell below") {
				t.Errorf("disk ran low: %d %s", code, errs)
			}
		})
	}
}

// MariaDB의 system-versioned 테이블은 table_type이 'BASE TABLE'이 아니다. 빼면 읽지 않은 테이블을 검증했다고 한다.
func TestVerifyScriptReadsMariaDBVersionedTables(t *testing.T) {
	client := `for a do case "$a" in 'SELECT 1') echo 1; exit 0 ;; *schemata*) echo shop; exit 0 ;; esac; done
in=$(cat)
case "$in" in *"'SYSTEM VERSIONED'"*) printf 'c1;\nc2;\n' ;; *information_schema*) printf 'c1;\n' ;; c1*c2*) printf '10\n5\n' ;; c1*) echo 10 ;; esac
`
	code, out, errs := runVerifyScript(t, []string{"sh"}, "mariadb", map[string]string{"docker-entrypoint.sh": "exec sleep 60\n", "mariadbd": "exit 9\n",
		"mariadb": client, "mariadb-dump": "exit 9\n"}, nil)
	step, counts := parseVerifyOutput(out)
	if code != 0 || step != "done" || counts["tables"] != 2 || counts["rows"] != 15 {
		t.Fatalf("code %d step %q counts %v\n%s", code, step, counts, errs)
	}
}

func TestVerifyLimits(t *testing.T) {
	if mem, need := verifyLimits("postgres", 1<<30); mem != 768 || need != (8<<20)+verifyReserveKB {
		t.Errorf("postgres: %d %d", mem, need)
	}
	if mem, _ := verifyLimits("redis", 1<<30); mem != 1024*6+256 {
		t.Errorf("redis memory grows with the dump: %d", mem)
	}
}
