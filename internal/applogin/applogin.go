// Package applogin은 배포한 앱의 도메인 앞에 aven 로그인을 두는 기능("Aven 로그인 필요")의 노드 쪽 절반이다.
//
// aven-proxy(Caddy)는 보호된 호스트의 요청마다 본문 없는 확인 요청을 wake socket(Host: aven-app-login.invalid)으로 먼저 보낸다.
// Gate가 그 요청에 답한다: 204와 X-Aven-Login-Result: allow일 때만 Caddy가 원래 요청을 앱(엣지 엔진, wake handler 포함)으로
// 넘기고, 그 밖의 응답(리다이렉트, 401, 403, 503)은 그대로 방문자에게 간다. socket이 닫혀 있거나 서버에 물어볼 수 없으면 요청은
// 앱에 닿지 않는다(fail closed).
//
// 세션과 권한은 서버만 안다. 로컬 노드는 Backend로 서버 함수를 바로 부르고, 원격 노드는 agent가 app_login 요청으로 묻는다.
package applogin

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	// Host/CheckPath는 Caddy가 보내는 확인 요청의 가짜 Host와 경로다(일반 wake 요청과 구분한다).
	Host      = "aven-app-login.invalid"
	CheckPath = "/api/internal/app-login"

	// PathPrefix 아래 경로는 보호된 호스트에서 aven이 직접 처리한다(앱에 가지 않는다).
	PathPrefix   = "/.well-known/aven/app-login/"
	CallbackPath = PathPrefix + "callback"

	// SessionCookie는 앱 호스트의 로그인 쿠키, BinderCookie는 로그인을 시작한 브라우저를 코드와 묶는 쿠키다.
	// __Host- 접두어라 Secure이고 Domain이 없으며, 형제 subdomain이 심을 수 없다.
	SessionCookie = "__Host-aven_app"
	BinderCookie  = "__Host-aven_app_login"

	// Caddy → Gate 요청 헤더. Caddy가 매번 덮어쓰므로 방문자가 정할 수 없다.
	HeaderHost      = "X-Aven-Login-Host"       // 방문자가 부른 호스트[:port]
	HeaderDomain    = "X-Aven-Login-Domain"     // 라우트의 도메인(와일드카드면 *.example.com)
	HeaderMethod    = "X-Aven-Login-Method"     // 원래 메서드
	HeaderURI       = "X-Aven-Login-Uri"        // 원래 request URI
	HeaderScheme    = "X-Aven-Login-Scheme"     // aven-proxy가 받은 scheme
	HeaderForwarded = "X-Aven-Login-Forwarded"  // 믿는 앞단의 X-Forwarded-Proto(trust_forwarded_proto일 때만)
	HeaderHTTPSPort = "X-Aven-Login-Https-Port" // aven-proxy의 HTTPS 포트
	HeaderPublic    = "X-Aven-Login-Public"     // 공개 경로 목록(공백으로 구분)

	// Gate → Caddy 응답 헤더.
	HeaderResult = "X-Aven-Login-Result"
	ResultAllow  = "allow"

	// 앱에 주는 사용자 정보(identity_headers를 켠 도메인만).
	HeaderUserID    = "X-Aven-User-Id"
	HeaderUserEmail = "X-Aven-User-Email"
	HeaderUserName  = "X-Aven-User-Name" // UTF-8을 percent-encoding한 값
	HeaderUserRole  = "X-Aven-User-Role" // viewer | member | admin

	// MaxPublicPaths는 도메인 하나의 공개 경로 수다.
	MaxPublicPaths = 20
	// MaxReturnURI는 로그인 뒤 돌아갈 주소의 최대 길이다. 넘으면 "/"로 돌아간다(로그인 화면의 next 한도 2048 안에 들어가게).
	MaxReturnURI = 1000
)

// Action은 노드가 서버에 묻는 종류다.
const (
	ActionCheck  = "check"  // 로그인 쿠키가 지금도 유효한지
	ActionBegin  = "begin"  // 로그인을 시작할 대시보드 주소
	ActionRedeem = "redeem" // 일회용 코드를 앱 세션으로 바꾸기
)

// Result는 서버의 답이다. 모르는 값은 거부로 다룬다.
const (
	ResultLogin     = "login"     // 로그인이 없거나 만료됐다
	ResultForbidden = "forbidden" // 로그인했지만 이 앱에 접근할 수 없다
	ResultRedirect  = "redirect"  // Location으로 보낸다(begin, redeem)
)

// Call은 노드 → 서버 요청이다.
type Call struct {
	Action string `json:"action"`
	Host   string `json:"host"`   // 방문자가 부른 호스트(포트 없음)
	Domain string `json:"domain"` // 라우트의 도메인
	Port   int    `json:"port,omitempty"`
	Token  string `json:"token,omitempty"`
	Binder string `json:"binder,omitempty"`
	Code   string `json:"code,omitempty"`
	URI    string `json:"uri,omitempty"`
}

// User는 로그인한 사용자다.
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
	Role  string `json:"role"`
}

// Reply는 서버의 답이다.
type Reply struct {
	Result   string `json:"result"`
	User     User   `json:"user"`
	Location string `json:"location,omitempty"`
	Token    string `json:"token,omitempty"`
	MaxAgeS  int    `json:"max_age_s,omitempty"`
}

// Backend는 서버에 묻는 함수다. 오류면 요청을 막는다(503).
type Backend func(ctx context.Context, c Call) (Reply, error)

// ErrUnavailable은 로그인 확인을 할 수 없는 상태다.
var ErrUnavailable = errors.New("app login is not available")

// Domain matching ------------------------------------------------------------

// HostMatches는 방문자의 호스트가 라우트의 도메인에 속하는지다(와일드카드는 한 단계 아래만).
func HostMatches(domain, host string) bool {
	if domain == "" || host == "" || strings.HasPrefix(host, "*") {
		return false
	}
	if rest, ok := strings.CutPrefix(domain, "*."); ok {
		label, parent, found := strings.Cut(host, ".")
		return found && label != "" && parent == rest
	}
	return domain == host
}

// 공개 경로 -------------------------------------------------------------------

func safePathByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("/-._~", c) >= 0
}

// plainPath는 앱마다 다르게 읽힐 여지가 없는 경로인지다. percent-encoding, ";", "\", "//", 점 segment가 있으면 아니다:
// "/hooks/%2e%2e/admin"이나 "/hooks/..;/admin"을 앱이 "/admin"으로 읽으면 공개 경로로 보호를 지나칠 수 있다.
func plainPath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.Contains(p, "//") {
		return false
	}
	for i := 0; i < len(p); i++ {
		if !safePathByte(p[i]) {
			return false
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// NormalizePublicPaths는 로그인 없이 열 경로 목록을 검사하고 중복을 없앤다. "/x"는 그 경로만, "/x/*"는 /x와 그 아래다.
func NormalizePublicPaths(in []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, raw := range in {
		p := strings.TrimSpace(raw)
		base := strings.TrimSuffix(p, "/*")
		switch {
		case p == "":
			continue
		case base == "":
			return nil, fmt.Errorf("public path %q would open the whole domain; turn the login off instead", raw)
		case len(p) > 256 || !plainPath(base) || (base != p && strings.HasSuffix(base, "/")):
			return nil, fmt.Errorf("invalid public path %q (use /path or /path/* with letters, digits and - . _ ~)", raw)
		case strings.HasPrefix(base+"/", PathPrefix):
			return nil, fmt.Errorf("public path %q is reserved by Aven", raw)
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(out) > MaxPublicPaths {
		return nil, fmt.Errorf("too many public paths (max %d)", MaxPublicPaths)
	}
	return out, nil
}

// ValidPublicPaths는 목록이 이미 정규화된 값인지다(라우트를 받는 쪽의 검사).
func ValidPublicPaths(in []string) bool {
	out, err := NormalizePublicPaths(in)
	return err == nil && len(out) == len(in) && strings.Join(out, " ") == strings.Join(in, " ")
}

// IsPublic은 request URI가 공개 경로인지다. 정리하지 않은 원래 경로로 판단하고, 조금이라도 모호하면 공개가 아니다.
func IsPublic(patterns []string, uri string) bool {
	p, _, _ := strings.Cut(uri, "?")
	if !plainPath(p) {
		return false
	}
	for _, pat := range patterns {
		if base, ok := strings.CutSuffix(pat, "/*"); ok {
			if base != "" && (p == base || strings.HasPrefix(p, base+"/")) {
				return true
			}
		} else if p == pat {
			return true
		}
	}
	return false
}

// SafeReturnURI는 로그인 뒤 돌아갈 주소다(같은 호스트의 경로와 쿼리). 쓸 수 없는 값이면 "/"다.
func SafeReturnURI(uri string) string {
	if !strings.HasPrefix(uri, "/") || len(uri) > MaxReturnURI || strings.HasPrefix(uri, PathPrefix) {
		return "/"
	}
	for i := 0; i < len(uri); i++ {
		if c := uri[i]; c <= ' ' || c >= 0x7f || c == '\\' {
			return "/"
		}
	}
	return uri
}
