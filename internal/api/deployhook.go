package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
)

// 배포 웹훅: 서비스×환경마다 하나인 비밀 URL(POST /api/webhooks/deploy/{token})로 현재 설정을 배포한다.
// 토큰은 해시만 저장하고 만들거나 교체한 응답에서 한 번만 보여 준다. 이 URL은 로그에 남기지 않는다(redactSecretPath, proxy.SecretPathPattern).

const (
	deployHookPrefix    = "dh_"
	deployHookPerMinute = 10
	deployHookActor     = "배포 웹훅"
)

var secretPathRe = regexp.MustCompile(proxy.SecretPathPattern)

// redactSecretPath는 로그에 남길 경로에서 배포 웹훅 토큰을 가린다.
func redactSecretPath(p string) string {
	return secretPathRe.ReplaceAllString(p, proxy.SecretPathReplacement)
}

// windowLimiter는 key마다 window 동안 max번까지만 통과시킨다. key는 저장된 인스턴스 ID라서 수가 한정돼 있다.
type windowLimiter struct {
	max    int
	window time.Duration
	now    func() time.Time

	mu sync.Mutex
	m  map[string]*windowEntry
}

type windowEntry struct {
	start time.Time
	n     int
}

func newWindowLimiter(max int, window time.Duration) *windowLimiter {
	return &windowLimiter{max: max, window: window, now: time.Now, m: map[string]*windowEntry{}}
}

// take는 한 번을 쓴다. 한도를 넘었으면 다시 쓸 수 있을 때까지 남은 시간이다(0이면 통과).
func (l *windowLimiter) take(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for k, e := range l.m {
		if now.Sub(e.start) >= l.window {
			delete(l.m, k)
		}
	}
	e := l.m[key]
	if e == nil {
		e = &windowEntry{start: now}
		l.m[key] = e
	}
	if e.n >= l.max {
		return e.start.Add(l.window).Sub(now)
	}
	e.n++
	return 0
}

type deployHookView struct {
	Enabled bool `json:"enabled"`
	*store.DeployHook
	URL string `json:"url,omitempty"` // 만들거나 교체한 응답에만 있다
}

func (s *Server) getDeployHook(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadInstance(w, r)
	if !ok {
		return
	}
	h, err := s.Store.GetDeployHook(r.Context(), c.in.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, 200, deployHookView{Enabled: h != nil, DeployHook: h})
}

func (s *Server) createDeployHook(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadInstance(w, r)
	if !ok {
		return
	}
	if s.Deploy.IsSelfService(c.svc.ID) {
		writeErr(w, 409, "Aven 자신의 서비스는 배포 웹훅을 쓸 수 없습니다")
		return
	}
	token := deployHookPrefix + store.RandomSecret(43)
	h := &store.DeployHook{InstanceID: c.in.ID, CreatedBy: actorName(r)}
	if err := s.Store.CreateDeployHook(r.Context(), h, hashSecret(token)); errors.Is(err, store.ErrConflict) {
		writeErr(w, 409, "배포 웹훅이 이미 있습니다. 새 URL이 필요하면 교체하세요")
		return
	} else if err != nil {
		s.storeErr(w, err)
		return
	}
	s.recordDeployHook(r, c, "deployhook.created", "배포 웹훅을 만들었습니다")
	writeJSON(w, 201, deployHookView{Enabled: true, DeployHook: h, URL: s.deployHookURL(r, token)})
}

func (s *Server) rotateDeployHook(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadInstance(w, r)
	if !ok {
		return
	}
	token := deployHookPrefix + store.RandomSecret(43)
	if err := s.Store.RotateDeployHook(r.Context(), c.in.ID, hashSecret(token)); err != nil {
		s.storeErr(w, err)
		return
	}
	h, err := s.Store.GetDeployHook(r.Context(), c.in.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	s.recordDeployHook(r, c, "deployhook.rotated", "배포 웹훅 URL을 교체했습니다")
	writeJSON(w, 200, deployHookView{Enabled: true, DeployHook: h, URL: s.deployHookURL(r, token)})
}

func (s *Server) deleteDeployHook(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadInstance(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteDeployHook(r.Context(), c.in.ID); err != nil {
		s.storeErr(w, err)
		return
	}
	s.recordDeployHook(r, c, "deployhook.revoked", "배포 웹훅을 폐기했습니다")
	w.WriteHeader(204)
}

func (s *Server) deployHookURL(r *http.Request, token string) string {
	return s.publicBase(r) + "/api/webhooks/deploy/" + token
}

func (s *Server) recordDeployHook(r *http.Request, c *instCtx, kind, what string) {
	msg := fmt.Sprintf("%s (%s): %s", c.svc.Name, c.env.Name, what)
	s.Events.Emit(r.Context(), c.p.ID, &c.env.ID, &c.svc.ID, kind, msg)
	s.audit(r, kind, c.svc.ID, msg)
}

// runDeployHook은 비밀 URL로 온 배포 요청이다. 응답에는 배포 ID와 상태만 넣는다(변수 등 설정은 보이지 않는다).
func (s *Server) runDeployHook(w http.ResponseWriter, r *http.Request) {
	ctx := context.WithoutCancel(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	token := r.PathValue("token")
	h, err := (*store.DeployHook)(nil), error(store.ErrNotFound)
	if strings.HasPrefix(token, deployHookPrefix) {
		h, err = s.Store.GetDeployHookByHash(ctx, hashSecret(token))
	}
	if errors.Is(err, store.ErrNotFound) {
		key := limitKey(s.clientIP(r))
		if wait := s.lim().hookIP.wait(key); wait > 0 {
			tooMany(w, wait, "잘못된 웹훅 요청이 너무 많습니다")
			return
		}
		s.lim().hookIP.fail(key)
		writeErr(w, 404, "not found")
		return
	}
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if m := s.maintenance(ctx); m.Enabled && m.PauseWebhooks {
		w.Header().Set("Retry-After", "300")
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": m.Message, "maintenance": true})
		return
	}
	if wait := s.lim().hook.take(h.InstanceID); wait > 0 {
		tooMany(w, wait, "배포 웹훅 요청이 너무 많습니다")
		return
	}
	t, err := s.Deploy.Load(ctx, h.InstanceID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	record := func(kind, msg string) {
		a := &store.AuditEntry{Kind: kind, Target: t.Service.ID, Actor: deployHookActor, IP: limitKey(s.clientIP(r)),
			Message: fmt.Sprintf("%s (%s): %s", t.Service.Name, t.Env.Name, msg)}
		if err := s.Store.CreateAudit(ctx, a); err != nil {
			s.Log.Warn("audit", "err", err)
		}
	}
	reject := func(code int, msg string) {
		record("deployhook.rejected", "배포 웹훅 요청을 거부했습니다: "+msg)
		writeErr(w, code, msg)
	}
	switch {
	case s.Deploy.IsSelfService(t.Service.ID):
		reject(409, "Aven 자신의 서비스는 배포 웹훅을 쓸 수 없습니다")
		return
	case t.Instance.Status == store.InstOffline:
		// push 배포와 같다: 사람이 멈춘 서비스를 자동 요청이 다시 켜지 않는다.
		reject(409, "중지한 서비스입니다. 대시보드에서 배포해 다시 시작하세요")
		return
	}
	if err := sourceErr(t.Service, t.Instance); err != nil {
		reject(409, err.Error())
		return
	}
	d, err := s.Deploy.Enqueue(ctx, t.Instance, deploy.EnqueueOpts{Trigger: deploy.TriggerWebhook, RequestedBy: deployHookActor})
	if err != nil {
		if blockReason(err) != "error" {
			record("deployhook.rejected", "배포 웹훅 요청을 거부했습니다: "+err.Error())
		}
		s.storeErr(w, err)
		return
	}
	if err := s.Store.TouchDeployHook(ctx, h.InstanceID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Log.Warn("deploy hook", "instance", h.InstanceID, "err", err)
	}
	record("deployhook.used", d.ID+" 배포를 요청했습니다")
	s.Events.Emit(events.WithActor(ctx, deployHookActor), t.Project.ID, &t.Env.ID, &t.Service.ID, "deploy.requested",
		fmt.Sprintf("%s (%s): %s 배포를 요청했습니다 (%s)", t.Service.Name, t.Env.Name, d.ID, d.Trigger))
	writeJSON(w, 202, deployResult{ID: d.ID, Status: d.Status})
}
