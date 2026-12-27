package api

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/applogin"
	"github.com/turin-dev/aven/internal/store"
)

// ---- 도메인의 aven 로그인("Aven 로그인 필요") ----
//
// 1. 로그인 쿠키가 없는 방문자를 노드의 gate(internal/applogin)가 GET /api/app-login/authorize?state=...로 보낸다. state는
//    서버가 서명한 값이라(호스트, 도메인, 돌아갈 경로, 만료, 시작한 브라우저의 BinderCookie 해시) 다른 주소로 보낼 수 없다.
// 2. 대시보드 세션이 없으면 평소의 로그인 화면(비밀번호, SAML, 패스키, 2FA)을 거쳐 돌아온다.
// 3. 권한이 있으면 1분짜리 일회용 코드를 붙여 앱 호스트의 callback으로 보낸다. 코드는 그 호스트와 BinderCookie에 묶여 있다.
// 4. gate가 코드를 앱 세션으로 바꿔 앱 호스트만의 쿠키를 만든다. 이후 요청마다 대시보드 세션, 계정, 권한을 다시 본다.

const (
	appLoginAuthorizePath = "/api/app-login/authorize"
	appLoginStateTTL      = 15 * time.Minute
	appLoginCodeTTL       = time.Minute
	appLoginSessionTTL    = 24 * time.Hour // 지나면 대시보드 세션으로 조용히 다시 로그인한다
)

var errAppLoginOff = errors.New("this domain does not require Aven login")

// appLoginBase는 로그인할 대시보드 주소다(AVEN_PUBLIC_URL, 없으면 aven-server 자신의 공개 호스트).
func (s *Server) appLoginBase() (string, error) {
	base := strings.TrimSpace(s.PublicURL)
	if base == "" && s.Deploy != nil && s.Deploy.Cfg.SelfHost != "" {
		base = "https://" + s.Deploy.Cfg.SelfHost
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("Aven login needs the dashboard address: set AVEN_PUBLIC_URL")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

type appLoginState struct {
	host, domain, binderHash, uri string
	port                          int
	expires                       time.Time
}

func (s *Server) appLoginMAC(payload string) []byte {
	mac := hmac.New(sha256.New, s.SessionKey)
	mac.Write([]byte("aven-app-login-state\x00" + payload))
	return mac.Sum(nil)
}

func (s *Server) signAppLoginState(st appLoginState) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(strings.Join([]string{st.host, st.domain, strconv.Itoa(st.port),
		strconv.FormatInt(st.expires.Unix(), 10), st.binderHash, st.uri}, "\n")))
	return payload + "." + base64.RawURLEncoding.EncodeToString(s.appLoginMAC(payload))
}

func (s *Server) parseAppLoginState(raw string, now time.Time) (st appLoginState, ok bool) {
	payload, sig, found := strings.Cut(raw, ".")
	mac, err := base64.RawURLEncoding.DecodeString(sig)
	if !found || err != nil || len(s.SessionKey) == 0 || !hmac.Equal(mac, s.appLoginMAC(payload)) {
		return st, false
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	f := strings.SplitN(string(b), "\n", 6)
	if err != nil || len(f) != 6 {
		return st, false
	}
	port, err1 := strconv.Atoi(f[2])
	exp, err2 := strconv.ParseInt(f[3], 10, 64)
	st = appLoginState{host: f[0], domain: f[1], port: port, expires: time.Unix(exp, 0), binderHash: f[4], uri: applogin.SafeReturnURI(f[5])}
	return st, err1 == nil && err2 == nil && now.Before(st.expires) && applogin.HostMatches(st.domain, st.host)
}

func appLoginOrigin(host string, port int) string {
	if port > 0 && port != 443 {
		host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	return "https://" + host
}

type appLoginTarget struct {
	in  *store.Instance
	env *store.Environment
}

// appLoginTarget은 로그인이 켜진 도메인의 인스턴스와 환경이다. 도메인은 노드의 라우트가 정한 값이라 와일드카드도 그대로다.
func (s *Server) appLoginTarget(ctx context.Context, domain string) (*appLoginTarget, error) {
	st, err := s.Store.GetDomainState(ctx, domain)
	if err != nil {
		return nil, err
	}
	in, err := s.Store.GetInstance(ctx, st.InstanceID)
	if err != nil {
		return nil, err
	}
	for _, d := range in.Domains {
		if d.Host == domain && d.Login != nil && d.Login.Enabled {
			env, err := s.Store.GetEnvironment(ctx, in.EnvironmentID)
			if err != nil {
				return nil, err
			}
			return &appLoginTarget{in: in, env: env}, nil
		}
	}
	return nil, errAppLoginOff
}

// appLoginPrincipal은 대시보드 세션 ID의 사용자다. 세션이 끝났거나, 계정이 비활성화됐거나, SSO·2FA 조건을 더는 지키지 않으면 nil이다.
func (s *Server) appLoginPrincipal(ctx context.Context, sessionID, userID string) (*principal, error) {
	se, err := s.Store.GetSessionByID(ctx, sessionID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	u, err := s.sessionUser(ctx, se, time.Now())
	if err != nil || u == nil || u.ID != userID {
		return nil, err
	}
	p := &principal{User: u, Via: viaSession, SessionID: se.ID, SAML: se.SAMLAuthenticated}
	if !s.samlSessionOK(ctx, p) {
		return nil, nil
	}
	if _, setup, err := s.mfaSetupRequired(ctx, u); err != nil || setup {
		return nil, err
	}
	return p, nil
}

// appLoginLevel은 사용자가 앱에 가진 권한이다(viewer 미만이면 lvNone). 제한된 환경은 프로젝트 admin만 된다.
func (s *Server) appLoginLevel(ctx context.Context, p *principal, t *appLoginTarget) (int, error) {
	return s.projectLevel(ctx, p, t.env.ProjectID, t.env.ID)
}

// AppLogin은 노드의 gate가 묻는 것에 답한다(deploy.Manager.SetAppLogin). 오류면 gate가 요청을 막는다.
func (s *Server) AppLogin(ctx context.Context, c applogin.Call) (applogin.Reply, error) {
	none := applogin.Reply{}
	if s.Store == nil || len(s.SessionKey) == 0 {
		return none, applogin.ErrUnavailable
	}
	if !applogin.HostMatches(c.Domain, c.Host) {
		return none, errors.New("host does not belong to the domain")
	}
	t, err := s.appLoginTarget(ctx, c.Domain)
	if err != nil {
		return none, err
	}
	login := applogin.Reply{Result: applogin.ResultLogin}
	switch c.Action {
	case applogin.ActionCheck:
		a, err := s.Store.GetAppLoginSession(ctx, hashSecret(c.Token))
		if errors.Is(err, store.ErrNotFound) || (err == nil && a.Host != c.Host) {
			return login, nil
		} else if err != nil {
			return none, err
		}
		p, err := s.appLoginPrincipal(ctx, a.SessionID, a.UserID)
		if err != nil {
			return none, err
		}
		if p == nil {
			return login, nil
		}
		lv, err := s.appLoginLevel(ctx, p, t)
		if err != nil {
			return none, err
		}
		if lv < lvViewer {
			return applogin.Reply{Result: applogin.ResultForbidden}, nil
		}
		return applogin.Reply{Result: applogin.ResultAllow, User: applogin.User{ID: p.User.ID, Email: p.User.Email, Name: p.User.Name, Role: levelRole(lv)}}, nil

	case applogin.ActionBegin:
		base, err := s.appLoginBase()
		if err != nil {
			return none, err
		}
		state := s.signAppLoginState(appLoginState{host: c.Host, domain: c.Domain, port: c.Port, binderHash: hashSecret(c.Binder),
			uri: applogin.SafeReturnURI(c.URI), expires: time.Now().Add(appLoginStateTTL)})
		return applogin.Reply{Result: applogin.ResultRedirect, Location: base + appLoginAuthorizePath + "?state=" + state}, nil

	case applogin.ActionRedeem:
		// 먼저 지운다: 호스트나 브라우저가 다르면 그 코드는 다시 쓸 수 없다.
		code, err := s.Store.ConsumeAppLoginCode(ctx, hashSecret(c.Code))
		if errors.Is(err, store.ErrNotFound) {
			return login, nil
		} else if err != nil {
			return none, err
		}
		if code.Host != c.Host || code.Domain != c.Domain || subtle.ConstantTimeCompare([]byte(code.BinderHash), []byte(hashSecret(c.Binder))) != 1 {
			return login, nil
		}
		p, err := s.appLoginPrincipal(ctx, code.SessionID, code.UserID)
		if err != nil {
			return none, err
		}
		if p == nil {
			return login, nil
		}
		if lv, err := s.appLoginLevel(ctx, p, t); err != nil {
			return none, err
		} else if lv < lvViewer {
			return applogin.Reply{Result: applogin.ResultForbidden}, nil
		}
		tok := randomToken(32)
		a := &store.AppLoginSession{Host: c.Host, UserID: p.User.ID, SessionID: p.SessionID, ExpiresAt: time.Now().Add(appLoginSessionTTL)}
		if err := s.Store.CreateAppLoginSession(ctx, a, hashSecret(tok)); err != nil {
			return none, err
		}
		return applogin.Reply{Result: applogin.ResultRedirect, Location: code.Location, Token: tok, MaxAgeS: int(appLoginSessionTTL.Seconds())}, nil
	}
	return none, fmt.Errorf("unknown action %q", c.Action)
}

// appLoginAuthorize: GET /api/app-login/authorize?state= — 대시보드 세션으로 앱 로그인 코드를 만들어 앱 호스트로 돌려보낸다.
func (s *Server) appLoginAuthorize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	raw, ok := oauthSingle(r.URL.Query(), "state")
	st, valid := appLoginState{}, false
	if ok && s.Store != nil && len(raw) <= 4096 {
		st, valid = s.parseAppLoginState(raw, time.Now())
	}
	if !valid {
		applogin.WritePage(w, r, 400, "로그인 링크가 올바르지 않습니다", "링크가 만료됐습니다. 앱을 다시 여세요.", "Invalid sign-in link", "The link has expired. Open the app again.")
		return
	}
	ctx := r.Context()
	unavailable := func(err error) {
		s.Log.Warn("app login", "host", st.host, "err", err)
		applogin.WritePage(w, r, 503, "지금은 로그인할 수 없습니다", "잠시 뒤 앱을 다시 여세요.", "Sign-in is not available right now", "Open the app again in a moment.")
	}
	p := s.oauthSession(w, r)
	if p == nil {
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			oauthBounce(w, r.URL.RequestURI()) // SameSite=Strict 세션 쿠키가 붙도록 같은 origin에서 한 번 더 이동한다
			return
		}
		http.Redirect(w, r, "/login/?"+url.Values{"next": {r.URL.RequestURI()}}.Encode(), http.StatusSeeOther)
		return
	}
	switch problem, err := s.interactiveSessionProblem(ctx, p); {
	case err != nil:
		unavailable(err)
		return
	case problem == "view_as":
		applogin.WritePage(w, r, 403, "사용자로 보기 중에는 앱에 로그인할 수 없습니다", "대시보드에서 보기를 끝낸 뒤 앱을 다시 여세요.",
			"You cannot sign in to an app while viewing as another user", "Stop viewing as the user in the dashboard, then open the app again.")
		return
	case problem != "":
		applogin.WritePage(w, r, 403, "먼저 2단계 인증을 설정하세요", "대시보드의 계정 › 보안에서 설정한 뒤 앱을 다시 여세요.",
			"Set up two-factor authentication first", "Set it up in the dashboard under Account › Security, then open the app again.")
		return
	}
	t, err := s.appLoginTarget(ctx, st.domain)
	if err != nil {
		unavailable(err)
		return
	}
	lv, err := s.appLoginLevel(ctx, p, t)
	if err != nil {
		unavailable(err)
		return
	}
	if lv < lvViewer {
		applogin.WritePage(w, r, 403, "이 앱에 접근할 권한이 없습니다", p.User.Display()+" 계정은 이 앱의 프로젝트를 볼 수 없습니다. 프로젝트 관리자에게 요청하거나 다른 계정으로 로그인하세요.",
			"You do not have access to this app", "The account "+p.User.Display()+" cannot view this app's project. Ask a project admin or sign in with another account.")
		return
	}
	code := randomToken(32)
	if err := s.Store.CreateAppLoginCode(ctx, &store.AppLoginCode{Host: st.host, Domain: st.domain, BinderHash: st.binderHash, UserID: p.User.ID, SessionID: p.SessionID,
		Location: appLoginOrigin(st.host, st.port) + st.uri, ExpiresAt: time.Now().Add(appLoginCodeTTL)}, hashSecret(code)); err != nil {
		unavailable(err)
		return
	}
	s.audit(withPrincipal(r, p), "auth.app_login", t.in.ID, p.User.Display()+" 앱 로그인: "+st.host)
	http.Redirect(w, r, appLoginOrigin(st.host, st.port)+applogin.CallbackPath+"?code="+code, http.StatusSeeOther)
}

// ---- 도메인 설정(login) ----

// normalizeDomainLogin은 도메인 하나의 login을 검사하고 정규화한다. prev는 저장돼 있던 같은 호스트의 값이다.
// login 키가 없으면 지금 값을 유지한다: 이 필드를 모르는 옛 CLI나 스크립트가 도메인 목록을 통째로 보내도 보호가 풀리지 않는다.
// 끄려면 {"enabled": false}를 명시해야 한다(도메인 하나를 PATCH할 때는 null도 된다).
func (s *Server) normalizeDomainLogin(ctx context.Context, in *store.Instance, d *store.Domain, prev *store.DomainLogin) error {
	if d.Login == nil {
		if prev == nil {
			return nil
		}
		keep := *prev
		d.Login = &keep
	}
	if !d.Login.Enabled {
		d.Login = nil
		return nil
	}
	l := *d.Login
	paths, err := applogin.NormalizePublicPaths(l.PublicPaths)
	if err != nil {
		return fmt.Errorf("login.public_paths: %w", err)
	}
	l.PublicPaths = paths
	d.Login = &l
	switch {
	case d.Redirect != nil:
		return errors.New("a redirect domain cannot require Aven login (turn one of them off)")
	case d.TLS == "off" && !d.TrustForwardedProto:
		return errors.New("Aven login needs HTTPS: use another TLS mode, or set trust_forwarded_proto when a proxy in front terminates TLS")
	}
	if prev != nil {
		return nil
	}
	base, err := s.appLoginBase()
	if err != nil {
		return err
	}
	if u, err := url.Parse(base); err == nil && strings.EqualFold(u.Hostname(), d.Host) {
		return errors.New("the Aven dashboard itself cannot require Aven login")
	}
	if s.Deploy == nil {
		return nil
	}
	if s.Deploy.IsSelfService(in.ServiceID) {
		return errors.New("the Aven dashboard itself cannot require Aven login")
	}
	for _, n := range s.Deploy.AppLoginNodes(ctx, in) {
		if err := s.Deploy.AppLoginSupported(ctx, n); err != nil {
			return err
		}
	}
	return nil
}

func hasDomainLogin(doms []store.Domain) bool {
	return slices.ContainsFunc(doms, func(d store.Domain) bool { return d.Login != nil && d.Login.Enabled })
}

// checkLoginMove는 로그인이 필요한 도메인이 있는 서비스가 로그인을 강제할 수 없는 노드로 옮겨 가지 않게 한다.
func (s *Server) checkLoginMove(ctx context.Context, before, after *store.Instance) error {
	if s.Deploy == nil || !hasDomainLogin(after.Domains) {
		return nil
	}
	had := s.Deploy.AppLoginNodes(ctx, before)
	for _, n := range s.Deploy.AppLoginNodes(ctx, after) {
		if !slices.Contains(had, n) {
			if err := s.Deploy.AppLoginSupported(ctx, n); err != nil {
				return err
			}
		}
	}
	return nil
}

func domainLogins(doms []store.Domain) map[string]*store.DomainLogin {
	out := map[string]*store.DomainLogin{}
	for _, d := range doms {
		out[d.Host] = d.Login
	}
	return out
}

// loginTurnedOn은 이미 공개돼 있던 도메인이나 경로에 로그인을 새로 켰는지다(공개 경로를 뺀 것도 포함).
func loginTurnedOn(before, after []store.Domain) bool {
	old := domainLogins(before)
	return slices.ContainsFunc(after, func(d store.Domain) bool {
		prev, existed := old[d.Host]
		if !existed || d.Login == nil {
			return false
		}
		return prev == nil || slices.ContainsFunc(prev.PublicPaths, func(p string) bool { return !slices.Contains(d.Login.PublicPaths, p) })
	})
}

// syncProxyLogin은 라우트를 다시 넣는다. 공개돼 있던 도메인에 로그인을 켰는데 어느 노드의 proxy가 새 설정을 받지 못했으면
// 앱이 아직 공개돼 있으므로 오류를 돌려준다. 그 밖의 오류는 예전처럼 기록만 한다.
func (s *Server) syncProxyLogin(ctx context.Context, in *store.Instance, before, after []store.Domain) error {
	if !loginTurnedOn(before, after) {
		if err := s.Deploy.SyncProxy(ctx); err != nil {
			s.Log.Warn("proxy sync", "err", err)
		}
		return nil
	}
	errs := s.Deploy.SyncProxyNodes(ctx)
	for _, n := range s.Deploy.AppLoginNodes(ctx, in) {
		err, tried := errs[n]
		if !tried { // 라우트를 만들지 못해 이 노드에는 보내지도 않았다
			err = cmp.Or(errs[store.LocalNodeID], errors.New("the node was not reached"))
		}
		if err != nil {
			s.Log.Error("app login is not active on the proxy yet", "node", n, "instance", in.ID, "err", err)
			return fmt.Errorf("Aven login was saved, but the proxy on node %s has not applied it, so the app may still be open without a login. Aven keeps retrying in the background (%v)", n, err)
		}
	}
	return nil
}

// recordLoginChanges는 도메인 로그인 변경을 활동 기록과 감사 기록에 남긴다.
func (s *Server) recordLoginChanges(r *http.Request, p *store.Project, env *store.Environment, svc *store.Service, before, after []store.Domain) {
	old := domainLogins(before)
	for _, d := range after {
		prev := old[d.Host]
		kind, what := "", ""
		switch {
		case prev == nil && d.Login != nil:
			kind, what = "domain.login_enabled", "Aven 로그인을 켰습니다"
		case prev != nil && d.Login == nil:
			kind, what = "domain.login_disabled", "Aven 로그인을 껐습니다"
		case prev != nil && (prev.IdentityHeaders != d.Login.IdentityHeaders || !slices.Equal(prev.PublicPaths, d.Login.PublicPaths)):
			kind, what = "domain.login_updated", "Aven 로그인 설정을 바꿨습니다"
		default:
			continue
		}
		msg := fmt.Sprintf("%s (%s): %s의 %s", svc.Name, env.Name, d.Host, what)
		if d.Login != nil && len(d.Login.PublicPaths) > 0 {
			msg += " (공개 경로: " + strings.Join(d.Login.PublicPaths, ", ") + ")"
		}
		s.Events.Emit(r.Context(), p.ID, &env.ID, &svc.ID, kind, msg)
		s.audit(r, kind, d.Host, msg)
	}
}

// strictestLogin은 도메인 여러 개를 하나로 줄일 때(PR 미리보기) 쓸 로그인 설정이다. 하나라도 로그인이 필요하면 미리보기도 필요하고,
// 공개 경로는 운영 도메인에서 정한 것을 그대로 쓴다.
func strictestLogin(doms []store.Domain) *store.DomainLogin {
	for _, d := range doms {
		if d.Login != nil && d.Login.Enabled {
			return d.Login
		}
	}
	return nil
}
