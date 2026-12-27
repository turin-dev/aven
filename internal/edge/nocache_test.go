package edge

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type originFunc func(*http.Request) *http.Response

func (f originFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

// 같은 인스턴스의 호스트라도 로그인이 필요한 호스트(NoCache)는 캐시를 읽지도 쓰지도 않는다.
func TestNoCacheHostBypassesCache(t *testing.T) {
	hits := 0
	e := NewEngine(originFunc(func(r *http.Request) *http.Response {
		hits++
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/javascript"}, "Cache-Control": {"public, max-age=600"}},
			Body: io.NopCloser(strings.NewReader("x")), ContentLength: 1, Request: r}
	}), 1<<20, 1<<20)
	s := DefaultSettings()
	s.CDN.Enabled = true
	e.Configure(map[string]Policy{
		"login.test": {InstanceID: "ins_1", Settings: s, NoCache: true},
		"open.test":  {InstanceID: "ins_1", Settings: s},
	})
	get := func(host string) string {
		w := httptest.NewRecorder()
		e.ServeHTTP(w, httptest.NewRequest("GET", "http://"+host+"/app.js", nil))
		return w.Header().Get("X-Cache")
	}
	if a, b := get("open.test"), get("open.test"); a != "MISS" || b != "HIT" || hits != 1 {
		t.Fatalf("open host: %s %s %d", a, b, hits)
	}
	if a, b := get("login.test"), get("login.test"); a != "" || b != "" || hits != 3 {
		t.Fatalf("protected host was cached: %q %q %d", a, b, hits)
	}
	if n, _ := e.CacheStats(); n != 1 {
		t.Fatalf("cache items: %d", n)
	}
}
