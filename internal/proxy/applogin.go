package proxy

import (
	"crypto/rand"
	"encoding/base64"
	"strconv"
	"strings"
	"sync"

	"github.com/turin-dev/aven/internal/applogin"
	"golang.org/x/crypto/bcrypt"
)

// AppLogin이 있으면 이 호스트는 aven 로그인 뒤에 있다(도메인 설정의 login). 요청마다 이 노드의 wake socket에 있는
// 로그인 확인(applogin.Gate)을 먼저 거치고, 허용된 요청만 엣지 엔진, wake handler, 컨테이너로 간다.
type AppLogin struct {
	// PublicPaths는 로그인 없이 여는 경로다(webhook 등, applogin.NormalizePublicPaths).
	PublicPaths []string `json:",omitempty"`
	// Identity면 앱에 X-Aven-User-* 헤더로 로그인한 사용자를 알려 준다.
	Identity bool `json:",omitempty"`
}

// loginStreamTimeout은 보호된 호스트에서 WebSocket 같은 연결 하나가 살아 있는 최대 시간이다.
// 로그인은 연결할 때만 확인하므로, 권한을 잃은 사용자의 연결도 이 시간 안에 끊긴다.
const loginStreamTimeout = "1h"

// ValidAppLogin은 라우트로 받은 로그인 설정이 쓸 수 있는 값인지다.
func ValidAppLogin(l *AppLogin) bool { return l != nil && applogin.ValidPublicPaths(l.PublicPaths) }

// loginCookiePattern은 앱에 보내지 않는 aven 쿠키다(대시보드 세션, 앱 로그인).
const loginCookiePattern = `(?:^|;)\s*(?:` + applogin.SessionCookie + `|` + applogin.BinderCookie + `|aven_session)\s*=[^;]*`

// pathOverrideHeaders는 일부 프레임워크가 요청 경로 대신 쓰는 헤더다. 공개 경로가 있는 호스트에서 그대로 넘기면
// "GET /hooks/x"에 "X-Original-URL: /admin"을 붙여 로그인 없이 /admin을 열 수 있다. gate에서 거르면 방문자가
// Connection 헤더로 확인 요청에서만 빼 버릴 수 있으므로 확인하기 전에 지운다.
var pathOverrideHeaders = func() []string {
	var out []string
	for _, k := range []string{"Original", "Rewrite", "Override"} {
		for _, sep := range []string{"--", "-_", "_-", "__"} {
			out = append(out, "X"+sep[:1]+k+sep[1:]+"Url")
		}
	}
	return out
}()

// loginHandlers는 보호된 호스트의 앞부분이다. 순서대로: 방문자가 보낸 X-Aven-* 헤더를 지우고, 로그인을 확인하고,
// 허용(204 + X-Aven-Login-Result: allow)일 때만 aven 쿠키를 지운 원래 요청을 다음 handler로 넘긴다.
// 확인 응답이 다르거나 socket에 연결할 수 없으면 원래 요청은 다음으로 가지 않는다.
func (h *hostCfg) loginHandlers() []map[string]any {
	set := map[string][]string{
		"Host":                   {applogin.Host},
		applogin.HeaderHost:      {"{http.request.hostport}"},
		applogin.HeaderDomain:    {h.host},
		applogin.HeaderMethod:    {"{http.request.orig_method}"},
		applogin.HeaderURI:       {"{http.request.orig_uri}"},
		applogin.HeaderScheme:    {"{http.request.scheme}"},
		applogin.HeaderHTTPSPort: {strconv.Itoa(h.httpsPort)},
		applogin.HeaderPublic:    {strings.Join(h.login.PublicPaths, " ")},
	}
	if h.trustProto {
		set[applogin.HeaderForwarded] = []string{"{http.request.header.X-Forwarded-Proto}"}
	}
	if h.wakeSecret != "" {
		set["X-Aven-Wake-Secret"] = []string{h.wakeSecret}
	}
	request := map[string]any{"replace": map[string]any{"Cookie": []map[string]any{
		{"search_regexp": loginCookiePattern, "replace": ""},
		{"search_regexp": `^[;\s]+`, "replace": ""},
	}}}
	if h.login.Identity {
		identity := map[string][]string{}
		for _, k := range []string{applogin.HeaderUserID, applogin.HeaderUserEmail, applogin.HeaderUserName, applogin.HeaderUserRole} {
			identity[k] = []string{"{http.reverse_proxy.header." + k + "}"}
		}
		request["set"] = identity
	}
	allowed := []map[string]any{
		{"handle": []map[string]any{{"handler": "headers", "request": request,
			// 앞단 CDN(Cloudflare 등)이 보호된 응답을 저장해 로그인하지 않은 사람에게 주지 않게 한다.
			"response": map[string]any{
				"deferred": true,
				"add":      map[string][]string{"Cache-Control": {"private"}},
				"set":      map[string][]string{"CDN-Cache-Control": {"no-store"}, "Cloudflare-CDN-Cache-Control": {"no-store"}},
				"replace": map[string]any{"Cache-Control": []map[string]any{
					{"search_regexp": `(?i)\bpublic\b|\bs-maxage\s*=\s*"?\d+"?`, "replace": "private"}}},
			}}}},
		{"match": []map[string]any{{"header_regexp": map[string]any{"Cookie": map[string]any{"pattern": `^\s*$`}}}},
			"handle": []map[string]any{{"handler": "headers", "request": map[string]any{"delete": []string{"Cookie"}}}}},
		// 방문자가 "Connection: X-Aven-User-Id"로 신원 헤더를 hop-by-hop 헤더처럼 지우게 만들지 못하게 한다.
		{"match": []map[string]any{{"header": map[string][]string{"Upgrade": {"*"}}}},
			"handle": []map[string]any{{"handler": "headers", "request": map[string]any{"set": map[string][]string{"Connection": {"Upgrade"}}}}}},
		{"match": []map[string]any{{"not": []map[string]any{{"header": map[string][]string{"Upgrade": {"*"}}}}}},
			"handle": []map[string]any{{"handler": "headers", "request": map[string]any{"delete": []string{"Connection"}}}}},
	}
	// "_"를 "-"와 같게 읽는 앱(CGI, WSGI)이 있어 두 모양을 모두 지운다.
	remove := []string{"X-Aven*", "X_Aven*"}
	if len(h.login.PublicPaths) > 0 {
		remove = append(remove, pathOverrideHeaders...)
	}
	return []map[string]any{
		{"handler": "headers", "request": map[string]any{"delete": remove}},
		{
			"handler":   "reverse_proxy",
			"upstreams": []map[string]any{{"dial": h.loginDial}},
			"rewrite":   map[string]any{"method": "GET", "uri": applogin.CheckPath},
			"transport": map[string]any{"protocol": "http", "dial_timeout": "3s", "response_header_timeout": "15s"},
			"headers":   map[string]any{"request": map[string]any{"set": set}},
			"handle_response": []map[string]any{{
				"match":  map[string]any{"status_code": []int{204}, "headers": map[string][]string{applogin.HeaderResult: {applogin.ResultAllow}}},
				"routes": allowed,
			}},
		},
	}
}

// loginLock은 아무도 모르는 비밀번호의 basic auth다(프로세스마다 한 번 만든다).
var loginLock = sync.OnceValue(func() *BasicAuth {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(base64.RawURLEncoding.EncodeToString(b)), bcrypt.MinCost)
	if err != nil {
		panic(err)
	}
	return &BasicAuth{User: "aven-login-unsupported", Hash: string(hash)}
})

// HasAppLogin은 로그인이 필요한 라우트가 있는지다.
func HasAppLogin(routes []Route) bool {
	for _, r := range routes {
		if r.AppLogin != nil {
			return true
		}
	}
	return false
}

// LockAppLogin은 AppLogin을 모르는 옛 agent에 보낼 복사본이다. 필드만 빼면 앱이 그대로 공개되므로, 보호된 호스트는
// 누구도 통과할 수 없는 basic auth로 잠근다(라우트를 아예 빼면 와일드카드 도메인이 그 호스트를 가져간다).
func LockAppLogin(routes []Route) []Route {
	locked := map[string]bool{}
	for _, r := range routes {
		if r.AppLogin != nil {
			for _, h := range r.Hosts {
				locked[h] = true
			}
		}
	}
	out := make([]Route, len(routes))
	for i, r := range routes {
		for _, h := range r.Hosts {
			if locked[h] {
				r.AppLogin, r.Edge, r.Redirect, r.Auth = nil, nil, nil, loginLock()
				break
			}
		}
		out[i] = r
	}
	return out
}
