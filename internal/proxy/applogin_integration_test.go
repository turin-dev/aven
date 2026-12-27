package proxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/applogin"
	"github.com/turin-dev/aven/internal/platform"
)

// TestAppLoginWithRealCaddy는 실제 Caddy로 로그인 확인, 헤더·쿠키 정리, gate가 없을 때의 차단을 확인한다.
// AVEN_CADDY_BIN=/path/to/caddy 일 때만 돈다(TCP와 unix socket을 연다).
func TestAppLoginWithRealCaddy(t *testing.T) {
	bin := platform.Env("CADDY_BIN")
	if bin == "" {
		t.Skip("set AVEN_CADDY_BIN to run against a real Caddy")
	}
	dir, err := os.MkdirTemp("/tmp", "aven-login-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	var seen http.Header
	var body string
	hits := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		b, _ := io.ReadAll(r.Body)
		seen, body = r.Header.Clone(), string(b)
		w.Header().Set("Cache-Control", "public, max-age=60")
		io.WriteString(w, "hello")
	}))
	defer up.Close()
	tok := strings.Repeat("A", 43)
	gate := &applogin.Gate{Backend: func(_ context.Context, c applogin.Call) (applogin.Reply, error) {
		if c.Action == applogin.ActionBegin {
			return applogin.Reply{Result: applogin.ResultRedirect, Location: "https://aven.test/login"}, nil
		}
		if c.Token == tok {
			return applogin.Reply{Result: applogin.ResultAllow, User: applogin.User{ID: "usr_1", Email: "a@example.com", Role: "viewer"}}, nil
		}
		return applogin.Reply{Result: applogin.ResultLogin}, nil
	}}
	l, err := net.Listen("unix", filepath.Join(dir, "wake.sock"))
	if err != nil {
		t.Fatal(err)
	}
	wake := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !applogin.Handle(w, r, gate) {
			http.Error(w, "unknown host", 404)
		}
	})}
	go wake.Serve(l)
	defer wake.Close()
	port := freePort(t)
	b, err := New(Config{TLS: TLSOff, TrustedProxies: []string{}}).Build([]Route{{Hosts: []string{"app.test"}, TrustProto: true,
		Upstreams: []string{strings.TrimPrefix(up.URL, "http://")}, AppLogin: &AppLogin{Identity: true, PublicPaths: []string{"/hooks/*"}}}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := strings.ReplaceAll(strings.ReplaceAll(string(b), WakeDir+"/", dir+"/"), `":80"`, fmt.Sprintf(`"127.0.0.1:%d"`, port))
	file := filepath.Join(dir, "caddy.json")
	os.WriteFile(file, []byte(cfg), 0o600)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "run", "--config", file)
	cmd.Env = append(os.Environ(), "HOME="+dir, "XDG_DATA_HOME="+dir, "XDG_CONFIG_HOME="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); cmd.Wait() }()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(method, path, cookie string) *http.Response {
		t.Helper()
		var last error
		for range 50 {
			req, _ := http.NewRequest(method, fmt.Sprintf("http://127.0.0.1:%d%s", port, path), strings.NewReader("payload"))
			req.Host = "app.test"
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Set("Accept", "text/html")
			req.Header.Set("X-Aven-User-Email", "evil@example.com")
			req.Header["X_Aven_User_Email"] = []string{"evil@example.com"}
			req.Header.Set("Connection", "X-Aven-User-Id")
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
			resp, err := client.Do(req)
			if err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				return resp
			}
			last = err
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal(last)
		return nil
	}
	if r := do("GET", "/x", ""); r.StatusCode != 303 || r.Header.Get("Location") != "https://aven.test/login" {
		t.Fatalf("anonymous: %d %v", r.StatusCode, r.Header)
	}
	if r := do("POST", "/x", ""); r.StatusCode != 401 || hits != 0 {
		t.Fatalf("anonymous post: %d hits %d", r.StatusCode, hits)
	}
	r := do("POST", "/x", "a=1; "+applogin.SessionCookie+"="+tok+"; aven_session=secret")
	if r.StatusCode != 200 || body != "payload" || seen.Get("Cookie") != "a=1" {
		t.Fatalf("signed in: %d %q %v", r.StatusCode, body, seen)
	}
	if seen.Get("X-Aven-User-Id") != "usr_1" || seen.Get("X-Aven-User-Email") != "a@example.com" || seen.Get(applogin.HeaderURI) != "" {
		t.Fatalf("identity: %v", seen)
	}
	for _, k := range []string{"X_aven_user_email", "X_Aven_User_Email"} { // an app may read "_" as "-"
		if seen[k] != nil {
			t.Fatalf("identity header %s from the client reached the app: %v", k, seen)
		}
	}
	if cc := strings.Join(r.Header.Values("Cache-Control"), ", "); strings.Contains(cc, "public") || !strings.Contains(cc, "private") || r.Header.Get("CDN-Cache-Control") != "no-store" {
		t.Fatalf("cache headers: %v", r.Header)
	}
	if r := do("POST", "/hooks/a", ""); r.StatusCode != 200 || seen.Get("X-Aven-User-Email") != "" {
		t.Fatalf("public path: %d %v", r.StatusCode, seen)
	}
	n := hits
	wake.Close()
	for _, p := range []string{"/x", "/hooks/a"} {
		if r := do("GET", p, applogin.SessionCookie+"="+tok); r.StatusCode != 502 || hits != n {
			t.Fatalf("gate down %s: %d", p, r.StatusCode)
		}
	}
}
