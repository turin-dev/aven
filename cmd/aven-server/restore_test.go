package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/agentpki"
	"github.com/turin-dev/aven/internal/s3"
	"github.com/turin-dev/aven/internal/secret"
	"github.com/turin-dev/aven/internal/serverbackup"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

// fakeBucket은 소켓 없이 http.Client 안에서 답하는 S3 bucket이다(/bkt, 단일 PUT만).
type fakeBucket map[string][]byte

func (f fakeBucket) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	key := strings.TrimPrefix(r.URL.Path, "/bkt/")
	switch {
	case !strings.Contains(r.Header.Get("Authorization"), "Credential=AK/"):
		w.WriteHeader(403)
	case r.Method == "GET" && r.URL.Query().Has("list-type"):
		fmt.Fprint(w, "<ListBucketResult>")
		for k, v := range f {
			if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
				fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>%d</Size></Contents>", k, len(v))
			}
		}
		fmt.Fprint(w, "</ListBucketResult>")
	case r.Method == "PUT":
		f[key], _ = io.ReadAll(r.Body)
	case r.Method == "GET" && f[key] != nil:
		w.Write(f[key])
	case r.Method == "DELETE":
		delete(f, key)
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
	return w.Result(), nil
}

// s3Storage는 deploy의 것처럼 접두어를 붙인다.
type s3Storage struct{ c *s3.Client }

func (s s3Storage) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	return s.c.PutStream(ctx, "team/"+key, r)
}
func (s s3Storage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.c.Get(ctx, "team/"+key)
}
func (s s3Storage) Delete(ctx context.Context, key string) error { return s.c.Delete(ctx, "team/"+key) }

// makeArchive는 백업 파일과 그 서버의 master.key 경로를 만든다.
func makeArchive(t *testing.T, passphrase string) (file, masterKey string) {
	t.Helper()
	file, masterKey, _ = makeBucket(t, passphrase)
	return file, masterKey
}

func makeBucket(t *testing.T, passphrase string) (file, masterKey string, bucket fakeBucket) {
	t.Helper()
	ctx := context.Background()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dir := t.TempDir()
	masterKey = filepath.Join(dir, "master.key")
	box, err := secret.LoadOrCreate(masterKey)
	if err != nil {
		t.Fatal(err)
	}
	st.SetSecretBox(box)
	if err := st.EncryptVariables(ctx, filepath.Join(dir, "backups"), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if _, err := agentpki.LoadOrCreateCA(dir); err != nil {
		t.Fatal(err)
	}
	d := &store.BackupDestination{Name: "d", Type: store.DestS3, SecretKey: "s"}
	if err := st.CreateBackupDestination(ctx, d); err != nil {
		t.Fatal(err)
	}
	bucket = fakeBucket{}
	c := s3Storage{&s3.Client{Endpoint: "https://s3.test", Bucket: "bkt", AccessKey: "AK", SecretKey: "SK", HTTP: &http.Client{Transport: bucket}}}
	r := &serverbackup.Runner{Store: st, DataDir: dir, Storage: func(context.Context, string) (serverbackup.Storage, error) { return c, nil }}
	in := serverbackup.Input{Cron: "0 3 * * *", Retention: 1, DestinationID: d.ID, KeyMode: serverbackup.ModeMasterKey, MasterKeySaved: true}
	if passphrase != "" {
		in.KeyMode, in.Passphrase, in.MasterKeySaved = serverbackup.ModePassphrase, passphrase, false
	}
	if _, err := r.SaveConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start(ctx, "manual"); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	file = filepath.Join(t.TempDir(), "x.avenbak")
	if len(bucket) != 1 {
		t.Fatalf("objects: %d", len(bucket))
	}
	for _, data := range bucket {
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return file, masterKey, bucket
}

func runRestore(t *testing.T, stdin string, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := restoreMain(args, strings.NewReader(stdin), &out, &out)
	return code, out.String()
}

func clearRestoreEnv(t *testing.T) {
	for _, k := range []string{"AVEN_DATA", "AVEN_RESTORE_PASSPHRASE", "AVEN_RESTORE_S3_ACCESS_KEY", "AVEN_RESTORE_S3_SECRET_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"} {
		t.Setenv(k, "")
	}
}

func TestRestoreCommand(t *testing.T) {
	clearRestoreEnv(t)
	const pass = "correct horse battery"
	file, _ := makeArchive(t, pass)
	dir := filepath.Join(t.TempDir(), "data")

	if code, out := runRestore(t, "", "--file", file, "--data", dir); code != 1 || !strings.Contains(out, "--passphrase-file") {
		t.Fatalf("no passphrase: %d %s", code, out)
	}
	if code, out := runRestore(t, "wrong wrong wrong\n", "--file", file, "--data", dir, "--passphrase-file", "-"); code != 1 || !strings.Contains(out, "does not open") {
		t.Fatalf("wrong passphrase: %d %s", code, out)
	}
	if code, out := runRestore(t, pass+"\n", "--file", file, "--data", dir, "--passphrase-file", "-", "--verify-only"); code != 0 || !strings.Contains(out, "Nothing was changed") {
		t.Fatalf("verify: %d %s", code, out)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("--verify-only created the data directory")
	}
	if code, out := runRestore(t, pass+"\n", "--file", file, "--data", dir, "--passphrase-file", "-"); code != 0 || strings.Contains(out, pass) {
		t.Fatalf("restore: %d %s", code, out)
	}
	for _, name := range []string{"aven.db", "master.key", "agent-ca.key", "agent-ca.crt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
	t.Setenv("AVEN_RESTORE_PASSPHRASE", pass)
	t.Setenv("AVEN_DATA", dir)
	if code, out := runRestore(t, "", "--file", file); code != 1 || !strings.Contains(out, "--replace") {
		t.Fatalf("existing installation: %d %s", code, out)
	}
	if code, out := runRestore(t, "", "--file", file, "--replace"); code != 0 || !strings.Contains(out, "pre-restore-") {
		t.Fatalf("replace: %d %s", code, out)
	}
}

func TestRestoreCommandWithMasterKey(t *testing.T) {
	clearRestoreEnv(t)
	file, key := makeArchive(t, "")
	dir := filepath.Join(t.TempDir(), "data")
	if code, out := runRestore(t, "", "--file", file, "--data", dir); code != 1 || !strings.Contains(out, "--master-key") {
		t.Fatalf("no key: %d %s", code, out)
	}
	if code, out := runRestore(t, "", "--file", file, "--data", dir, "--master-key", filepath.Join(dir, "nope")); code != 1 {
		t.Fatalf("missing key file: %d %s", code, out)
	}
	if code, out := runRestore(t, "", "--file", file, "--data", dir, "--master-key", key); code != 0 {
		t.Fatalf("restore: %d %s", code, out)
	}
}

func TestRestoreCommandFromS3(t *testing.T) {
	clearRestoreEnv(t)
	const pass = "correct horse battery"
	_, _, bucket := makeBucket(t, pass)
	restoreHTTP = &http.Client{Transport: bucket}
	t.Cleanup(func() { restoreHTTP = nil })
	t.Setenv("AWS_ACCESS_KEY_ID", "AK")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "SK")
	t.Setenv("AVEN_RESTORE_PASSPHRASE", pass)
	from := []string{"--s3-endpoint", "https://s3.test", "--s3-bucket", "bkt"}
	var key string
	for k := range bucket {
		key = k
	}
	if code, out := runRestore(t, "", append(from, "--s3-prefix", "team/", "--list")...); code != 0 || !strings.Contains(out, key) {
		t.Fatalf("list: %d %s", code, out)
	}
	dir := filepath.Join(t.TempDir(), "data")
	if code, out := runRestore(t, "", append(from, "--data", dir)...); code != 1 || !strings.Contains(out, "no server backup") {
		t.Errorf("without the prefix: %d %s", code, out)
	}
	if code, out := runRestore(t, "", append(from, "--data", dir, "--object", "team/nope")...); code != 1 {
		t.Errorf("missing object: %d %s", code, out)
	}
	if code, out := runRestore(t, "", append(from, "--data", dir, "--s3-prefix", "team")...); code != 0 || !strings.Contains(out, key) {
		t.Fatalf("newest: %d %s", code, out)
	}
	if code, out := runRestore(t, "", append(from, "--data", filepath.Join(t.TempDir(), "d"), "--object", key)...); code != 0 {
		t.Errorf("by key: %d %s", code, out)
	}
}

// signalBody는 앞부분을 준 다음 이 프로세스에 SIGTERM을 보내고 나머지를 준다.
type signalBody struct {
	*bytes.Reader
	sent bool
}

func (b *signalBody) Close() error { return nil }

func (b *signalBody) Read(p []byte) (int, error) {
	if !b.sent && int64(b.Len()) < b.Size()/2 {
		b.sent = true
		self, err := os.FindProcess(os.Getpid())
		if err == nil {
			err = self.Signal(syscall.SIGTERM)
		}
		if err != nil {
			return 0, err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return b.Reader.Read(p[:min(len(p), 1024)])
}

type signalTransport []byte

func (d signalTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: &signalBody{Reader: bytes.NewReader(d)}}, nil
}

// 종료 신호를 받아도 복호화한 DB와 키가 든 임시 디렉터리를 남기지 않는다.
func TestRestoreCommandCleansUpOnTerminate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process cannot signal itself on Windows")
	}
	clearRestoreEnv(t)
	const pass = "correct horse battery"
	file, _ := makeArchive(t, pass)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	restoreHTTP = &http.Client{Transport: signalTransport(data)}
	t.Cleanup(func() { restoreHTTP = nil })
	t.Setenv("AWS_ACCESS_KEY_ID", "AK")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "SK")
	t.Setenv("AVEN_RESTORE_PASSPHRASE", pass)
	dir := t.TempDir()
	code, out := runRestore(t, "", "--s3-endpoint", "https://s3.test", "--s3-bucket", "bkt", "--object", "x", "--data", dir)
	if code != 1 || !strings.Contains(out, "canceled") {
		t.Fatalf("terminated: %d %s", code, out)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("files left behind: %v", left)
	}
}

// 다른 프로세스가 연 DB도 알아챈다: 이 테스트 바이너리를 다시 실행해 실행 중인 서버처럼 DB를 잡고 있게 한다.
func TestRestoreCommandDetectsRunningProcess(t *testing.T) {
	if db := os.Getenv("AVEN_TEST_HOLD_DB"); db != "" {
		st, err := store.Open(db)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		fmt.Println("holding")
		io.Copy(io.Discard, os.Stdin) // 부모가 닫을 때까지
		return
	}
	clearRestoreEnv(t)
	const pass = "correct horse battery"
	file, _ := makeArchive(t, pass)
	t.Setenv("AVEN_RESTORE_PASSPHRASE", pass)
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRestoreCommandDetectsRunningProcess$")
	cmd.Env = append(os.Environ(), "AVEN_TEST_HOLD_DB="+filepath.Join(dir, "aven.db"))
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(out)
	for lines.Scan() && lines.Text() != "holding" {
	}
	code, msg := runRestore(t, "", "--file", file, "--data", dir, "--replace")
	in.Close()
	io.Copy(io.Discard, out)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("helper: %v", err)
	}
	if code != 1 || !strings.Contains(msg, "is running") {
		t.Fatalf("while running: %d %s", code, msg)
	}
	if code, msg := runRestore(t, "", "--file", file, "--data", dir, "--replace"); code != 0 {
		t.Fatalf("after it stopped: %d %s", code, msg)
	}
}

func TestRestoreCommandUsage(t *testing.T) {
	clearRestoreEnv(t)
	for _, args := range [][]string{
		{}, {"--file", "a", "--s3-bucket", "b", "--s3-endpoint", "https://x"}, {"--s3-bucket", "b"}, {"--file", "a", "--list"}, {"--file", "a", "extra"},
		{"--nope"}, {"--s3-bucket", "b", "--s3-endpoint", "https://x"}, // 자격 증명이 없다
	} {
		if code, out := runRestore(t, "", append(args, "--data", t.TempDir())...); code != 2 {
			if len(args) == 0 || args[len(args)-1] != "extra" { // extra 뒤의 플래그는 읽지 않는다
				t.Errorf("%v: %d %s", args, code, out)
			}
		}
	}
	if got := objectPrefix("/team/"); got != "team/aven-server-backups/" {
		t.Errorf("prefix %q", got)
	}
}
