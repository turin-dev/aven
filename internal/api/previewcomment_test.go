package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/store"
)

type fakeCommenter struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeCommenter) add(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }
func (f *fakeCommenter) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}
func (f *fakeCommenter) Touch(_, repo string, n int)                        { f.add("touch " + repo + "#" + itoa(n)) }
func (f *fakeCommenter) Refresh(context.Context, string)                    { f.add("refresh") }
func (f *fakeCommenter) ProjectDeleted(_ context.Context, p *store.Project) { f.add("deleted " + p.ID) }

// newCommentFixture는 newGHFixture와 같지만 소켓(GitHub API 서버)을 열지 않는다.
func newCommentFixture(t *testing.T) (*ghFixture, *fakeCommenter) {
	t.Helper()
	ctx := context.Background()
	st := testStore(t)
	f := &ghFixture{t: t, ctx: ctx, st: st, ops: &fakeEnvOps{st: st}, p: &store.Project{Name: "acme"}}
	f.mgr = &deploy.Manager{Store: st, Docker: testDocker(), Cfg: deploy.Config{DataDir: t.TempDir(), BaseDomain: "example.com"}, Dispatch: func(_, _ string) {}}
	fc := &fakeCommenter{}
	f.srv = &Server{Store: st, Deploy: f.mgr, Events: &events.Bus{Store: st}, GitHubSecret: ghSecret, AdminPassword: "password123", SessionKey: make([]byte, 32),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), envOps: f.ops, PreviewComments: fc}
	var err error
	if f.prod, err = st.CreateProject(ctx, f.p); err != nil {
		t.Fatal(err)
	}
	f.web = &store.Service{ProjectID: f.p.ID, Name: "web", SourceType: "repo"}
	if err := st.CreateService(ctx, f.web); err != nil {
		t.Fatal(err)
	}
	repo := "https://github.com/acme/app.git"
	in := &store.Instance{ServiceID: f.web.ID, EnvironmentID: f.prod.ID}
	in.RepoURL, in.Branch = &repo, "main"
	if err := st.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	return f, fc
}

func TestPreviewCommentFollowsPullRequest(t *testing.T) {
	f, fc := newCommentFixture(t)
	f.patchProject(`{"pr_environments":{"enabled":true}}`)
	if p, _ := f.st.GetProject(f.ctx, f.p.ID); p.PREnvironments.Comment {
		t.Fatal("enabling PR environments turned comments on")
	}
	if c := fc.take(); len(c) != 0 {
		t.Fatalf("comments touched while off: %v", c)
	}
	f.patchProject(`{"pr_environments":{"comment":true}}`)
	if c := fc.take(); !slices.Equal(c, []string{"refresh"}) {
		t.Fatalf("turning on: %v", c)
	}
	want := []string{"touch github.com/acme/app#12"}
	for _, step := range []struct {
		action string
		sha    byte
	}{{"opened", 'a'}, {"synchronize", 'b'}, {"closed", 'b'}} {
		if code, out := f.hook("pull_request", prPayload(step.action, 12, "feature", sha(step.sha), "acme/app", "acme/app")); code != 202 {
			t.Fatalf("%s: %d %v", step.action, code, out)
		}
		if c := fc.take(); !slices.Equal(c, want) {
			t.Fatalf("%s: %v", step.action, c)
		}
	}
	if f.envByName("pr-12") != nil {
		t.Fatal("preview not deleted")
	}

	// 대시보드에서 환경을 지워도 마지막 상태를 올린다
	f.hook("pull_request", prPayload("reopened", 12, "feature", sha('c'), "acme/app", "acme/app"))
	fc.take()
	r := httptest.NewRequest(http.MethodDelete, "/", nil)
	r.SetPathValue("eid", f.envByName("pr-12").ID)
	w := httptest.NewRecorder()
	f.srv.deleteEnvironment(w, r)
	if c := fc.take(); w.Code != 204 || !slices.Equal(c, want) {
		t.Fatalf("manual delete: %d %v", w.Code, c)
	}
	// 끄면 열린 댓글에 알린다. 관계없는 설정은 건드리지 않는다.
	f.patchProject(`{"description":"x"}`)
	if c := fc.take(); len(c) != 0 {
		t.Fatalf("unrelated change: %v", c)
	}
	f.patchProject(`{"pr_environments":{"comment":false}}`)
	if c := fc.take(); !slices.Equal(c, []string{"refresh"}) {
		t.Fatalf("turning off: %v", c)
	}
}

// 댓글 worker가 없는 서버(PreviewComments nil)에서도 PR 처리는 그대로 동작한다.
func TestPreviewWithoutCommenter(t *testing.T) {
	f, _ := newCommentFixture(t)
	f.srv.PreviewComments = nil
	f.patchProject(`{"pr_environments":{"enabled":true,"comment":true}}`)
	for _, action := range []string{"opened", "closed"} {
		if code, out := f.hook("pull_request", prPayload(action, 3, "feature", sha('a'), "acme/app", "acme/app")); code != 202 {
			t.Fatalf("%s: %d %v", action, code, out)
		}
	}
}

func TestPreviewCommentSettingPermissionAndAudit(t *testing.T) {
	f, fc := newCommentFixture(t)
	h := f.srv.Handler()
	owner, member := testUser(t, f.st, "owner@example.com", store.RoleOwner), testUser(t, f.st, "member@example.com", store.RoleMember)
	if err := f.st.SetMember(f.ctx, f.p.ID, member.ID, store.RoleMember); err != nil {
		t.Fatal(err)
	}
	patch := func(u *store.User, body string) int {
		return req(h, http.MethodPatch, "/api/projects/"+f.p.ID, body, func(r *http.Request) {
			withCookie(testSessionCookie(t, f.srv, u))(r)
			r.Header.Set("Content-Type", "application/json")
		}).Code
	}
	audits := func() int {
		list, err := f.st.ListAudit(f.ctx, 100)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, a := range list {
			if a.Kind == "project.preview_comment" && a.Target == f.p.ID && strings.Contains(a.Message, "acme") {
				n++
			}
		}
		return n
	}
	const on = `{"pr_environments":{"comment":true}}`
	if code := patch(member, on); code != 403 {
		t.Fatalf("member: %d", code)
	}
	if p, _ := f.st.GetProject(f.ctx, f.p.ID); p.PREnvironments.Comment || audits() != 0 || len(fc.take()) != 0 {
		t.Fatal("rejected request changed the setting")
	}
	if code := patch(owner, on); code != 200 || audits() != 1 {
		t.Fatalf("owner: %d, audits %d", code, audits())
	}
	if code := patch(owner, on); code != 200 || audits() != 1 {
		t.Fatalf("unchanged setting audited: %d, audits %d", code, audits())
	}
	if code := patch(owner, `{"pr_environments":{"comment":"yes"}}`); code != 400 {
		t.Fatalf("invalid value: %d", code)
	}
}
