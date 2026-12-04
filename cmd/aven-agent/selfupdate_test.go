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
)

func testUpdateServer(t *testing.T, bin []byte, sum string) *httptest.Server {
	t.Helper()
	name := "/downloads/aven-agent-linux-" + runtime.GOARCH
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case name:
			w.Write(bin)
		case name + ".sha256":
			io.WriteString(w, sum+"  aven-agent-linux-"+runtime.GOARCH+"\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func hexSum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestSelfUpdateReplacesBinary(t *testing.T) {
	newBin := []byte("new agent binary")
	srv := testUpdateServer(t, newBin, hexSum(newBin))
	exe := filepath.Join(t.TempDir(), "aven-agent")
	old := []byte("old agent binary")
	if err := os.WriteFile(exe, old, 0o755); err != nil {
		t.Fatal(err)
	}
	u := &selfUpdater{client: srv.Client(), server: srv.URL, exe: exe, running: hexSum(old), enabled: true}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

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
	entries, _ := os.ReadDir(filepath.Dir(exe))
	if len(entries) != 1 {
		t.Fatalf("leftover files: %v", entries)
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
