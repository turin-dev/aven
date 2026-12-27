package applogin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// GrantTTL은 확인 결과(허용)를 다시 쓰는 시간이다. 로그아웃, 권한 회수, 사용자 비활성화는 늦어도 이 시간 뒤에 적용된다.
	GrantTTL = 10 * time.Second
	// maxGrants는 기억하는 허용 수의 상한이다.
	maxGrants = 10000
	// checkTimeout은 서버의 답을 기다리는 시간이다.
	checkTimeout = 10 * time.Second
	// binderMaxAge는 로그인을 시작하고 끝낼 때까지의 시간이다(BinderCookie).
	binderMaxAge = 15 * 60
)

type grant struct {
	user  User
	until time.Time
}

type flight struct {
	done  chan struct{}
	reply Reply
	err   error
}

// Gate는 Caddy의 확인 요청에 답하는 handler다. 노드마다 하나씩 있다.
type Gate struct {
	Backend Backend
	Now     func() time.Time // 테스트용

	mu      sync.Mutex
	grants  map[string]grant
	flights map[string]*flight
}

func (g *Gate) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Handle은 r이 로그인 확인 요청이면 처리하고 true를 돌려준다. gate가 없으면 막는다.
func Handle(w http.ResponseWriter, r *http.Request, g *Gate) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !strings.EqualFold(host, Host) {
		return false
	}
	if r.Method != http.MethodGet || r.URL.Path != CheckPath {
		http.Error(w, "not found", http.StatusNotFound)
		return true
	}
	if g == nil || g.Backend == nil {
		unavailable(w)
		return true
	}
	g.serve(w, r)
	return true
}

func (g *Gate) serve(w http.ResponseWriter, r *http.Request) {
	h := r.Header
	host, port, ok := splitHost(h.Get(HeaderHost), h.Get(HeaderHTTPSPort))
	domain, method, uri := strings.ToLower(h.Get(HeaderDomain)), h.Get(HeaderMethod), h.Get(HeaderURI)
	if !ok || method == "" || uri == "" || !HostMatches(domain, host) {
		unavailable(w)
		return
	}
	path, query, _ := strings.Cut(uri, "?")
	reserved := strings.HasPrefix(path, PathPrefix)
	if !reserved && IsPublic(strings.Fields(h.Get(HeaderPublic)), uri) {
		allow(w, User{})
		return
	}
	if h.Get(HeaderScheme) != "https" && h.Get(HeaderForwarded) != "https" {
		// 로그인 쿠키는 Secure라 http에서는 쓸 수 없다. https로 보내면 앞단이 X-Forwarded-Proto를 주지 않을 때 끝없이 돈다.
		plain(w, http.StatusForbidden, "this site requires Aven login, which needs HTTPS")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), checkTimeout)
	defer cancel()
	call := Call{Host: host, Domain: domain, Port: port}
	if reserved {
		if path != CallbackPath || method != http.MethodGet {
			plain(w, http.StatusNotFound, "not found")
			return
		}
		g.callback(ctx, w, r, call, query)
		return
	}
	upgrade := h.Get("Upgrade") != ""
	reply := Reply{Result: ResultLogin}
	if tok := cookie(r, SessionCookie); tok != "" {
		call.Action, call.Token = ActionCheck, tok
		var err error
		if reply, err = g.check(ctx, call); err != nil {
			unavailable(w)
			return
		}
	}
	switch reply.Result {
	case ResultAllow:
		// 형제 subdomain의 페이지도 same-site라 SameSite=Lax 쿠키가 붙는다. 다른 origin이 시작한 쓰기 요청과 WebSocket은 막는다.
		if (upgrade || !safeMethod(method)) && crossOrigin(h, host) {
			plain(w, http.StatusForbidden, "cross-origin request rejected")
			return
		}
		allow(w, reply.User)
	case ResultForbidden:
		// 다른 계정으로 다시 시도할 수 있게 쿠키를 지운다.
		setCookie(w, SessionCookie, "", -1)
		if navigation(h, method, upgrade) {
			page(w, r, http.StatusForbidden, "이 앱에 접근할 권한이 없습니다", "프로젝트 관리자에게 접근 권한을 요청하세요. 다른 Aven 계정이 있으면 대시보드에서 계정을 바꾼 뒤 새로 고치세요.",
				"You do not have access to this app", "Ask a project admin for access. If you have another Aven account, switch to it in the dashboard and reload.")
			return
		}
		plain(w, http.StatusForbidden, "forbidden")
	case ResultLogin:
		if !navigation(h, method, upgrade) {
			w.Header().Set("X-Aven-Login", "required")
			plain(w, http.StatusUnauthorized, "Aven login required")
			return
		}
		binder := cookie(r, BinderCookie)
		if !validOpaque(binder) {
			binder = random()
		}
		call.Action, call.Token, call.Binder, call.URI = ActionBegin, "", binder, SafeReturnURI(uri)
		rep, err := g.Backend(ctx, call)
		if err != nil || rep.Result != ResultRedirect || !webURL(rep.Location) {
			unavailable(w)
			return
		}
		// 여러 탭이 같은 값을 나눠 쓴다. 로그인을 시작할 때마다 만료를 늦춘다.
		setCookie(w, BinderCookie, binder, binderMaxAge)
		redirect(w, rep.Location)
	default:
		unavailable(w)
	}
}

// callback은 대시보드가 돌려보낸 일회용 코드를 앱 세션으로 바꾼다. 코드는 로그인을 시작한 브라우저(BinderCookie)만 쓸 수 있다.
func (g *Gate) callback(ctx context.Context, w http.ResponseWriter, r *http.Request, call Call, query string) {
	q, err := url.ParseQuery(query)
	code, binder := "", cookie(r, BinderCookie)
	if err == nil && len(q["code"]) == 1 {
		code = q["code"][0]
	}
	fail := func() {
		page(w, r, http.StatusBadRequest, "로그인을 마치지 못했습니다", "링크가 만료됐거나 이 브라우저에서 시작한 로그인이 아닙니다. 쿠키를 허용한 뒤 앱을 다시 여세요.",
			"Sign-in could not be completed", "The link expired or the sign-in was not started in this browser. Allow cookies and open the app again.")
	}
	if !validOpaque(code) || !validOpaque(binder) {
		fail()
		return
	}
	call.Action, call.Code, call.Binder = ActionRedeem, code, binder
	rep, err := g.Backend(ctx, call)
	switch {
	case err != nil:
		unavailable(w)
	case rep.Result == ResultRedirect && validOpaque(rep.Token) && rep.MaxAgeS > 0 && strings.HasPrefix(rep.Location, "https://"):
		setCookie(w, SessionCookie, rep.Token, rep.MaxAgeS)
		redirect(w, rep.Location)
	default:
		fail()
	}
}

// check는 로그인 쿠키를 확인한다. 허용만 GrantTTL 동안 기억하고, 같은 쿠키의 동시 요청은 서버에 한 번만 묻는다.
func (g *Gate) check(ctx context.Context, c Call) (Reply, error) {
	if !validOpaque(c.Token) {
		return Reply{Result: ResultLogin}, nil
	}
	sum := sha256.Sum256([]byte(c.Domain + "\n" + c.Host + "\n" + c.Token))
	key := string(sum[:])
	g.mu.Lock()
	if gr, ok := g.grants[key]; ok {
		if g.now().Before(gr.until) {
			g.mu.Unlock()
			return Reply{Result: ResultAllow, User: gr.user}, nil
		}
		delete(g.grants, key)
	}
	f := g.flights[key]
	if f == nil {
		f = &flight{done: make(chan struct{})}
		if g.flights == nil {
			g.flights = map[string]*flight{}
		}
		g.flights[key] = f
		started := g.now()
		go func() {
			// 먼저 온 방문자가 떠나도 같이 기다리는 요청이 있으므로 그 연결과 따로 끝낸다.
			fctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
			defer cancel()
			f.reply, f.err = g.Backend(fctx, c)
			g.mu.Lock()
			delete(g.flights, key)
			if f.err == nil && f.reply.Result == ResultAllow {
				g.remember(key, grant{user: f.reply.User, until: started.Add(GrantTTL)})
			}
			g.mu.Unlock()
			close(f.done)
		}()
	}
	g.mu.Unlock()
	select {
	case <-f.done:
		return f.reply, f.err
	case <-ctx.Done():
		return Reply{}, ctx.Err()
	}
}

// remember는 g.mu를 잡고 부른다.
func (g *Gate) remember(key string, gr grant) {
	if len(g.grants) >= maxGrants {
		now := g.now()
		for k, v := range g.grants {
			if !now.Before(v.until) {
				delete(g.grants, k)
			}
		}
		if len(g.grants) >= maxGrants {
			clear(g.grants)
		}
	}
	if g.grants == nil {
		g.grants = map[string]grant{}
	}
	g.grants[key] = gr
}

// splitHost는 host[:port]를 나눈다. 포트는 노드의 HTTPS 포트와 같을 때만 남긴다: 방문자가 정한 다른 포트로 코드를
// 돌려보내면 그 포트의 다른 서비스가 코드를 받는다.
func splitHost(hostport, httpsPort string) (host string, port int, ok bool) {
	host = hostport
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		host = h
		if n, err := strconv.Atoi(p); err == nil && p == httpsPort && n != 443 {
			port = n
		}
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return host, port, host != "" && len(host) <= 253 && !strings.ContainsAny(host, " \t\r\n/\\@?#:[]*")
}

// navigation은 로그인 화면으로 보내도 되는 브라우저의 페이지 이동인지다. fetch/XHR, 이미지, 쓰기 요청, WebSocket은 401을 받는다.
func navigation(h http.Header, method string, upgrade bool) bool {
	if method != http.MethodGet || upgrade {
		return false
	}
	if mode := h.Get("Sec-Fetch-Mode"); mode != "" {
		return mode == "navigate"
	}
	return strings.Contains(h.Get("Accept"), "text/html")
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// crossOrigin은 브라우저가 다른 origin에서 보낸 요청인지다. 두 헤더가 모두 없으면 브라우저가 아니다.
func crossOrigin(h http.Header, host string) bool {
	switch h.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return false
	case "":
	default:
		return true
	}
	o := h.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	return err != nil || !strings.EqualFold(u.Hostname(), host)
}

// cookie는 이름이 정확히 하나인 쿠키의 값이다(여러 개면 어느 것이 진짜인지 알 수 없으므로 없는 것으로 본다).
func cookie(r *http.Request, name string) string {
	cs := r.CookiesNamed(name)
	if len(cs) != 1 {
		return ""
	}
	return cs[0].Value
}

func setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func random() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// validOpaque는 random()이 만든 모양(32바이트 base64url)인지다.
func validOpaque(s string) bool {
	if len(s) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil
}

func webURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

// ---- 응답 ----

func allow(w http.ResponseWriter, u User) {
	h := w.Header()
	h.Set(HeaderResult, ResultAllow)
	// 값이 없어도 항상 보낸다: Caddy는 없는 응답 헤더의 placeholder를 글자 그대로 남긴다.
	h.Set(HeaderUserID, u.ID)
	h.Set(HeaderUserEmail, asciiOnly(u.Email))
	h.Set(HeaderUserName, url.PathEscape(u.Name))
	h.Set(HeaderUserRole, u.Role)
	w.WriteHeader(http.StatusNoContent)
}

func asciiOnly(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] >= 0x7f {
			return ""
		}
	}
	return s
}

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func redirect(w http.ResponseWriter, location string) {
	noStore(w)
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusSeeOther)
}

func plain(w http.ResponseWriter, status int, msg string) {
	noStore(w)
	http.Error(w, msg, status)
}

func unavailable(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	plain(w, http.StatusServiceUnavailable, "Aven login is temporarily unavailable")
}

func page(w http.ResponseWriter, r *http.Request, status int, titleKo, bodyKo, titleEn, bodyEn string) {
	noStore(w)
	WritePage(w, r, status, titleKo, bodyKo, titleEn, bodyEn)
}

// WritePage는 짧은 안내 화면이다. 브라우저 언어가 한국어면 한국어, 아니면 영어로 보여 준다.
func WritePage(w http.ResponseWriter, r *http.Request, status int, titleKo, bodyKo, titleEn, bodyEn string) {
	lang, title, body := "en", titleEn, bodyEn
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "ko") {
		lang, title, body = "ko", titleKo, bodyKo
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Vary", "Accept-Language")
	w.WriteHeader(status)
	title, body = html.EscapeString(title), html.EscapeString(body)
	fmt.Fprintf(w, `<!doctype html><html lang="%s"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>%s</title></head>`+
		`<body style="font-family:system-ui,sans-serif;max-width:480px;margin:15vh auto;padding:0 16px"><h1 style="font-size:18px">%s</h1><p>%s</p></body></html>`, lang, title, title, body)
}
