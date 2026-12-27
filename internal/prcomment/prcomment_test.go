package prcomment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

// fakeGitHub는 소켓 없이 댓글 API를 흉내 내는 RoundTripper다.
type fakeGitHub struct {
	mu       sync.Mutex
	comments map[int64]string
	order    []int64
	next     int64
	reqs     []string // "METHOD path"
	tokens   []string
	// intercept가 응답이나 오류를 돌려주면 그것을 쓴다. after면 댓글을 바꾼 뒤에 부른다(응답만 잃은 경우).
	intercept func(method string) (*http.Response, error)
	after     bool
	inflight  int
	overlap   bool
}

func resp(status int, h map[string]string, body string) *http.Response {
	r := &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return r
}

func (g *fakeGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	g.inflight++
	g.overlap = g.overlap || g.inflight > 1
	g.mu.Unlock()
	time.Sleep(time.Millisecond)
	g.mu.Lock()
	defer g.mu.Unlock()
	defer func() { g.inflight-- }()
	g.reqs = append(g.reqs, r.Method+" "+r.URL.Path)
	g.tokens = append(g.tokens, r.Header.Get("Authorization"))
	if g.intercept != nil && !g.after {
		if res, err := g.intercept(r.Method); res != nil || err != nil {
			return res, err
		}
	}
	res := g.handle(r)
	if g.intercept != nil && g.after {
		if res, err := g.intercept(r.Method); res != nil || err != nil {
			return res, err
		}
	}
	return res, nil
}

func (g *fakeGitHub) handle(r *http.Request) *http.Response {
	var in struct{ Body string }
	if r.Body != nil {
		json.NewDecoder(r.Body).Decode(&in)
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/app/issues/7/comments":
		g.next++
		g.comments[g.next] = in.Body
		g.order = append(g.order, g.next)
		return resp(201, nil, fmt.Sprintf(`{"id":%d}`, g.next))
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/repos/acme/app/issues/comments/"):
		id, _ := strconv.ParseInt(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], 10, 64)
		if _, ok := g.comments[id]; !ok {
			return resp(404, nil, "{}")
		}
		g.comments[id] = in.Body
		return resp(200, nil, "{}")
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/app/issues/7/comments":
		list := []comment{}
		for _, id := range g.order {
			if b, ok := g.comments[id]; ok {
				list = append(list, comment{ID: id, Body: b})
			}
		}
		b, _ := json.Marshal(list)
		return resp(200, nil, string(b))
	}
	return resp(404, nil, "{}")
}

func (g *fakeGitHub) count(prefix string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, r := range g.reqs {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	return n
}

type fixture struct {
	t    *testing.T
	ctx  context.Context
	st   *store.Store
	gh   *fakeGitHub
	c    *Commenter
	p    *store.Project
	env  *store.Environment
	in   *store.Instance
	key  Key
	now  time.Time
	tick sync.Mutex
}

func (f *fixture) advance(d time.Duration) { f.tick.Lock(); f.now = f.now.Add(d); f.tick.Unlock() }

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fixture{t: t, ctx: ctx, st: st, gh: &fakeGitHub{comments: map[int64]string{}, next: 100}, p: &store.Project{Name: "acme"}, now: time.Now()}
	if _, err := st.CreateProject(ctx, f.p); err != nil {
		t.Fatal(err)
	}
	f.p.PREnvironments.Enabled, f.p.PREnvironments.Comment = true, true
	if err := st.UpdateProject(ctx, f.p); err != nil {
		t.Fatal(err)
	}
	f.key = Key{f.p.ID, "github.com/acme/app", 7}
	sv := &store.Service{ProjectID: f.p.ID, Name: "web", SourceType: "repo"}
	if err := st.CreateService(ctx, sv); err != nil {
		t.Fatal(err)
	}
	f.createEnv(sv.ID)
	f.c = &Commenter{Store: st, Token: func(context.Context, string, string) string { return "tok" }, PublicURL: "https://aven.example.com/",
		HTTP: &http.Client{Transport: f.gh}, Events: &events.Bus{Store: st}, writeGap: time.Nanosecond,
		clock: func() time.Time { f.tick.Lock(); defer f.tick.Unlock(); return f.now }}
	return f
}

func (f *fixture) createEnv(serviceID string) {
	f.t.Helper()
	n, repo := 7, "github.com/acme/app"
	f.env = &store.Environment{ProjectID: f.p.ID, Name: "pr-7", Kind: store.EnvPreview, PRNumber: &n, PRRepo: &repo}
	if err := f.st.CreateEnvironment(f.ctx, f.env); err != nil {
		f.t.Fatal(err)
	}
	f.in = &store.Instance{ServiceID: serviceID, EnvironmentID: f.env.ID, Variables: map[string]string{"SECRET": "hunter2"}}
	f.in.Domains = []store.Domain{{Host: "web-pr-7.example.com", Kind: "generated"}}
	if err := f.st.CreateInstance(f.ctx, f.in); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) deploy(status store.DeployStatus, errMsg string) *store.Deployment {
	f.t.Helper()
	d := &store.Deployment{ServiceID: f.in.ServiceID, EnvironmentID: f.env.ID, InstanceID: f.in.ID, Trigger: "github", Status: status,
		VarsRaw: map[string]string{"SECRET": "hunter2"}}
	if errMsg != "" {
		d.Error = &errMsg
	}
	if err := f.st.CreateDeployment(f.ctx, d); err != nil {
		f.t.Fatal(err)
	}
	return d
}

// sync는 최소 간격과 backoff를 지난 뒤 댓글을 맞춘다.
func (f *fixture) sync() {
	f.advance(2 * time.Hour)
	f.c.sync(f.ctx, f.key)
}

func (f *fixture) rec() *store.PreviewComment {
	f.t.Helper()
	r, err := f.st.GetPreviewComment(f.ctx, f.p.ID, f.key.Repo, f.key.Number)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *fixture) only() string {
	f.t.Helper()
	f.gh.mu.Lock()
	defer f.gh.mu.Unlock()
	if len(f.gh.comments) != 1 {
		f.t.Fatalf("want exactly one comment, got %v", f.gh.comments)
	}
	for _, b := range f.gh.comments {
		return b
	}
	return ""
}

func TestCommentLifecycle(t *testing.T) {
	f := newFixture(t)
	f.deploy(store.DepQueued, "")
	f.sync()
	if b := f.only(); !strings.Contains(b, "| <code>web</code> | Queued |") || !strings.Contains(b, `href="https://web-pr-7.example.com/"`) {
		t.Fatalf("first comment: %s", b)
	}
	f.sync() // 내용이 같으면 요청하지 않는다
	if n := len(f.gh.reqs); n != 1 {
		t.Fatalf("unchanged body sent: %v", f.gh.reqs)
	}

	d := f.deploy(store.DepFailed, "build error: hunter2 leaked")
	f.sync()
	b := f.only()
	if !strings.Contains(b, "**Failed**") || !strings.Contains(b, "dep="+d.ID) || !strings.Contains(b, "https://aven.example.com/?") {
		t.Fatalf("failed deployment: %s", b)
	}
	if strings.Contains(b, "hunter2") || strings.Contains(b, "build error") {
		t.Fatalf("comment leaks a variable or error text: %s", b)
	}

	// 환경 삭제 → 마지막 상태, 다시 열림 → 같은 댓글
	if err := f.st.DeleteEnvironment(f.ctx, f.env.ID); err != nil {
		t.Fatal(err)
	}
	f.sync()
	if b := f.only(); !strings.Contains(b, "was removed") || strings.Contains(b, "web-pr-7") || !f.rec().Closed {
		t.Fatalf("final state: %s", b)
	}
	f.createEnv(f.in.ServiceID)
	f.deploy(store.DepLive, "")
	f.sync()
	if b := f.only(); !strings.Contains(b, "**Ready**") || f.rec().Closed || f.gh.count("POST") != 1 {
		t.Fatalf("reopened: %s %v", b, f.gh.reqs)
	}
}

func TestDeletedCommentIsRecreatedOnce(t *testing.T) {
	f := newFixture(t)
	f.sync()
	first := f.rec()
	delete(f.gh.comments, first.CommentID)
	f.deploy(store.DepLive, "")
	f.sync()
	if b := f.only(); !strings.Contains(b, "**Ready**") || f.rec().CommentID == first.CommentID || f.rec().Marker == first.Marker {
		t.Fatalf("not recreated: %s %+v", b, f.rec())
	}
	// 마지막 상태를 알리려고 지워진 댓글을 다시 만들지는 않는다
	delete(f.gh.comments, f.rec().CommentID)
	f.st.DeleteEnvironment(f.ctx, f.env.ID)
	f.sync()
	if len(f.gh.comments) != 0 || !f.rec().Closed || f.gh.count("POST") != 2 {
		t.Fatalf("final state recreated the comment: %v %v", f.gh.comments, f.gh.reqs)
	}
}

func TestLostCreateResponseAdoptsTheComment(t *testing.T) {
	f := newFixture(t)
	f.gh.after = true
	f.gh.intercept = func(string) (*http.Response, error) { return nil, errors.New("connection reset") }
	f.sync()
	if r := f.rec(); r.CommentID != 0 || r.CreateStartedAt == nil || r.Failures != 1 {
		t.Fatalf("after lost response: %+v", r)
	}
	f.gh.intercept = nil
	// 다른 사람이 먼저 쓴 것처럼 꾸민 댓글은 표시가 달라 고르지 않는다
	f.gh.comments[1] = "<!-- aven-preview:guess -->"
	f.gh.order = append([]int64{1}, f.gh.order...)
	f.sync()
	if r := f.rec(); r.CommentID != 101 || r.CreateStartedAt != nil || r.Failures != 0 || f.gh.count("POST") != 1 {
		t.Fatalf("comment not adopted: %+v %v", r, f.gh.reqs)
	}
}

func TestAccessLossKeepsTheCommentID(t *testing.T) {
	f := newFixture(t)
	f.sync()
	id := f.rec().CommentID
	f.gh.intercept = func(string) (*http.Response, error) { return resp(404, nil, "{}"), nil }
	f.deploy(store.DepLive, "")
	f.sync()
	if r := f.rec(); r.CommentID != id || r.CreateStartedAt != nil || r.Failures != 1 {
		t.Fatalf("after 404 on both requests: %+v", r)
	}
	f.gh.intercept = nil
	f.sync()
	if b := f.only(); !strings.Contains(b, "**Ready**") || f.rec().CommentID != id {
		t.Fatalf("comment not resumed: %s", b)
	}
}

func TestPermissionFailureBacksOffAndReportsOnce(t *testing.T) {
	f := newFixture(t)
	f.gh.intercept = func(string) (*http.Response, error) {
		return resp(403, nil, `{"message":"Resource not accessible by personal access token"}`), nil
	}
	f.sync()
	f.advance(time.Minute)
	f.c.sync(f.ctx, f.key) // backoff 중
	if n := len(f.gh.reqs); n != 1 {
		t.Fatalf("retried during backoff: %v", f.gh.reqs)
	}
	f.sync()
	evs, _ := f.st.ListEvents(f.ctx, f.p.ID, "", 50)
	n := 0
	for _, e := range evs {
		if e.Kind == "environment.preview_comment_failed" {
			n++
		}
	}
	if len(f.gh.reqs) != 2 || n != 1 || f.rec().Failures != 2 {
		t.Fatalf("requests %v, events %d, %+v", f.gh.reqs, n, f.rec())
	}
	// 설정을 다시 저장하면 바로 다시 시도한다
	f.gh.intercept = nil
	f.c.Refresh(f.ctx, f.p.ID)
	f.advance(time.Minute)
	f.c.sync(f.ctx, f.key)
	f.only()
}

func TestRateLimitPausesTheToken(t *testing.T) {
	f := newFixture(t)
	f.gh.intercept = func(string) (*http.Response, error) {
		return resp(403, map[string]string{"Retry-After": "600"}, ""), nil
	}
	f.sync()
	if r := f.rec(); r.Failures != 0 || r.RetryAt == nil {
		t.Fatalf("rate limit counted as a failure: %+v", r)
	}
	f.gh.intercept = nil
	f.st.RetryPreviewComments(f.ctx, f.p.ID) // 다시 저장해도 한도는 지킨다
	f.advance(5 * time.Minute)
	f.c.sync(f.ctx, f.key)
	if n := len(f.gh.reqs); n != 1 {
		t.Fatalf("request sent while rate limited: %v", f.gh.reqs)
	}
	f.advance(6 * time.Minute)
	f.c.sync(f.ctx, f.key)
	f.only()
}

func TestRateWait(t *testing.T) {
	now := time.Unix(1000, 0)
	h := func(kv ...string) http.Header {
		out := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			out.Set(kv[i], kv[i+1])
		}
		return out
	}
	for i, tc := range []struct {
		status int
		h      http.Header
		body   string
		want   time.Duration
	}{
		{200, h("X-RateLimit-Remaining", "10"), "", 0},
		{200, h("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1060"), "", 61 * time.Second},
		{200, h("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "900"), "", 0},
		{403, h(), "Resource not accessible", 0},
		{403, h(), "You have exceeded a secondary rate limit", time.Minute},
		{403, h("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1060"), "", 61 * time.Second},
		{429, h("Retry-After", "30"), "", 30 * time.Second},
		{429, h("Retry-After", "999999"), "", maxRateWait},
		{500, h(), "", 0},
	} {
		if got := rateWait(tc.status, tc.h, []byte(tc.body), now); got != tc.want {
			t.Errorf("case %d: %s, want %s", i, got, tc.want)
		}
	}
}

func TestSettingOff(t *testing.T) {
	f := newFixture(t)
	f.p.PREnvironments.Comment = false
	f.st.UpdateProject(f.ctx, f.p)
	f.sync()
	if len(f.gh.reqs) != 0 {
		t.Fatalf("comment sent while off: %v", f.gh.reqs)
	}
	f.p.PREnvironments.Comment = true
	f.st.UpdateProject(f.ctx, f.p)
	f.sync()
	f.p.PREnvironments.Comment = false
	f.st.UpdateProject(f.ctx, f.p)
	f.sync()
	if b := f.only(); !strings.Contains(b, "no longer updates") || !f.rec().Closed {
		t.Fatalf("off note: %s", b)
	}
	n := len(f.gh.reqs)
	f.deploy(store.DepLive, "")
	f.sync()
	if len(f.gh.reqs) != n {
		t.Fatalf("comment updated while off: %v", f.gh.reqs)
	}
}

func TestProjectDeletedUsesLastUser(t *testing.T) {
	f := newFixture(t)
	f.sync()
	var gotUser string
	f.c.Token = func(_ context.Context, _, last string) string { gotUser = last; return "tok" }
	uid := "usr_1"
	f.p.GitHubUserID = &uid
	if err := f.st.DeleteProject(f.ctx, f.p.ID); err != nil {
		t.Fatal(err)
	}
	f.c.ProjectDeleted(f.ctx, f.p)
	f.sync()
	if b := f.only(); !strings.Contains(b, "was removed") || gotUser != uid {
		t.Fatalf("project deleted: %s user=%q", b, gotUser)
	}
	if _, err := f.st.GetPreviewComment(f.ctx, f.p.ID, f.key.Repo, 7); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("record kept: %v", err)
	}
}

func TestFinalStateGivesUp(t *testing.T) {
	f := newFixture(t)
	f.sync()
	f.c.Token = nil
	f.st.DeleteEnvironment(f.ctx, f.env.ID)
	for i := 0; i < maxFinalFailures; i++ {
		if f.rec().Closed {
			t.Fatalf("gave up after %d failures", i)
		}
		f.sync()
	}
	if !f.rec().Closed {
		t.Fatalf("still retrying: %+v", f.rec())
	}
}

func TestDebounceAndMinInterval(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < 10; i++ { // 변경이 이어져도 maxDebounce는 넘기지 않는다
		f.c.Touch(f.key.ProjectID, f.key.Repo, f.key.Number)
		if i == 0 {
			if next := f.c.runDue(f.ctx); next.Sub(f.now) != defaultDebounce || len(f.gh.reqs) != 0 {
				t.Fatalf("sent before the debounce: %v %v", next.Sub(f.now), f.gh.reqs)
			}
		}
		f.advance(3 * time.Second)
		f.c.runDue(f.ctx)
	}
	if n := f.gh.count("POST"); n != 1 {
		t.Fatalf("creates: %d", n)
	}
	f.advance(time.Hour)
	f.c.runDue(f.ctx)
	f.deploy(store.DepQueued, "")
	f.c.sync(f.ctx, f.key)
	f.deploy(store.DepLive, "")
	if again := f.c.sync(f.ctx, f.key); again.Sub(f.now) != defaultMinInterval {
		t.Fatalf("second edit not delayed: %v", again.Sub(f.now))
	}
}

func TestRunSerialisesConcurrentUpdates(t *testing.T) {
	f := newFixture(t)
	f.deploy(store.DepLive, "")
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { f.c.Run(ctx); close(done) }()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Go(func() {
			f.c.Hook(store.Deployment{EnvironmentID: f.env.ID})
			f.c.Touch(f.key.ProjectID, f.key.Repo, f.key.Number)
			f.advance(5 * time.Second)
			f.c.sync(ctx, f.key)
		})
	}
	wg.Wait()
	deadline := time.Now().Add(5 * time.Second)
	for f.gh.count("POST") == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	f.only()
	if f.gh.count("POST") != 1 || f.gh.overlap {
		t.Fatalf("requests %v overlap %v", f.gh.reqs, f.gh.overlap)
	}
}

// Protection can be turned on for a preview environment too. Waiting for a person is not waiting for CI.
func TestCommentSaysWhatADeploymentWaitsFor(t *testing.T) {
	f := newFixture(t)
	d := f.deploy(store.DepWaiting, "")
	for _, tc := range []struct {
		g    store.DeployGate
		want string
	}{
		{store.DeployGate{CI: store.GatePending, Approval: store.GatePending}, "Waiting for CI"},
		{store.DeployGate{CI: store.GatePassed, Approval: store.GatePending}, "Waiting for approval"},
		{store.DeployGate{Approval: store.GateApproved}, "Waiting for a deploy freeze to end"},
	} {
		tc.g.DeploymentID = d.ID
		if err := f.st.SaveDeployGate(f.ctx, &tc.g); err != nil {
			t.Fatal(err)
		}
		f.sync()
		if b := f.only(); !strings.Contains(b, "| "+tc.want+" |") {
			t.Errorf("want %q in\n%s", tc.want, b)
		}
	}
	f.deploy(store.DepSkipped, "deploys are blocked: internal reason")
	f.sync()
	if b := f.only(); strings.Contains(b, "CI failed") || strings.Contains(b, "internal reason") || !strings.Contains(b, "| Not deployed |") {
		t.Errorf("skipped for another reason:\n%s", b)
	}
}
