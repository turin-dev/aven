package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/applogin"
	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/iac"
	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
)

// loginFixture는 서버, gate, 로그인이 켜진 도메인 하나다. socket을 열지 않는다.
type loginFixture struct {
	t      *testing.T
	ctx    context.Context
	st     *store.Store
	srv    *Server
	h      http.Handler
	gate   *applogin.Gate
	now    time.Time
	p      *store.Project
	env    *store.Environment
	svc    *store.Service
	viewer *store.User
}

const loginHost = "app.example.org"

func newLoginFixture(t *testing.T) *loginFixture {
	t.Helper()
	f := &loginFixture{t: t, ctx: context.Background(), st: testStore(t), now: time.Now()}
	mgr := &deploy.Manager{Store: f.st, Docker: testDocker(), HTTPLogs: deploy.NewHTTPLogHub(10), Proxy: proxy.New(proxy.Config{DockerBin: "/bin/false"}),
		Cfg: deploy.Config{DataDir: t.TempDir(), BaseDomain: "example.com", WakeAddr: proxy.WakeDial}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	f.srv = &Server{Store: f.st, Deploy: mgr, Events: &events.Bus{Store: f.st}, Log: mgr.Log, PublicURL: "https://aven.example.com",
		SessionKey: []byte("0123456789abcdef0123456789abcdef"), AdminPassword: "password123"}
	f.h = f.srv.Handler()
	f.gate = &applogin.Gate{Backend: f.srv.AppLogin, Now: func() time.Time { return f.now }}
	f.p = &store.Project{Name: "acme"}
	var err error
	if f.env, err = f.st.CreateProject(f.ctx, f.p); err != nil {
		t.Fatal(err)
	}
	f.svc = &store.Service{ProjectID: f.p.ID, Name: "web", SourceType: "image"}
	if err := f.st.CreateService(f.ctx, f.svc); err != nil {
		t.Fatal(err)
	}
	in := &store.Instance{ServiceID: f.svc.ID, EnvironmentID: f.env.ID}
	in.Domains = []store.Domain{
		{Host: loginHost, Kind: "custom", Login: &store.DomainLogin{Enabled: true, PublicPaths: []string{"/hooks/*"}}},
		{Host: "*.example.org", Kind: "custom", Login: &store.DomainLogin{Enabled: true}},
		{Host: "open.example.net", Kind: "custom"},
	}
	if err := f.st.CreateInstance(f.ctx, in); err != nil {
		t.Fatal(err)
	}
	f.viewer = testUser(t, f.st, "viewer@example.com", store.RoleMember)
	if err := f.st.SetMember(f.ctx, f.p.ID, f.viewer.ID, store.RoleViewer); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *loginFixture) instance() *store.Instance {
	f.t.Helper()
	in, err := f.st.GetInstanceFor(f.ctx, f.svc.ID, f.env.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return in
}

// browser는 앱 호스트의 쿠키를 가진 방문자다.
type browser struct {
	f            *loginFixture
	host, domain string
	cookies      map[string]string
}

func (f *loginFixture) browser() *browser {
	return &browser{f: f, host: loginHost, domain: loginHost, cookies: map[string]string{}}
}

func (b *browser) visit(method, uri string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "http://"+applogin.Host+applogin.CheckPath, nil)
	for k, v := range map[string]string{applogin.HeaderHost: b.host, applogin.HeaderDomain: b.domain, applogin.HeaderMethod: method, applogin.HeaderURI: uri, applogin.HeaderScheme: "https", "Accept": "text/html"} {
		r.Header.Set(k, v)
	}
	for k, v := range b.cookies {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	applogin.Handle(w, r, b.f.gate)
	for _, c := range w.Result().Cookies() {
		if b.cookies[c.Name] = c.Value; c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		}
	}
	return w
}

func dashPath(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	loc := w.Header().Get("Location")
	path, ok := strings.CutPrefix(loc, "https://aven.example.com")
	if w.Code != 303 || !ok {
		t.Fatalf("want a dashboard redirect: %d %q %s", w.Code, loc, w.Body)
	}
	return path
}

func callbackURI(t *testing.T, w *httptest.ResponseRecorder, host string) string {
	t.Helper()
	uri, ok := strings.CutPrefix(w.Header().Get("Location"), "https://"+host)
	if w.Code != 303 || !ok || !strings.HasPrefix(uri, applogin.CallbackPath+"?code=") {
		t.Fatalf("authorize: %d %v %s", w.Code, w.Header(), w.Body)
	}
	return uri
}

// signIn은 전체 로그인을 끝내고 앱을 열 수 있는지 확인한다.
func (b *browser) signIn(session string) {
	t := b.f.t
	t.Helper()
	path := dashPath(t, b.visit("GET", "/report?x=1&y=//z"))
	w := b.visit("GET", callbackURI(t, req(b.f.h, "GET", path, "", withCookie(session)), b.host))
	if w.Code != 303 || w.Header().Get("Location") != "https://"+b.host+"/report?x=1&y=//z" {
		t.Fatalf("callback: %d %v %s", w.Code, w.Header(), w.Body)
	}
	if w := b.visit("GET", "/report"); w.Code != 204 {
		t.Fatalf("after sign-in: %d %s", w.Code, w.Body)
	}
}

func TestAppLoginFlow(t *testing.T) {
	f := newLoginFixture(t)
	b := f.browser()
	path := dashPath(t, b.visit("GET", "/report"))
	// 대시보드에 로그인하지 않았으면 평소의 로그인 화면을 거쳐 돌아온다.
	w := req(f.h, "GET", path, "", nil)
	loc, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != 303 || loc.Path != "/login/" || loc.Host != "" || safeLocalRedirect(loc.Query().Get("next")) != path {
		t.Fatalf("login redirect: %d %v", w.Code, w.Header())
	}
	// 다른 사이트에서 온 이동에는 Strict 쿠키가 없다: 같은 origin에서 한 번 더 이동한다.
	if w := req(f.h, "GET", path, "", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }); w.Code != 200 || !strings.Contains(w.Body.String(), "http-equiv=\"refresh\"") {
		t.Fatalf("bounce: %d %s", w.Code, w.Body)
	}
	ses := testSessionCookie(t, f.srv, f.viewer)
	b.signIn(ses)
	w = b.visit("POST", "/api")
	if w.Code != 204 || w.Header().Get(applogin.HeaderUserEmail) != "viewer@example.com" || w.Header().Get(applogin.HeaderUserRole) != "viewer" {
		t.Fatalf("identity: %d %v", w.Code, w.Header())
	}
	// 쿠키는 다른 호스트에서 쓸 수 없다(같은 와일드카드 도메인의 이웃 포함).
	other := &browser{f: f, host: "other.example.org", domain: "*.example.org", cookies: map[string]string{applogin.SessionCookie: b.cookies[applogin.SessionCookie]}}
	if w := other.visit("POST", "/"); w.Code != 401 {
		t.Errorf("cookie accepted on another host: %d", w.Code)
	}
	wild := &browser{f: f, host: "other.example.org", domain: "*.example.org", cookies: map[string]string{}}
	wild.signIn(ses)
	// 로그인을 요구하지 않는 도메인으로는 아무것도 하지 않는다.
	open := &browser{f: f, host: "open.example.net", domain: "open.example.net", cookies: map[string]string{}}
	if w := open.visit("GET", "/"); w.Code != 503 {
		t.Errorf("domain without login: %d", w.Code)
	}
	if as, _ := f.st.ListAudit(f.ctx, 50); !strings.Contains(fmt.Sprint(js(as)), "auth.app_login") {
		t.Error("no audit entry")
	}
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestAppLoginCodeIsSingleUseAndBound(t *testing.T) {
	f := newLoginFixture(t)
	ses := testSessionCookie(t, f.srv, f.viewer)
	code := func(b *browser) string {
		return callbackURI(t, req(f.h, "GET", dashPath(t, b.visit("GET", "/")), "", withCookie(ses)), b.host)
	}
	b := f.browser()
	uri := code(b)
	if w := b.visit("GET", uri); w.Code != 303 {
		t.Fatalf("first use: %d", w.Code)
	}
	if w := b.visit("GET", uri); w.Code != 400 {
		t.Errorf("replay: %d", w.Code)
	}
	// 로그인 CSRF: 공격자의 코드를 피해자 브라우저에서 열어도 로그인되지 않고, 그 코드는 못 쓰게 된다.
	attacker, victim := f.browser(), f.browser()
	uri = code(attacker)
	victim.visit("GET", "/") // 자기 binder를 가진 피해자
	if w := victim.visit("GET", uri); w.Code != 400 || victim.cookies[applogin.SessionCookie] != "" {
		t.Errorf("login CSRF: %d", w.Code)
	}
	if w := attacker.visit("GET", uri); w.Code != 400 {
		t.Errorf("code survived a mismatch: %d", w.Code)
	}
	// 다른 호스트에서 쓸 수 없다.
	b = f.browser()
	uri = code(b)
	other := &browser{f: f, host: "x.example.org", domain: "*.example.org", cookies: b.cookies}
	if w := other.visit("GET", uri); w.Code != 400 {
		t.Errorf("other host: %d", w.Code)
	}
	// 만료된 코드
	if err := f.st.CreateAppLoginCode(f.ctx, &store.AppLoginCode{Host: loginHost, Domain: loginHost, ExpiresAt: time.Now().Add(-time.Second), UserID: f.viewer.ID,
		SessionID: mustSession(t, f, ses), Location: "https://" + loginHost + "/"}, hashSecret("expired")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.ConsumeAppLoginCode(f.ctx, hashSecret("expired")); err != store.ErrNotFound {
		t.Errorf("expired code: %v", err)
	}
}

func mustSession(t *testing.T, f *loginFixture, cookie string) string {
	t.Helper()
	se, err := f.st.GetSessionByHash(f.ctx, hashSecret(cookie))
	if err != nil {
		t.Fatal(err)
	}
	return se.ID
}

func TestAppLoginStateCannotBeForged(t *testing.T) {
	f := newLoginFixture(t)
	ses := testSessionCookie(t, f.srv, f.viewer)
	now := time.Now()
	good := appLoginState{host: loginHost, domain: loginHost, uri: "/", binderHash: "x", expires: now.Add(time.Minute)}
	expired, evil := good, good
	expired.expires = now.Add(-time.Second)
	evil.host = "evil.test"
	tampered := f.srv.signAppLoginState(good)
	tampered = "A" + tampered[1:]
	for name, raw := range map[string]string{"empty": "", "expired": f.srv.signAppLoginState(expired), "host outside the domain": f.srv.signAppLoginState(evil), "tampered": tampered, "no mac": strings.Split(f.srv.signAppLoginState(good), ".")[0]} {
		if w := req(f.h, "GET", appLoginAuthorizePath+"?state="+raw, "", withCookie(ses)); w.Code != 400 || w.Header().Get("Location") != "" {
			t.Errorf("%s: %d %v", name, w.Code, w.Header())
		}
	}
	long := good
	long.uri = "/" + strings.Repeat("a", applogin.MaxReturnURI-1)
	long.binderHash, long.host, long.domain = strings.Repeat("b", 64), strings.Repeat("h", 60)+".example.org", "*.example.org"
	if n := len(appLoginAuthorizePath + "?state=" + f.srv.signAppLoginState(long)); n > 2048 {
		t.Errorf("the login page drops next values over 2048 bytes: %d", n)
	}
}

func TestAppLoginRevocation(t *testing.T) {
	f := newLoginFixture(t)
	step := func(name string, want int, change, undo func()) {
		t.Helper()
		ses := testSessionCookie(t, f.srv, f.viewer)
		b := f.browser()
		b.signIn(ses)
		change()
		if w := b.visit("POST", "/"); w.Code != 204 {
			t.Errorf("%s: grant should be cached briefly: %d", name, w.Code)
		}
		f.now = f.now.Add(applogin.GrantTTL)
		if w := b.visit("POST", "/"); w.Code != want {
			t.Errorf("%s: %d want %d", name, w.Code, want)
		}
		if undo != nil {
			undo()
		}
	}
	step("logout", 401, func() { f.st.DeleteUserSessions(f.ctx, f.viewer.ID, "") }, nil)
	user := func(disabled bool) func() {
		return func() {
			u, _ := f.st.GetUser(f.ctx, f.viewer.ID)
			u.Disabled = disabled
			if err := f.st.UpdateUser(f.ctx, u); err != nil {
				t.Fatal(err)
			}
		}
	}
	step("disabled user", 401, user(true), user(false))
	step("removed from project", 403, func() { f.st.RemoveMember(f.ctx, f.p.ID, f.viewer.ID) }, func() { f.st.SetMember(f.ctx, f.p.ID, f.viewer.ID, store.RoleViewer) })
	step("restricted environment", 403, func() { f.st.SetEnvironmentRestricted(f.ctx, f.env.ID, true) }, func() { f.st.SetEnvironmentRestricted(f.ctx, f.env.ID, false) })
	step("2FA enforced", 401, func() { f.st.SetWorkspace2FAEnforced(f.ctx, true) }, func() { f.st.SetWorkspace2FAEnforced(f.ctx, false) })
	step("SSO enforced", 401, func() {
		if err := f.st.SaveSAMLConfig(f.ctx, &store.SAMLConfig{MetadataXML: "<x/>", EnforceSSO: true, DefaultRole: "member", Domains: []store.VerifiedDomain{{Domain: "example.com", Verified: true}}}); err != nil {
			t.Fatal(err)
		}
	}, nil)
}

func TestAppLoginNeedsProjectAccess(t *testing.T) {
	f := newLoginFixture(t)
	outsider := testUser(t, f.st, "out@example.com", store.RoleMember)
	path := dashPath(t, f.browser().visit("GET", "/"))
	if w := req(f.h, "GET", path, "", withCookie(testSessionCookie(t, f.srv, outsider))); w.Code != 403 || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "acme") {
		t.Errorf("outsider: %d %s", w.Code, w.Body)
	}
	f.st.SetEnvironmentRestricted(f.ctx, f.env.ID, true)
	if w := req(f.h, "GET", path, "", withCookie(testSessionCookie(t, f.srv, f.viewer))); w.Code != 403 {
		t.Errorf("viewer in a restricted environment: %d", w.Code)
	}
	f.st.SetMember(f.ctx, f.p.ID, f.viewer.ID, store.RoleAdmin)
	if w := req(f.h, "GET", path, "", withCookie(testSessionCookie(t, f.srv, f.viewer))); w.Code != 303 {
		t.Errorf("project admin in a restricted environment: %d", w.Code)
	}
	// 사용자로 보기 중인 owner 세션으로는 로그인할 수 없다.
	owner := testUser(t, f.st, "owner@example.com", store.RoleOwner)
	ses := testSessionCookie(t, f.srv, owner)
	f.st.SetSessionViewAs(f.ctx, mustSession(t, f, ses), outsider.ID, time.Now().Add(time.Hour))
	if w := req(f.h, "GET", path, "", withCookie(ses)); w.Code != 403 {
		t.Errorf("view as: %d", w.Code)
	}
	// API 토큰(Authorization)은 브라우저 로그인을 대신하지 않는다.
	f.srv.APIToken = "legacy"
	if w := req(f.h, "GET", path, "", withBearer("legacy")); w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "/login/") {
		t.Errorf("bearer: %d", w.Code)
	}
}

func TestDomainLoginValidation(t *testing.T) {
	f := newLoginFixture(t)
	in := f.instance()
	on := &store.DomainLogin{Enabled: true}
	try := func(d store.Domain) (*store.DomainLogin, error) {
		doms, err := f.srv.checkDomains(f.ctx, in, []store.Domain{d})
		if err != nil {
			return nil, err
		}
		return doms[0].Login, nil
	}
	// 키가 없으면 지금 값을 유지하고, enabled:false만 끈다.
	if l, err := try(store.Domain{Host: loginHost}); err != nil || l == nil || len(l.PublicPaths) != 1 {
		t.Errorf("omitted login: %+v %v", l, err)
	}
	if l, err := try(store.Domain{Host: loginHost, Login: &store.DomainLogin{}}); err != nil || l != nil {
		t.Errorf("disable: %+v %v", l, err)
	}
	if l, err := try(store.Domain{Host: "new.example.net", TLS: "off", TrustForwardedProto: true, Login: on}); err != nil || l == nil {
		t.Errorf("tunnel: %v", err)
	}
	for name, d := range map[string]store.Domain{
		"redirect":    {Host: "new.example.net", Login: on, Redirect: &store.Redirect{To: "x.example.net"}},
		"redirect on": {Host: loginHost, Redirect: &store.Redirect{To: "x.example.net"}},
		"plain http":  {Host: "new.example.net", Login: on, TLS: "off"},
		"http later":  {Host: loginHost, TLS: "off"},
		"open all":    {Host: "new.example.net", Login: &store.DomainLogin{Enabled: true, PublicPaths: []string{"/*"}}},
		"dashboard":   {Host: "aven.example.com", Login: on},
	} {
		if _, err := try(d); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	f.srv.PublicURL = ""
	if _, err := try(store.Domain{Host: "new.example.net", Login: on}); err == nil || !strings.Contains(err.Error(), "AVEN_PUBLIC_URL") {
		t.Errorf("no dashboard address: %v", err)
	}
	f.srv.PublicURL = "https://aven.example.com"
	f.srv.Deploy.Cfg.WakeAddr = ""
	if _, err := try(store.Domain{Host: "new.example.net", Login: on}); err == nil {
		t.Error("accepted without a wake handler")
	}
}

func TestDomainLoginRefusedOnUnsupportedNode(t *testing.T) {
	f := newLoginFixture(t)
	f.st.CreateJoinToken(f.ctx, "h", "edge", time.Now().Add(time.Hour), store.NodeTraits{})
	n, err := f.st.ConsumeJoinToken(f.ctx, "h", "")
	if err != nil {
		t.Fatal(err)
	}
	in := f.instance()
	moved := *in
	moved.NodeID = n.ID
	if err := f.srv.checkLoginMove(f.ctx, in, &moved); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Errorf("move to an offline node: %v", err)
	}
	if _, err := f.srv.checkDomains(f.ctx, &moved, []store.Domain{{Host: "new.example.net", Login: &store.DomainLogin{Enabled: true}}}); err == nil {
		t.Error("login accepted on an offline node")
	}
	moved.Domains = []store.Domain{{Host: "open.example.net"}}
	if err := f.srv.checkLoginMove(f.ctx, in, &moved); err != nil {
		t.Errorf("open service cannot move: %v", err)
	}
}

func TestPatchDomainLoginPermissionsAndEvents(t *testing.T) {
	f := newLoginFixture(t)
	path := "/api/services/" + f.svc.ID + "/instances/" + f.env.ID + "/domains/" + loginHost
	viewer := withCookie(testSessionCookie(t, f.srv, f.viewer))
	if w := req(f.h, "PATCH", path, `{"login":null}`, viewer); w.Code != 403 {
		t.Fatalf("viewer turned the login off: %d", w.Code)
	}
	f.st.SetMember(f.ctx, f.p.ID, f.viewer.ID, store.RoleMember)
	if w := req(f.h, "PATCH", path, `{"target_port":3000}`, viewer); w.Code != 200 || !strings.Contains(w.Body.String(), `"public_paths":["/hooks/*"]`) {
		t.Fatalf("other fields must keep the login: %d %s", w.Code, w.Body)
	}
	if w := req(f.h, "PATCH", path, `{"login":null}`, viewer); w.Code != 200 || strings.Contains(w.Body.String(), `"login"`) {
		t.Fatalf("turn off: %d %s", w.Code, w.Body)
	}
	// 테스트의 proxy는 설정을 받지 못한다: 이미 공개된 도메인에 켜면 아직 공개돼 있다고 알린다(값은 저장된다).
	if w := req(f.h, "PATCH", path, `{"login":{"enabled":true}}`, viewer); w.Code != 502 {
		t.Fatalf("proxy failure not reported: %d %s", w.Code, w.Body)
	}
	if d := f.instance().Domains[0]; d.Login == nil || !d.Login.Enabled {
		t.Fatal("login not saved")
	}
	as, _ := f.st.ListAudit(f.ctx, 50)
	for _, k := range []string{"domain.login_enabled", "domain.login_disabled"} {
		if !strings.Contains(js(as), k) {
			t.Errorf("no %s audit entry", k)
		}
	}
}

func TestIACAndSyncKeepDomainLogin(t *testing.T) {
	f := newLoginFixture(t)
	in := f.instance()
	set := func(raw string) store.Spec {
		t.Helper()
		sp, _, err := f.srv.iacSettings(f.ctx, f.svc, in, map[string]json.RawMessage{"domains": json.RawMessage(raw)})
		if err != nil {
			t.Fatal(err)
		}
		return sp
	}
	exported := exportSettings(in.Spec)["domains"]
	if !strings.Contains(string(exported), `"login":{"enabled":true,"public_paths":["/hooks/*"]}`) {
		t.Fatalf("export: %s", exported)
	}
	if sp := set(string(exported)); !sameDomainSet(sp.Domains, in.Domains) {
		t.Error("clean export is not a clean plan")
	}
	sp := set(`["app.example.org", {"host":"*.example.org","login":{"enabled":false}}]`)
	if sp.Domains[0].Login == nil || sp.Domains[1].Login != nil {
		t.Errorf("omitted must keep, enabled:false must turn off: %s", js(sp.Domains))
	}
	if _, err := iac.Decode([]byte("version: 1\nservices:\n  - name: web\n    settings:\n      domains:\n        - host: a.example.org\n          login: {enabled: true, public_paths: [/hooks/*]}\n"), "yaml"); err != nil {
		t.Error(err)
	}
	// 환경 동기화는 도메인(과 로그인)을 옮기지도 지우지도 않는다.
	src := store.Spec{Domains: []store.Domain{{Host: "x.example.net"}}}
	src.Defaults()
	changes, next, err := DiffSpec(src, in.Spec)
	if err != nil || js(next.Domains) != js(in.Domains) || strings.Contains(js(changes), "login") {
		t.Errorf("env sync changed the login: %v %s", err, js(next.Domains))
	}
	if strictestLogin(in.Domains) == nil || strictestLogin(in.Domains[2:]) != nil {
		t.Error("strictestLogin")
	}
}

// 복제한 환경의 생성 도메인도 로그인을 요구한다(복사본이 공개되지 않는다).
func TestDuplicatedEnvironmentKeepsLogin(t *testing.T) {
	f := newLoginFixture(t)
	f.srv.envOps = &fakeEnvOps{st: f.st}
	in := f.instance()
	in.Domains = append(in.Domains, store.Domain{Host: "web.example.com", Kind: "generated", Login: &store.DomainLogin{Enabled: true}})
	if err := f.st.UpdateInstanceConfig(f.ctx, in); err != nil {
		t.Fatal(err)
	}
	f.st.SetMember(f.ctx, f.p.ID, f.viewer.ID, store.RoleAdmin)
	w := req(f.h, "POST", "/api/projects/"+f.p.ID+"/environments", js(map[string]any{"name": "staging", "copy_from": f.env.ID}), withCookie(testSessionCookie(t, f.srv, f.viewer)))
	if w.Code != 201 {
		t.Fatalf("copy: %d %s", w.Code, w.Body)
	}
	cp, err := f.st.GetInstanceFor(f.ctx, f.svc.ID, decodeBody[store.Environment](t, w).ID)
	if err != nil || len(cp.Domains) != 1 || cp.Domains[0].Login == nil || !cp.Domains[0].Login.Enabled {
		t.Fatalf("copied domains: %v %+v", err, cp)
	}
}

// 저장은 됐는데 proxy가 받지 못한 모든 경우를 성공으로 답하지 않는다(테스트의 proxy는 항상 실패한다).
func TestDomainLoginSyncFailureIsReported(t *testing.T) {
	f := newLoginFixture(t)
	f.st.SetMember(f.ctx, f.p.ID, f.viewer.ID, store.RoleMember)
	auth := withCookie(testSessionCookie(t, f.srv, f.viewer))
	base := "/api/services/" + f.svc.ID + "/instances/" + f.env.ID
	in := f.instance()
	off := false
	in.OutboundIPv6 = &off
	in.Domains = append(in.Domains, store.Domain{Host: "web.example.com", Kind: "generated"})
	if err := f.st.UpdateInstanceConfig(f.ctx, in); err != nil {
		t.Fatal(err)
	}
	// 공개 경로를 줄이면 proxy에는 아직 열려 있다.
	doms := f.instance().Domains
	doms[0].Login = &store.DomainLogin{Enabled: true}
	w := req(f.h, "PATCH", base, js(map[string]any{"domains": doms, "outbound_ipv6": true}), auth)
	if w.Code != 502 {
		t.Errorf("removed public path: %d %s", w.Code, w.Body)
	}
	evs, _ := f.st.ListEvents(f.ctx, f.p.ID, "", 50)
	if !strings.Contains(js(evs), "아웃바운드 IPv6") {
		t.Error("the login error skipped the outbound IPv6 change that was saved with it")
	}
	// 이름을 바꾸면서 켜면 이전 이름이 아직 열려 있을 수 있고, 다시 보내도 성공으로 답하지 않는다.
	if w := req(f.h, "PATCH", base+"/domains/web.example.com", `{"host":"web2.example.com","login":{"enabled":true}}`, auth); w.Code != 502 {
		t.Errorf("rename with login: %d %s", w.Code, w.Body)
	}
	if w := req(f.h, "PATCH", base+"/domains/web2.example.com", `{"login":{"enabled":true}}`, auth); w.Code != 502 {
		t.Errorf("retry: %d %s", w.Code, w.Body)
	}
	if w := req(f.h, "PATCH", base+"/domains/web2.example.com", `{"host":"web3.example.com","login":null}`, auth); w.Code != 200 {
		t.Fatalf("rename and turn off: %d %s", w.Code, w.Body)
	}
	evs, _ = f.st.ListEvents(f.ctx, f.p.ID, "", 50)
	as, _ := f.st.ListAudit(f.ctx, 50)
	if !strings.Contains(js(as), "web3.example.com의 Aven 로그인을 껐습니다") || !strings.Contains(js(evs), "web.example.com → web2.example.com") {
		t.Errorf("rename hid the change: %s", js(as))
	}
	// 노드에 보내지도 못했으면(노드별 결과가 없음) 적용된 것이 아니다.
	remote := f.instance()
	remote.NodeID = "nod_unreached"
	if err := f.srv.syncProxyLogin(f.ctx, remote, []store.Domain{{Host: "a.example.net"}}, []store.Domain{{Host: "a.example.net", Login: &store.DomainLogin{Enabled: true}}}); err == nil {
		t.Error("a node without a result counted as applied")
	}
}

// enabled가 빠진 login 객체는 로그인을 끄지 않고 거부한다.
func TestDomainLoginNeedsEnabled(t *testing.T) {
	f := newLoginFixture(t)
	f.st.SetMember(f.ctx, f.p.ID, f.viewer.ID, store.RoleMember)
	auth := withCookie(testSessionCookie(t, f.srv, f.viewer))
	base := "/api/services/" + f.svc.ID + "/instances/" + f.env.ID
	for path, body := range map[string]string{
		base + "/domains/" + loginHost: `{"login":{"public_paths":["/x"]}}`,
		base:                           `{"domains":[{"host":"` + loginHost + `","login":{"public_paths":["/x"]}}]}`,
	} {
		if w := req(f.h, "PATCH", path, body, auth); w.Code != 400 || !strings.Contains(w.Body.String(), "login.enabled") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if _, err := parseIACDomains(json.RawMessage(`[{"host":"a.example.net","login":{"identity_headers":true}}]`)); err == nil || !strings.Contains(err.Error(), "login.enabled") {
		t.Errorf("IaC: %v", err)
	}
	if l := f.instance().Domains[0].Login; l == nil || len(l.PublicPaths) != 1 {
		t.Errorf("login changed: %+v", l)
	}
}
