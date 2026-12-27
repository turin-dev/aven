package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
)

// TestConsoleBrowser is opt-in because the Go test job has no browser or web
// build. Keep the real handlers and SQLite, with the existing fake deployment
// dispatcher and a loopback health endpoint instead of a running Docker daemon.
func TestConsoleBrowser(t *testing.T) {
	if os.Getenv("AVEN_CONSOLE_E2E") != "1" {
		t.Skip("set AVEN_CONSOLE_E2E=1 after building the dashboard")
	}
	webDir := filepath.Join("..", "..", "web")
	out := os.Getenv("AVEN_CONSOLE_OUT")
	if out == "" {
		out = filepath.Join(webDir, "out")
	}
	if _, err := os.Stat(filepath.Join(out, "projects", "index.html")); err != nil {
		t.Fatalf("build the static dashboard first: %v", err)
	}

	f := newGHFixture(t)
	web, err := f.st.GetInstanceFor(f.ctx, f.web.ID, f.prod.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	var points []store.MetricRow
	for i := 0; i < 59; i++ {
		points = append(points, store.MetricRow{
			T:   now.Add(time.Duration(i-59) * time.Minute).Unix(),
			Mem: int64(64+(i*7)%18) << 20, Resolution: 10, Replicas: 1,
		})
	}
	if err := f.st.InsertMetrics(f.ctx, web.ID, points); err != nil {
		t.Fatal(err)
	}

	// A new credential per run, passed only on stdin and never logged.
	password := make([]byte, 24)
	rand.Read(password)
	f.srv.AdminPassword = hex.EncodeToString(password)
	f.srv.SessionKey = make([]byte, 32)
	rand.Read(f.srv.SessionKey)
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer health.Close()
	f.mgr.Proxy = proxy.New(proxy.Config{
		AdminPort: health.Listener.Addr().(*net.TCPAddr).Port, DockerBin: "/nonexistent/aven-test-docker",
	})
	mux := http.NewServeMux()
	h := f.srv.Handler()
	mux.Handle("/api/", h)
	mux.Handle("/oauth/.well-known/", h)
	mux.Handle("/.well-known/", h)
	mux.Handle("/", http.FileServer(http.Dir(out)))
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "scripts/console-integration.mjs", server.URL, f.p.ID, f.prod.ID)
	cmd.Dir = webDir
	cmd.Stdin = strings.NewReader(f.srv.AdminPassword)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("console browser: %v\n%s", err, output)
	}
}
