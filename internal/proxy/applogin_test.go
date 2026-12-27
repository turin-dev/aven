package proxy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/edge"
	"github.com/turin-dev/aven/internal/platform"
	"golang.org/x/crypto/bcrypt"
)

func loginRoutes() []Route {
	s := edge.DefaultSettings()
	s.CDN.Enabled = true
	return []Route{
		{Hosts: []string{"app.example.com"}, Upstreams: []string{"aven-web-1:80"}, AppLogin: &AppLogin{PublicPaths: []string{"/hooks/*"}, Identity: true}, CheckToken: strings.Repeat("a", 32)},
		{Hosts: []string{"app.example.com"}, Path: "/api/*", Upstreams: []string{"aven-api-1:80"}},
		{Hosts: []string{"cdn.example.com"}, Upstreams: []string{"aven-web-1:80"}, AppLogin: &AppLogin{}, InstanceID: "ins_1", Edge: &s},
		{Hosts: []string{"open.example.com"}, Upstreams: []string{"aven-web-1:80"}, InstanceID: "ins_1", Edge: &s},
		{Hosts: []string{"sleepy.example.com"}, Upstreams: []string{WakeDial}, AppLogin: &AppLogin{}},
		{Hosts: []string{"*.example.com"}, Upstreams: []string{"aven-web-1:80"}, AppLogin: &AppLogin{}, TLS: TLSOff, TrustProto: true},
	}
}

type loginEdgeSink struct{}

func (loginEdgeSink) Configure(map[string]edge.Policy) {}

func loginHostHandlers(t *testing.T, cfg []byte, host string) []map[string]any {
	t.Helper()
	var v struct {
		Apps struct {
			HTTP struct {
				Servers map[string]struct {
					Routes []struct {
						Match  []struct{ Host []string }
						Handle []map[string]any
					}
				}
			}
		}
	}
	if err := json.Unmarshal(cfg, &v); err != nil {
		t.Fatal(err)
	}
	for name, s := range v.Apps.HTTP.Servers {
		for _, r := range s.Routes {
			redirect := len(r.Handle) == 1 && r.Handle[0]["status_code"] == 308.0 // 평문 와일드카드 앞에 두는 https 리다이렉트
			if name != EdgeOriginServer && !redirect && len(r.Match) > 0 && len(r.Match[0].Host) > 0 && r.Match[0].Host[0] == host {
				return r.Handle
			}
		}
	}
	t.Fatalf("no route for %s", host)
	return nil
}

func loginJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestAppLoginComesBeforeEverythingElse(t *testing.T) {
	c := New(Config{HTTPSPort: 8443})
	c.SetEdge(loginEdgeSink{})
	b, err := c.Build(loginRoutes())
	if err != nil {
		t.Fatal(err)
	}
	for host, after := range map[string]string{"app.example.com": "aven-web-1:80", "cdn.example.com": EdgeSocket, "sleepy.example.com": WakeSocket, "*.example.com": "aven-web-1:80"} {
		hs := loginHostHandlers(t, b, host)
		if host == "app.example.com" { // 도메인 확인 응답은 로그인보다 먼저다
			if !strings.Contains(loginJSON(hs[0]), DomainCheckPath) {
				t.Errorf("domain check is not first: %s", loginJSON(hs[0]))
			}
			hs = hs[1:]
		}
		if !strings.Contains(loginJSON(hs[0]), "X-Aven*") || !strings.Contains(loginJSON(hs[1]), "aven-app-login.invalid") || hs[1]["handle_response"] == nil {
			t.Errorf("%s: login is not first: %s", host, loginJSON(hs))
		}
		if strings.Contains(loginJSON(hs[:2]), after+`"`) && after != WakeSocket {
			t.Errorf("%s: app reachable before the login", host)
		}
		if !strings.Contains(loginJSON(hs[2:]), after) || !strings.Contains(loginJSON(hs[2:]), `"stream_timeout":"1h"`) {
			t.Errorf("%s: %s", host, loginJSON(hs[2:]))
		}
	}
	if s := loginJSON(loginHostHandlers(t, b, "open.example.com")); strings.Contains(s, "app-login") {
		t.Errorf("open host got a login: %s", s)
	}
	app := loginJSON(loginHostHandlers(t, b, "app.example.com"))
	if !strings.Contains(app, "{http.reverse_proxy.header.X-Aven-User-Email}") || !strings.Contains(app, "/hooks/*") || !strings.Contains(app, `"X-Aven-Login-Https-Port":["8443"]`) {
		t.Errorf("app: %s", app)
	}
	// 공개 경로가 있으면 앱이 경로로 읽을 수 있는 헤더를 확인하기 전에 지운다.
	if s := loginJSON(loginHostHandlers(t, b, "app.example.com")[1]); !strings.Contains(s, `"X-Original-Url"`) || !strings.Contains(s, `"X_Rewrite_Url"`) || !strings.Contains(s, `"X-Override_Url"`) {
		t.Errorf("path override headers reach the app on public paths: %s", s)
	}
	if s := loginJSON(loginHostHandlers(t, b, "cdn.example.com")); strings.Contains(s, "reverse_proxy.header") {
		t.Errorf("identity headers without the option: %s", s)
	}
	// 앞단의 X-Forwarded-Proto는 trust_forwarded_proto 도메인만 믿는다.
	if strings.Contains(app, "X-Aven-Login-Forwarded") || !strings.Contains(loginJSON(loginHostHandlers(t, b, "*.example.com")), "X-Aven-Login-Forwarded") {
		t.Error("forwarded proto")
	}
}

func TestAppLoginInvalidOrLocked(t *testing.T) {
	b, _ := New(Config{}).Build([]Route{{Hosts: []string{"a.example.com"}, Upstreams: []string{"x:1"}, AppLogin: &AppLogin{PublicPaths: []string{"/*"}}}})
	if s := loginJSON(loginHostHandlers(t, b, "a.example.com")); strings.Contains(s, "x:1") || !strings.Contains(s, "503") {
		t.Errorf("invalid login settings opened the app: %s", s)
	}
	in := loginRoutes()
	out := LockAppLogin(in)
	if HasAppLogin(out) || !HasAppLogin(in) {
		t.Fatal("LockAppLogin")
	}
	for i, r := range out {
		open := r.Hosts[0] == "open.example.com"
		if (r.Auth == nil) != open || (r.Auth != nil && !validAuth(r.Auth)) {
			t.Errorf("route %d: %+v", i, r)
		}
	}
	if bcrypt.CompareHashAndPassword([]byte(out[0].Auth.Hash), nil) == nil {
		t.Error("lock opens with an empty password")
	}
	b, _ = New(Config{}).Build(out)
	if hs := loginHostHandlers(t, b, "app.example.com"); hs[1]["handler"] != "authentication" {
		t.Errorf("locked host: %s", loginJSON(hs))
	}
}

func TestEdgePoliciesDoNotCacheProtectedHosts(t *testing.T) {
	p := EdgePolicies(loginRoutes())
	if !p["cdn.example.com"].NoCache || p["open.example.com"].NoCache {
		t.Fatalf("%+v", p)
	}
}

func TestLoginCookiePattern(t *testing.T) {
	re, lead := regexp.MustCompile(loginCookiePattern), regexp.MustCompile(`^[;\s]+`)
	for in, want := range map[string]string{
		"a=1; __Host-aven_app=x; aven_session=y; b=2":        "a=1; b=2",
		"__Host-aven_app_login=z; a=1":                       "a=1",
		"aven_session=y":                                     "",
		"a=1;__Host-aven_app =x":                             "a=1",
		"my_aven_session=1; __Host-aven_apple=2":             "my_aven_session=1; __Host-aven_apple=2",
		"__Host-aven_app=x; __Host-aven_app_login=y;c=\"q\"": "c=\"q\"",
	} {
		if got := lead.ReplaceAllString(re.ReplaceAllString(in, ""), ""); got != want {
			t.Errorf("%q → %q want %q", in, got, want)
		}
	}
}

// TestAppLoginConfigLoadsInCaddy는 실제 Caddy가 설정을 받아들이는지 본다(listen하지 않는다). AVEN_CADDY_BIN이 있을 때만 돈다.
func TestAppLoginConfigLoadsInCaddy(t *testing.T) {
	bin := platform.Env("CADDY_BIN")
	if bin == "" {
		t.Skip("set AVEN_CADDY_BIN to run against a real Caddy")
	}
	c := New(Config{})
	c.SetEdge(loginEdgeSink{})
	b, err := c.Build(loginRoutes())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "caddy.json")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "validate", "--config", file)
	cmd.Env = append(os.Environ(), "HOME="+dir, "XDG_DATA_HOME="+dir, "XDG_CONFIG_HOME="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("caddy validate: %v\n%s", err, out)
	}
}
