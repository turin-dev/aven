// Package prcomment는 PR 미리보기 환경의 상태를 GitHub PR 댓글 하나로 알린다(서비스, 상태, 미리보기 주소, 로그 링크).
//
// 댓글은 프로젝트와 PR마다 하나이고 계속 같은 댓글을 고친다. Hook과 Touch는 바뀐 PR을 표시만 하고 바로 돌아온다. 모든 GitHub
// 요청은 Run의 goroutine 하나가 순서대로 보내므로 같은 댓글을 동시에 고치지 않는다. 본문은 보낼 때마다 DB에서 새로 만들고, 내용이
// 그대로면 보내지 않는다. 실패는 기록하고 간격을 늘려 다시 시도할 뿐 배포에는 영향이 없다.
package prcomment

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/ghstatus"
	"github.com/turin-dev/aven/internal/store"
)

const (
	defaultDebounce    = 4 * time.Second  // 마지막 변경 뒤 이만큼 조용하면 보낸다
	maxDebounce        = 20 * time.Second // 변경이 이어져도 이만큼 지나면 보낸다
	defaultMinInterval = 10 * time.Second // 같은 댓글을 고치는 최소 간격
	defaultWriteGap    = time.Second      // 쓰기 요청 사이의 최소 간격(GitHub 권장)
	defaultSweep       = time.Minute      // hook이 없는 변화(크래시, 도메인 변경)와 재시도, 재시작 전 변경을 줍는 간격

	transientBackoff = 30 * time.Second
	permanentBackoff = 5 * time.Minute
	maxBackoff       = time.Hour
	maxFinalFailures = 10 // 환경이 없어진 PR의 마지막 상태는 이만큼 실패하면 포기한다
)

// Key는 댓글 하나를 가리킨다.
type Key struct {
	ProjectID string
	Repo      string // environments.pr_repo
	Number    int
}

type Commenter struct {
	Store *store.Store
	// Token은 프로젝트의 GitHub 토큰이다. 프로젝트가 지워졌으면 lastUserID(지울 때 지정돼 있던 사용자)의 토큰을 돌려준다.
	Token     func(ctx context.Context, projectID, lastUserID string) string
	APIBase   string // 비면 ghstatus.DefaultAPIBase
	PublicURL string // AVEN_PUBLIC_URL. 비면 로그 열을 뺀다
	PlainHTTP bool   // AVEN_TLS=off: 도메인별 TLS 설정이 없으면 http 주소를 쓴다
	HTTP      *http.Client
	Events    *events.Bus // 있으면 고쳐야 할 실패(권한, 토큰 없음)를 활동에 한 번 남긴다
	Log       *slog.Logger
	Timeout   time.Duration // 요청당 제한 시간(기본 10초)

	mu      sync.Mutex
	wake    chan struct{}
	envs    map[string]bool // 배포 상태가 바뀐 환경(미리보기인지는 worker가 확인한다)
	pending map[Key]pendingUpdate
	resweep bool // 다음에 깨어날 때 전체를 훑는다

	// 아래는 sync가 쓴다(syncMu).
	syncMu    sync.Mutex
	lastSent  map[Key]time.Time
	lastWrite time.Time
	paused    map[string]time.Time // 요청 한도에 걸린 토큰
	clock     func() time.Time     // 테스트용
	writeGap  time.Duration        // 테스트용(0이면 defaultWriteGap)
}

type pendingUpdate struct{ first, due time.Time }

func (c *Commenter) now() time.Time {
	if c.clock != nil {
		return c.clock()
	}
	return time.Now()
}

func (c *Commenter) signal() {
	c.mu.Lock()
	if c.wake == nil {
		c.wake = make(chan struct{}, 1)
	}
	ch := c.wake
	c.mu.Unlock()
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Hook은 deploy.Manager.StatusHook에서 부른다. 배포를 막지 않도록 환경 id만 적는다.
func (c *Commenter) Hook(d store.Deployment) {
	c.mu.Lock()
	if c.envs == nil {
		c.envs = map[string]bool{}
	}
	c.envs[d.EnvironmentID] = true
	c.mu.Unlock()
	c.signal()
}

// Touch는 PR 하나의 댓글을 다시 맞추게 한다(환경 생성, 새 커밋, 환경 삭제).
func (c *Commenter) Touch(projectID, repo string, number int) {
	c.enqueue(Key{ProjectID: projectID, Repo: repo, Number: number})
	c.signal()
}

// Refresh는 설정이나 GitHub 연결이 바뀐 프로젝트의 댓글을 바로 다시 맞춘다. 실패로 미뤄 둔 댓글도 다시 시도한다.
func (c *Commenter) Refresh(ctx context.Context, projectID string) {
	if err := c.Store.RetryPreviewComments(context.WithoutCancel(ctx), projectID); err != nil {
		c.warn("preview comments", "project", projectID, "err", err)
	}
	c.requestSweep()
}

// ProjectDeleted는 지운 프로젝트의 댓글을 마지막 상태로 바꾸게 한다. p는 지우기 전에 읽은 값이다.
func (c *Commenter) ProjectDeleted(ctx context.Context, p *store.Project) {
	uid := ""
	if p.GitHubUserID != nil {
		uid = *p.GitHubUserID
	}
	if err := c.Store.ReleasePreviewComments(context.WithoutCancel(ctx), p.ID, uid); err != nil {
		c.warn("preview comments", "project", p.ID, "err", err)
	}
	c.requestSweep()
}

func (c *Commenter) requestSweep() {
	c.mu.Lock()
	c.resweep = true
	c.mu.Unlock()
	c.signal()
}

// enqueue는 key를 debounce한다: 마지막 변경 뒤 defaultDebounce, 늦어도 첫 변경 뒤 maxDebounce.
func (c *Commenter) enqueue(k Key) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == nil {
		c.pending = map[Key]pendingUpdate{}
	}
	p, ok := c.pending[k]
	if !ok {
		p.first = now
	}
	p.due = now.Add(defaultDebounce)
	if limit := p.first.Add(maxDebounce); p.due.After(limit) {
		p.due = limit
	}
	c.pending[k] = p
}

// schedule은 key를 at에 보내게 한다. 이미 기다리고 있으면 그대로 둔다.
func (c *Commenter) schedule(k Key, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == nil {
		c.pending = map[Key]pendingUpdate{}
	}
	if _, ok := c.pending[k]; !ok {
		c.pending[k] = pendingUpdate{first: at, due: at}
	}
}

// Run은 ctx가 끝날 때까지 댓글을 맞춘다. 시작할 때 전체를 한 번 훑으므로 재시작 전에 보내지 못한 변경도 올라간다.
func (c *Commenter) Run(ctx context.Context) {
	c.signal() // wake를 만든다
	sweep := time.NewTicker(defaultSweep)
	defer sweep.Stop()
	c.sweep(ctx)
	for ctx.Err() == nil {
		c.mu.Lock()
		resweep := c.resweep
		c.resweep = false
		c.mu.Unlock()
		if resweep {
			c.sweep(ctx)
		}
		c.resolveEnvs(ctx)
		next := c.runDue(ctx)
		wait := time.Hour
		if !next.IsZero() {
			wait = max(next.Sub(c.now()), 0)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-c.wake:
		case <-t.C:
		case <-sweep.C:
			c.sweep(ctx)
		}
		t.Stop()
	}
}

// resolveEnvs는 Hook이 적어 둔 환경 중 미리보기 환경을 대기 목록에 넣는다.
func (c *Commenter) resolveEnvs(ctx context.Context) {
	c.mu.Lock()
	envs := c.envs
	c.envs = nil
	c.mu.Unlock()
	for id := range envs {
		env, err := c.Store.GetEnvironment(ctx, id)
		if err != nil {
			continue // 지워진 환경은 Touch나 sweep이 처리한다
		}
		if k, ok := keyOf(env); ok {
			c.enqueue(k)
		}
	}
}

func keyOf(env *store.Environment) (Key, bool) {
	if env.Kind != store.EnvPreview || env.PRRepo == nil || env.PRNumber == nil {
		return Key{}, false
	}
	return Key{ProjectID: env.ProjectID, Repo: *env.PRRepo, Number: *env.PRNumber}, true
}

// sweep은 댓글을 켠 프로젝트의 미리보기 환경과 아직 끝나지 않은 댓글을 모두 확인하게 한다. 내용이 같으면 요청은 없다.
func (c *Commenter) sweep(ctx context.Context) {
	now := c.now()
	projects, err := c.Store.ListProjects(ctx)
	if err != nil {
		c.warn("preview comments", "err", err)
		return
	}
	for _, p := range projects {
		if !p.PREnvironments.Comment {
			continue
		}
		envs, err := c.Store.ListEnvironments(ctx, p.ID)
		if err != nil {
			c.warn("preview comments", "project", p.ID, "err", err)
			continue
		}
		for _, env := range envs {
			if k, ok := keyOf(env); ok {
				c.schedule(k, now)
			}
		}
	}
	open, err := c.Store.ListOpenPreviewComments(ctx)
	if err != nil {
		c.warn("preview comments", "err", err)
		return
	}
	for _, r := range open {
		c.schedule(Key{ProjectID: r.ProjectID, Repo: r.Repo, Number: r.PRNumber}, now)
	}
}

// runDue는 때가 된 댓글을 하나씩 맞추고 다음에 깨어날 시각을 돌려준다(없으면 zero).
func (c *Commenter) runDue(ctx context.Context) time.Time {
	for ctx.Err() == nil {
		now := c.now()
		var next time.Time
		var due *Key
		c.mu.Lock()
		for k, p := range c.pending {
			if !p.due.After(now) {
				due = &k
				delete(c.pending, k)
				break
			}
			if next.IsZero() || p.due.Before(next) {
				next = p.due
			}
		}
		c.mu.Unlock()
		if due == nil {
			return next
		}
		if again := c.sync(ctx, *due); !again.IsZero() {
			c.schedule(*due, again)
		}
	}
	return time.Time{}
}

// desired는 지금 있어야 할 댓글 내용이다.
type desired struct {
	body  string
	final bool // 환경이 없어졌거나 댓글을 껐다: 있는 댓글만 고치고 새로 만들지 않는다
}

func (c *Commenter) desired(ctx context.Context, k Key) (desired, error) {
	p, err := c.Store.GetProject(ctx, k.ProjectID)
	if errors.Is(err, store.ErrNotFound) {
		return desired{removedBody, true}, nil
	}
	if err != nil {
		return desired{}, err
	}
	if !p.PREnvironments.Comment {
		return desired{offBody, true}, nil
	}
	envs, err := c.Store.ListPreviewEnvironments(ctx, k.Repo, k.Number)
	if err != nil {
		return desired{}, err
	}
	var env *store.Environment
	for _, e := range envs {
		if e.ProjectID == p.ID {
			env = e
			break
		}
	}
	if env == nil {
		return desired{removedBody, true}, nil
	}
	svcs, err := c.Store.ListServices(ctx, p.ID)
	if err != nil {
		return desired{}, err
	}
	names := make(map[string]string, len(svcs))
	for _, sv := range svcs {
		names[sv.ID] = sv.Name
	}
	insts, err := c.Store.ListInstancesByEnv(ctx, env.ID)
	if err != nil {
		return desired{}, err
	}
	rows := make([]row, 0, len(insts))
	for _, in := range insts {
		name, ok := names[in.ServiceID]
		if !ok {
			continue
		}
		d, err := c.Store.LatestDeployment(ctx, in.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return desired{}, err
		}
		if err != nil {
			d = nil
		} else if d.Status == store.DepWaiting {
			if d.Gate, err = c.Store.GetDeployGate(ctx, d.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				return desired{}, err
			}
		}
		rows = append(rows, row{service: name, inst: in, dep: d})
	}
	return desired{body: renderActive(p.Name, env, rows, c.PublicURL, c.PlainHTTP)}, nil
}

var errNoToken = errors.New("no GitHub token for the project")

// sync는 댓글 하나를 DB 상태에 맞춘다. 돌려준 시각이 zero가 아니면 그때 다시 불러야 한다. 실패한 댓글은 retry_at 뒤의 sweep이 다시 부른다.
func (c *Commenter) sync(ctx context.Context, k Key) time.Time {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	want, err := c.desired(ctx, k)
	if err != nil {
		c.warn("preview comment", "project", k.ProjectID, "pr", k.Number, "err", err)
		return time.Time{}
	}
	rec, err := c.Store.GetPreviewComment(ctx, k.ProjectID, k.Repo, k.Number)
	if errors.Is(err, store.ErrNotFound) {
		if want.final {
			return time.Time{} // 만든 적이 없다
		}
		rec = &store.PreviewComment{ProjectID: k.ProjectID, Repo: k.Repo, PRNumber: k.Number}
	} else if err != nil {
		c.warn("preview comment", "project", k.ProjectID, "pr", k.Number, "err", err)
		return time.Time{}
	}
	hash := bodyHash(want.body)
	if want.final && (rec.Closed || (rec.CommentID == 0 && rec.CreateStartedAt == nil)) {
		if !rec.Closed {
			c.close(ctx, rec)
		}
		return time.Time{}
	}
	if rec.CommentID != 0 && rec.CreateStartedAt == nil && rec.BodyHash == hash {
		if rec.Closed != want.final || rec.Failures != 0 {
			rec.Closed, rec.Failures, rec.LastError, rec.RetryAt = want.final, 0, "", nil
			c.save(ctx, rec)
		}
		return time.Time{}
	}
	owner, repo, ok := ghstatus.OwnerRepo(k.Repo)
	if !ok {
		return time.Time{} // github.com 저장소만 지원한다(commit status와 같다)
	}
	now := c.now()
	if rec.RetryAt != nil && rec.RetryAt.After(now) {
		return time.Time{}
	}
	if at := c.lastSent[k].Add(defaultMinInterval); at.After(now) {
		return at
	}
	token := ""
	if c.Token != nil {
		token = c.Token(ctx, k.ProjectID, rec.GitHubUserID)
	}
	if token == "" {
		c.fail(ctx, rec, want.final, errNoToken)
		return time.Time{}
	}
	if until, ok := c.paused[token]; ok {
		if until.After(now) {
			return time.Time{} // sweep이 다시 확인한다
		}
		delete(c.paused, token)
	}
	if c.lastSent == nil {
		c.lastSent = map[Key]time.Time{}
	}
	for other, at := range c.lastSent {
		if now.Sub(at) > defaultMinInterval {
			delete(c.lastSent, other)
		}
	}
	c.lastSent[k] = now
	if err := c.push(ctx, rec, token, owner, repo, want); err != nil {
		if ctx.Err() == nil { // 서버가 멈추는 중이면 실패로 세지 않는다
			c.fail(ctx, rec, want.final, err)
		}
		return time.Time{}
	}
	rec.BodyHash, rec.Closed, rec.Failures, rec.LastError, rec.RetryAt = hash, want.final, 0, "", nil
	if want.final {
		c.close(ctx, rec)
	} else {
		c.save(ctx, rec)
	}
	return time.Time{}
}

// push는 있는 댓글을 고치고, 지워졌으면(또는 아직 없으면) 새로 만든다. rec의 댓글 id와 만들기 상태를 갱신한다.
func (c *Commenter) push(ctx context.Context, rec *store.PreviewComment, token, owner, repo string, want desired) error {
	deleted := false
	if rec.CommentID != 0 {
		err := c.editComment(ctx, token, owner, repo, rec.CommentID, marker(rec)+want.body)
		if err == nil {
			rec.CreateStartedAt = nil
			return nil
		}
		if !gone(err) {
			return err
		}
		if want.final && rec.CreateStartedAt == nil {
			return nil // 사람이 지운 댓글을 끝났다고 알리려고 다시 만들지는 않는다
		}
		deleted = true
	}
	if rec.CreateStartedAt != nil {
		// 지난 만들기 요청의 결과를 모른다. 만들어졌을 수 있으니 먼저 찾는다(GitHub와 시계가 어긋날 수 있어 조금 앞에서부터).
		id, err := c.findComment(ctx, token, owner, repo, rec.PRNumber, marker(rec), rec.CreateStartedAt.Add(-10*time.Minute))
		if err != nil {
			return err
		}
		if id != 0 {
			if err := c.editComment(ctx, token, owner, repo, id, marker(rec)+want.body); err != nil {
				return err
			}
			rec.CommentID, rec.CreateStartedAt = id, nil
			return nil
		}
	} else if deleted || rec.Marker == "" {
		rec.Marker = newMarker()
	}
	if want.final {
		rec.CreateStartedAt = nil
		return nil
	}
	// 요청을 보내기 전에 적어 둔다. 응답을 받기 전에 서버가 죽어도 다음에 같은 댓글을 찾는다. 적지 못하면 보내지 않는다.
	if rec.CreateStartedAt == nil {
		now := c.now()
		rec.CreateStartedAt = &now
	}
	if err := c.Store.SavePreviewComment(ctx, rec); err != nil {
		return err
	}
	id, err := c.createComment(ctx, token, owner, repo, rec.PRNumber, marker(rec)+want.body)
	if err != nil {
		if s := statusOf(err); s >= 300 && s < 500 {
			rec.CreateStartedAt = nil // GitHub가 거절했으니 만들어지지 않았다
		}
		return err
	}
	rec.CommentID, rec.CreateStartedAt = id, nil
	return nil
}

// close는 마지막 상태를 기록한다. 프로젝트가 없으면 기록도 지운다.
func (c *Commenter) close(ctx context.Context, rec *store.PreviewComment) {
	ctx = context.WithoutCancel(ctx)
	if _, err := c.Store.GetProject(ctx, rec.ProjectID); errors.Is(err, store.ErrNotFound) {
		if err := c.Store.DeletePreviewComment(ctx, rec.ProjectID, rec.Repo, rec.PRNumber); err != nil {
			c.warn("preview comment", "project", rec.ProjectID, "pr", rec.PRNumber, "err", err)
		}
		return
	}
	rec.Closed = true
	c.save(ctx, rec)
}

func (c *Commenter) save(ctx context.Context, rec *store.PreviewComment) {
	if err := c.Store.SavePreviewComment(context.WithoutCancel(ctx), rec); err != nil {
		c.warn("preview comment not saved", "project", rec.ProjectID, "pr", rec.PRNumber, "err", err)
	}
}

// fail은 실패를 기록하고 다음 시도를 미룬다. 사람이 고쳐야 할 실패는 활동에 남긴다(같은 실패가 이어지면 처음 한 번만).
func (c *Commenter) fail(ctx context.Context, rec *store.PreviewComment, final bool, err error) {
	var ae *apiError
	if errors.As(err, &ae) && ae.wait > 0 { // 요청 한도: 실패로 세지 않는다
		at := c.now().Add(ae.wait)
		rec.RetryAt = &at
		c.save(ctx, rec)
		c.warn("preview comment rate limited", "project", rec.ProjectID, "pr", rec.PRNumber, "wait", ae.wait)
		return
	}
	status := statusOf(err)
	permanent := errors.Is(err, errNoToken) || (status >= 300 && status < 500)
	repeated := rec.LastError == err.Error()
	rec.Failures++
	rec.LastError = err.Error()
	c.warn("preview comment", "project", rec.ProjectID, "pr", rec.PRNumber, "failures", rec.Failures, "err", err)
	if final && rec.Failures >= maxFinalFailures {
		c.close(ctx, rec)
		return
	}
	delay := transientBackoff
	if permanent {
		delay = permanentBackoff
	}
	for i := 1; i < rec.Failures && delay < maxBackoff; i++ {
		delay *= 2
	}
	at := c.now().Add(min(delay, maxBackoff))
	rec.RetryAt = &at
	c.save(ctx, rec)
	if permanent && !final && !repeated && c.Events != nil {
		reason := fmt.Sprintf("GitHub이 요청을 거절했습니다(HTTP %d). 토큰에 Issues 또는 Pull requests 쓰기 권한이 있는지 확인하세요", status)
		if errors.Is(err, errNoToken) {
			reason = "프로젝트에서 쓸 GitHub 토큰이 없습니다"
		}
		c.Events.Emit(ctx, rec.ProjectID, nil, nil, "environment.preview_comment_failed",
			fmt.Sprintf("PR #%d에 미리보기 댓글을 올리지 못했습니다: %s", rec.PRNumber, reason))
	}
}

func (c *Commenter) pause(token string, d time.Duration) {
	if c.paused == nil {
		c.paused = map[string]time.Time{}
	}
	now := c.now()
	for t, until := range c.paused {
		if !until.After(now) {
			delete(c.paused, t)
		}
	}
	c.paused[token] = now.Add(d)
}

// waitWriteSlot은 쓰기 요청 사이에 간격을 둔다.
func (c *Commenter) waitWriteSlot(ctx context.Context) error {
	gap := c.writeGap
	if gap == 0 {
		gap = defaultWriteGap
	}
	if d := time.Until(c.lastWrite.Add(gap)); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	c.lastWrite = time.Now()
	return nil
}

func (c *Commenter) warn(msg string, args ...any) {
	if c.Log != nil {
		c.Log.Warn(msg, args...)
	}
}

func newMarker() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// marker는 본문 맨 앞의 보이지 않는 표시다. 임의 값이라 다른 사람이 미리 같은 표시를 단 댓글을 만들어 둘 수 없다.
func marker(rec *store.PreviewComment) string {
	return "<!-- aven-preview:" + rec.Marker + " -->\n"
}

func bodyHash(body string) string {
	h := sha256.Sum256([]byte(body))
	return hex.EncodeToString(h[:])
}
