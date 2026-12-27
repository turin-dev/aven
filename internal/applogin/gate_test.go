package applogin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublicPaths(t *testing.T) {
	got, err := NormalizePublicPaths([]string{" /hooks/* ", "/healthz", "/hooks/*", ""})
	if err != nil || strings.Join(got, " ") != "/hooks/* /healthz" || !ValidPublicPaths(got) {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"/*", "hooks", "/a b", "/a/*/b", "/a//b", "/a/../b", "/a%2f", "/{x}", "/a;b", PathPrefix + "x", "/.well-known/aven/app-login", "/a//*"} {
		if _, err := NormalizePublicPaths([]string{bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for uri, want := range map[string]bool{
		"/hooks": true, "/hooks/": true, "/hooks/a?x=/admin": true, "/healthz": true, "/healthz?x": true,
		"/": false, "/hooksx": false, "/healthz/x": false, "/HOOKS/a": false,
		// 앱이 /admin으로 읽을 수 있는 모양은 모두 로그인이 필요하다.
		"/hooks/../admin": false, "/hooks/%2e%2e/admin": false, "/hooks/%252e%252e/admin": false, "/hooks/..;/admin": false,
		"/hooks/..\\admin": false, "/hooks//admin": false, "/hooks/./a": false, "http://app.example.com/hooks/a": false,
	} {
		if IsPublic(got, uri) != want {
			t.Errorf("IsPublic(%q) != %v", uri, want)
		}
	}
}

func TestSafeReturnURIAndHostMatch(t *testing.T) {
	for in, want := range map[string]string{"/a?b=c": "/a?b=c", "http://evil.test/": "/", "": "/", "/a\\b": "/", "/a\nb": "/", CallbackPath + "?code=x": "/", "/" + strings.Repeat("a", 2000): "/"} {
		if got := SafeReturnURI(in); got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
	for _, c := range []struct {
		d, h string
		want bool
	}{{"a.x.io", "a.x.io", true}, {"*.x.io", "a.x.io", true}, {"*.x.io", "x.io", false}, {"*.x.io", "a.b.x.io", false}, {"a.x.io", "b.x.io", false}, {"*.x.io", "*.x.io", false}, {"", "", false}} {
		if HostMatches(c.d, c.h) != c.want {
			t.Errorf("%v", c)
		}
	}
}

type visit struct {
	method, uri, scheme, host string
	cookies                   map[string]string
	header                    map[string]string
}

func (v visit) do(g *Gate) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "http://"+Host+CheckPath, nil)
	set := func(k, val, def string) {
		if val == "" {
			val = def
		}
		r.Header.Set(k, val)
	}
	set(HeaderMethod, v.method, "GET")
	set(HeaderURI, v.uri, "/")
	set(HeaderScheme, v.scheme, "https")
	set(HeaderHost, v.host, "app.example.com")
	r.Header.Set(HeaderDomain, "app.example.com")
	r.Header.Set(HeaderHTTPSPort, "8443")
	r.Header.Set(HeaderPublic, "/hooks/*")
	r.Header.Set("Accept", "text/html")
	for k, val := range v.header {
		r.Header.Set(k, val)
	}
	for k, val := range v.cookies {
		r.AddCookie(&http.Cookie{Name: k, Value: val})
	}
	w := httptest.NewRecorder()
	if !Handle(w, r, g) {
		panic("not handled")
	}
	return w
}

func allowed(w *httptest.ResponseRecorder) bool {
	return w.Code == 204 && w.Header().Get(HeaderResult) == ResultAllow
}

func TestGateDecisions(t *testing.T) {
	good, noAccess, broken := random(), random(), random()
	var begun Call
	g := &Gate{Backend: func(_ context.Context, c Call) (Reply, error) {
		switch {
		case c.Action == ActionBegin:
			begun = c
			return Reply{Result: ResultRedirect, Location: "https://aven.example.com/x"}, nil
		case c.Token == good:
			return Reply{Result: ResultAllow, User: User{ID: "usr_1", Email: "a@example.com", Name: "김 A", Role: "viewer"}}, nil
		case c.Token == noAccess:
			return Reply{Result: ResultForbidden}, nil
		case c.Token == broken:
			return Reply{}, errors.New("db down")
		}
		return Reply{Result: ResultLogin}, nil
	}}
	in := map[string]string{SessionCookie: good}

	w := visit{uri: "/a?b=1"}.do(g)
	if w.Code != 303 || w.Header().Get("Location") != "https://aven.example.com/x" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("anonymous page: %d %v", w.Code, w.Header())
	}
	ck := w.Result().Cookies()
	if len(ck) != 1 || ck[0].Name != BinderCookie || !ck[0].Secure || !ck[0].HttpOnly || ck[0].Domain != "" || ck[0].Path != "/" || ck[0].Value != begun.Binder || begun.URI != "/a?b=1" {
		t.Fatalf("binder cookie: %+v %+v", ck, begun)
	}
	// 두 번째 탭은 같은 binder를 쓴다.
	first := begun.Binder
	visit{cookies: map[string]string{BinderCookie: first}}.do(g)
	if begun.Binder != first {
		t.Error("second tab replaced the binder")
	}

	for name, c := range map[string]struct {
		v    visit
		code int
	}{
		"post":                {visit{method: "POST"}, 401},
		"head":                {visit{method: "HEAD"}, 401},
		"fetch":               {visit{header: map[string]string{"Sec-Fetch-Mode": "cors"}}, 401},
		"curl":                {visit{header: map[string]string{"Accept": "*/*"}}, 401},
		"websocket":           {visit{header: map[string]string{"Upgrade": "websocket"}}, 401},
		"plain http":          {visit{scheme: "http", cookies: in}, 403},
		"forbidden":           {visit{cookies: map[string]string{SessionCookie: noAccess}}, 403},
		"backend error":       {visit{cookies: map[string]string{SessionCookie: broken}}, 503},
		"garbage cookie":      {visit{method: "POST", cookies: map[string]string{SessionCookie: "x"}}, 401},
		"other host":          {visit{host: "evil.example.com", cookies: in}, 503},
		"public traversal":    {visit{method: "POST", uri: "/hooks/%2e%2e/admin"}, 401},
		"unknown aven path":   {visit{uri: PathPrefix + "x", cookies: in}, 404},
		"cross-site post":     {visit{method: "POST", cookies: in, header: map[string]string{"Sec-Fetch-Site": "same-site"}}, 403},
		"cross-origin ws":     {visit{cookies: in, header: map[string]string{"Upgrade": "websocket", "Origin": "https://evil.example.com"}}, 403},
		"callback no binder":  {visit{uri: CallbackPath + "?code=" + random()}, 400},
		"callback twice code": {visit{uri: CallbackPath + "?code=" + random() + "&code=" + random(), cookies: map[string]string{BinderCookie: random()}}, 400},
	} {
		if w := c.v.do(g); w.Code != c.code || allowed(w) {
			t.Errorf("%s: %d want %d", name, w.Code, c.code)
		}
	}
	for name, v := range map[string]visit{
		"page":          {cookies: in},
		"post":          {method: "POST", cookies: in, header: map[string]string{"Origin": "https://app.example.com"}},
		"websocket":     {cookies: in, header: map[string]string{"Upgrade": "websocket", "Origin": "https://app.example.com"}},
		"behind tunnel": {scheme: "http", cookies: in, header: map[string]string{HeaderForwarded: "https"}},
	} {
		w := v.do(g)
		if !allowed(w) || w.Header().Get(HeaderUserID) != "usr_1" || w.Header().Get(HeaderUserName) != "%EA%B9%80%20A" {
			t.Errorf("%s: %d %v", name, w.Code, w.Header())
		}
	}
	// 공개 경로는 로그인했어도 신원을 넘기지 않고, 값은 빈 문자열로 항상 있다.
	w = visit{method: "POST", uri: "/hooks/gh", scheme: "http", cookies: in}.do(g)
	if v, ok := w.Header()[HeaderUserID]; !allowed(w) || !ok || v[0] != "" {
		t.Errorf("public path: %d %v", w.Code, w.Header())
	}
	// 쿠키가 두 개면 어느 것도 믿지 않는다.
	r := visit{method: "POST", header: map[string]string{"Cookie": SessionCookie + "=" + good + "; " + SessionCookie + "=" + good}}
	if w := r.do(g); w.Code != 401 {
		t.Errorf("duplicate cookies: %d", w.Code)
	}
}

func TestGateWithoutBackendAndOtherHosts(t *testing.T) {
	if w := (visit{uri: "/hooks/x"}).do(nil); w.Code != 503 {
		t.Errorf("nil gate: %d", w.Code)
	}
	if w := (visit{}).do(&Gate{}); w.Code != 503 {
		t.Errorf("no backend: %d", w.Code)
	}
	if Handle(httptest.NewRecorder(), httptest.NewRequest("GET", "http://app.example.com"+CheckPath, nil), nil) {
		t.Error("handled a request for another host")
	}
}

func TestGateCacheExpiresAndSharesFlights(t *testing.T) {
	var now atomic.Int64
	var calls atomic.Int32
	var revoked atomic.Bool
	release := make(chan struct{})
	g := &Gate{Now: func() time.Time { return time.Unix(now.Load(), 0) }, Backend: func(_ context.Context, c Call) (Reply, error) {
		calls.Add(1)
		<-release
		if revoked.Load() {
			return Reply{Result: ResultLogin}, nil
		}
		return Reply{Result: ResultAllow}, nil
	}}
	v := visit{method: "POST", cookies: map[string]string{SessionCookie: random()}}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if w := v.do(g); !allowed(w) {
				t.Errorf("concurrent: %d", w.Code)
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Errorf("backend calls: %d", calls.Load())
	}
	revoked.Store(true)
	now.Add(int64(GrantTTL/time.Second) - 1)
	if w := v.do(g); !allowed(w) {
		t.Error("grant forgotten early")
	}
	now.Add(1)
	if w := v.do(g); w.Code != 401 {
		t.Errorf("revoked session still works after GrantTTL: %d", w.Code)
	}
}

func TestSplitHostKeepsOnlyTheConfiguredPort(t *testing.T) {
	for in, want := range map[string]int{"app.example.com": 0, "app.example.com:8443": 8443, "app.example.com:6666": 0, "app.example.com:443": 0} {
		if h, p, ok := splitHost(in, "8443"); !ok || h != "app.example.com" || p != want {
			t.Errorf("%s: %s %d %v", in, h, p, ok)
		}
	}
	if _, _, ok := splitHost("a b", "443"); ok {
		t.Error("bad host accepted")
	}
}
