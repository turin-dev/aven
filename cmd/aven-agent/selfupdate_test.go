package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/api"
)

func testUpdateServer(t *testing.T, bin []byte, sum string) *httptest.Server {
	t.Helper()
	name := "/downloads/aven-agent-v2-linux-" + runtime.GOARCH
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case name:
			w.Write(bin)
		case name + ".sha256":
			io.WriteString(w, sum+"  aven-agent-v2-linux-"+runtime.GOARCH+"\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func hexSum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestSelfUpdateAfterServerFirstUpgrade(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("no Linux agent artifact for this architecture")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	newBin := []byte("new agent binary")
	dir := t.TempDir()
	name := "aven-agent-linux-" + runtime.GOARCH
	if err := os.WriteFile(filepath.Join(dir, name), newBin, 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer((&api.Server{AgentBinDir: dir, Log: log}).Handler())
	defer srv.Close()
	// The updater running under keel-agent.service sends a plain GET for this
	// checksum before reconnecting. A 404 makes it keep its installed binary.
	for _, suffix := range []string{".sha256", ""} {
		resp, err := srv.Client().Get(srv.URL + "/downloads/" + name + suffix)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("legacy GET %s%s = %d, want 404", name, suffix, resp.StatusCode)
		}
	}

	// Once install-agent.sh has installed the migrated agent, the same server
	// supplies its next update, including the usual confirmation and rollback files.
	exe := filepath.Join(t.TempDir(), "aven-agent")
	old := []byte("old agent binary")
	if err := os.WriteFile(exe, old, 0o755); err != nil {
		t.Fatal(err)
	}
	u := &selfUpdater{client: srv.Client(), server: srv.URL, exe: exe, running: hexSum(old), enabled: true}
	updated, err := u.check(context.Background(), log)
	if err != nil || !updated {
		t.Fatalf("check = %v, %v; want updated", updated, err)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != string(newBin) {
		t.Fatalf("binary = %q", got)
	}
	if st, _ := os.Stat(exe); st.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %v", st.Mode())
	}
	// 롤백용으로 이전 바이너리와 확인 대기 표시가 남고, 임시 파일은 남지 않는다.
	if prev, _ := os.ReadFile(exe + ".prev"); string(prev) != string(old) {
		t.Fatalf(".prev = %q, want the old binary", prev)
	}
	if _, err := os.Stat(exe + ".update-pending"); err != nil {
		t.Fatalf("update-pending marker: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(exe))
	if len(entries) != 3 {
		t.Fatalf("files = %v, want the binary, .prev and .update-pending", entries)
	}
	if !u.pendingConfirm() {
		t.Fatal("pendingConfirm = false after an update")
	}
	u.confirm(log)
	if entries, _ := os.ReadDir(filepath.Dir(exe)); len(entries) != 1 || u.pendingConfirm() {
		t.Fatalf("after confirm: files = %v", entries)
	}

	// 새 바이너리로 다시 시작한 뒤에는 아무것도 하지 않는다.
	u.running = hexSum(newBin)
	if updated, err := u.check(context.Background(), log); err != nil || updated {
		t.Fatalf("second check = %v, %v; want no update", updated, err)
	}
}

func TestSelfUpdateRejectsChecksumMismatch(t *testing.T) {
	srv := testUpdateServer(t, []byte("tampered"), hexSum([]byte("expected")))
	exe := filepath.Join(t.TempDir(), "aven-agent")
	old := []byte("old agent binary")
	os.WriteFile(exe, old, 0o755)
	u := &selfUpdater{client: srv.Client(), server: srv.URL, exe: exe, running: hexSum(old), enabled: true}
	if updated, err := u.check(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil || updated {
		t.Fatalf("check = %v, %v; want checksum error", updated, err)
	}
	if got, _ := os.ReadFile(exe); string(got) != string(old) {
		t.Fatalf("binary replaced despite mismatch: %q", got)
	}
}

func TestSelfUpdateWithoutSupervisorOnlyWarns(t *testing.T) {
	newBin := []byte("new agent binary")
	srv := testUpdateServer(t, newBin, hexSum(newBin))
	exe := filepath.Join(t.TempDir(), "aven-agent")
	old := []byte("old agent binary")
	os.WriteFile(exe, old, 0o755)
	u := &selfUpdater{client: srv.Client(), server: srv.URL, exe: exe, running: hexSum(old), enabled: false}
	if updated, err := u.check(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil || updated {
		t.Fatalf("check = %v, %v; want warn only", updated, err)
	}
	if got, _ := os.ReadFile(exe); string(got) != string(old) {
		t.Fatalf("binary replaced without a supervisor: %q", got)
	}
}

func TestSelfUpdateNilIsNoop(t *testing.T) {
	var u *selfUpdater
	if updated, err := u.check(context.Background(), nil); err != nil || updated {
		t.Fatalf("nil updater = %v, %v", updated, err)
	}
}

func TestSelfUpdateServerWithoutAgentBinary(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	exe := filepath.Join(t.TempDir(), "aven-agent")
	old := []byte("old agent binary")
	os.WriteFile(exe, old, 0o755)
	u := &selfUpdater{client: srv.Client(), server: srv.URL, exe: exe, running: hexSum(old), enabled: true}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for i := 0; i < 2; i++ {
		if updated, err := u.check(context.Background(), log); err != nil || updated {
			t.Fatalf("check %d = %v, %v; want no update and no error", i, updated, err)
		}
	}
	if !u.noAgent {
		t.Fatal("noAgent not recorded")
	}
}

func TestSelfUpdateUnconfirmedUpdateFails(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "aven-agent")
	os.WriteFile(exe, []byte("new"), 0o755)
	os.WriteFile(exe+".update-pending", []byte("0\n"), 0o600)
	u := &selfUpdater{exe: exe}
	failed := make(chan struct{})
	u.watchConfirm(context.Background(), 10*time.Millisecond, func() { close(failed) })
	select {
	case <-failed:
	case <-time.After(5 * time.Second):
		t.Fatal("watchConfirm did not fail an unconfirmed update")
	}

	// 확인된 업데이트(표시 없음)에는 감시를 걸지 않는다.
	os.Remove(exe + ".update-pending")
	u.watchConfirm(context.Background(), time.Millisecond, func() { t.Error("fail called without a pending update") })
	time.Sleep(20 * time.Millisecond)
}

func TestSelfUpdateSkipsWhileConfirmationPending(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "aven-agent")
	good, trial := []byte("last known good"), []byte("unconfirmed build")
	for path, content := range map[string][]byte{
		exe: trial, exe + ".prev": good,
		exe + ".update-pending": []byte("1\n" + hexSum(trial) + "\n"),
	} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hits := make(chan struct{}, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case hits <- struct{}{}:
		default:
		}
		http.Error(w, "unexpected update probe while pending", http.StatusInternalServerError)
	}))
	defer srv.Close()
	u := &selfUpdater{client: srv.Client(), server: srv.URL, exe: exe, running: hexSum(trial), enabled: true}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if updated, err := u.check(context.Background(), log); err != nil || updated {
		t.Fatalf("check = %v, %v; want no update while pending", updated, err)
	}
	select {
	case <-hits:
		t.Fatal("update endpoint called while confirmation was pending")
	default:
	}
	if got, err := os.ReadFile(exe + ".prev"); err != nil || string(got) != string(good) {
		t.Fatalf("last known-good backup = %q, %v", got, err)
	}
}

func TestSelfUpdateSkipsRolledBackDigestButAcceptsAnother(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "aven-agent")
	good, bad, next := []byte("restored build"), []byte("rolled-back build"), []byte("next build")
	if err := os.WriteFile(exe, good, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe+".update-rejected", []byte(hexSum(bad)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	name := "/downloads/aven-agent-v2-linux-" + runtime.GOARCH
	badSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != name+".sha256" {
			http.Error(w, "must not fetch rejected binary", http.StatusInternalServerError)
			return
		}
		io.WriteString(w, hexSum(bad)+"  aven-agent\n")
	}))
	defer badSrv.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Model two independent starts of the restored agent while the release is unchanged.
	for range 2 {
		u := &selfUpdater{client: badSrv.Client(), server: badSrv.URL, exe: exe, running: hexSum(good), enabled: true}
		if updated, err := u.check(context.Background(), log); err != nil || updated {
			t.Fatalf("check = %v, %v; want no retry of rejected digest", updated, err)
		}
	}
	if got, err := os.ReadFile(exe); err != nil || string(got) != string(good) {
		t.Fatalf("restored binary = %q, %v", got, err)
	}
	nextSrv := testUpdateServer(t, next, hexSum(next))
	u := &selfUpdater{client: nextSrv.Client(), server: nextSrv.URL, exe: exe, running: hexSum(good), enabled: true}
	if updated, err := u.check(context.Background(), log); err != nil || !updated {
		t.Fatalf("check = %v, %v; want update after digest changed", updated, err)
	}
	if got, err := os.ReadFile(exe + ".update-pending"); err != nil || string(got) != "0\n"+hexSum(next)+"\n" {
		t.Fatalf("pending state = %q, %v; want attempt counter and candidate digest", got, err)
	}
}
