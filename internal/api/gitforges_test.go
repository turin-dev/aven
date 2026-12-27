package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

// forgeFixture는 소켓을 열지 않는 서버다(핸들러를 직접 부른다).
type forgeFixture struct {
	t      *testing.T
	ctx    context.Context
	st     *store.Store
	srv    *Server
	h      http.Handler
	logs   *bytes.Buffer
	p      *store.Project
	env    *store.Environment
	owner  string
	mu     sync.Mutex
	queued []string
}

func newForgeFixture(t *testing.T) *forgeFixture {
	t.Helper()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &forgeFixture{t: t, ctx: context.Background(), st: st, logs: &bytes.Buffer{}, p: &store.Project{Name: "forge"}}
	mgr := &deploy.Manager{Store: st, Docker: testDocker(), Cfg: deploy.Config{DataDir: t.TempDir()},
		Dispatch: func(_, dep string) { f.mu.Lock(); f.queued = append(f.queued, dep); f.mu.Unlock() }}
	f.srv = &Server{Store: st, Deploy: mgr, Events: &events.Bus{Store: st}, PublicURL: "https://aven.example.com/",
		SessionKey: []byte("0123456789abcdef0123456789abcdef"), Log: slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	if f.env, err = st.CreateProject(f.ctx, f.p); err != nil {
		t.Fatal(err)
	}
	f.h = f.srv.Handler()
	f.owner = testSessionCookie(t, f.srv, testUser(t, st, "owner@example.com", store.RoleOwner))
	return f
}

func (f *forgeFixture) service(pid, eid, name, repo string, set func(*store.Instance)) *store.Instance {
	f.t.Helper()
	sv := &store.Service{ProjectID: pid, Name: name, SourceType: "repo"}
	if err := f.st.CreateService(f.ctx, sv); err != nil {
		f.t.Fatal(err)
	}
	in := &store.Instance{ServiceID: sv.ID, EnvironmentID: eid}
	in.RepoURL, in.Branch, in.AutoDeploy = &repo, "main", true
	if set != nil {
		set(in)
	}
	if err := f.st.CreateInstance(f.ctx, in); err != nil {
		f.t.Fatal(err)
	}
	return in
}

type forgeConn struct {
	ID         string `json:"id"`
	BaseURL    string `json:"base_url"`
	WebhookURL string `json:"webhook_url"`
	Secret     string `json:"secret"`
	Last       string `json:"last_delivery"`
	provider   string
}

func (f *forgeFixture) connect(provider, base, sshHost string) forgeConn {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"provider": provider, "base_url": base, "ssh_host": sshHost})
	w := req(f.h, "POST", "/api/projects/"+f.p.ID+"/git-connections", string(body), withCookie(f.owner))
	if w.Code != 201 {
		f.t.Fatalf("connect: %d %s", w.Code, w.Body)
	}
	c := decodeBody[forgeConn](f.t, w)
	c.provider = provider
	return c
}

func (f *forgeFixture) last(c forgeConn) string {
	got, err := f.st.GetGitConnection(f.ctx, c.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return got.LastDelivery
}

type forgeReply struct {
	Result      string          `json:"result"`
	Deployments []deployResult  `json:"deployments"`
	Blocked     []blockedDeploy `json:"blocked"`
	Released    []string        `json:"released"`
	Skipped     json.RawMessage `json:"skipped"`
}

func (f *forgeFixture) send(c forgeConn, event string, payload any, headers ...string) (int, forgeReply) {
	f.t.Helper()
	body, _ := json.Marshal(payload)
	r := httptest.NewRequest("POST", "/api/webhooks/git/"+c.ID, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if c.provider == store.GitProviderGitLab {
		r.Header.Set("X-Gitlab-Token", c.Secret)
	} else {
		mac := hmac.New(sha256.New, []byte(c.Secret))
		mac.Write(body)
		name := map[string]string{store.GitProviderGitea: "Gitea", store.GitProviderForgejo: "Forgejo"}[c.provider]
		r.Header.Set("X-"+name+"-Signature", hex.EncodeToString(mac.Sum(nil)))
		r.Header.Set("X-"+name+"-Event", event)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	var out forgeReply
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func gitlabPush(repo, branch, before, after string, files ...string) map[string]any {
	return map[string]any{"object_kind": "push", "ref": "refs/heads/" + branch, "before": before, "after": after, "total_commits_count": 1,
		"project": map[string]any{"path_with_namespace": repo, "git_ssh_url": "git@git.example.com:" + repo + ".git"},
		"commits": []any{map[string]any{"id": after, "message": "fix: x\nbody", "author": map[string]any{"name": "Kim"}, "modified": files}}}
}

func giteaPush(repo, branch, before, after string, files ...string) map[string]any {
	return map[string]any{"ref": "refs/heads/" + branch, "before": before, "after": after, "total_commits": 1,
		"repository": map[string]any{"full_name": repo, "ssh_url": "ssh://git@git.example.com:2222/" + repo + ".git", "clone_url": "http://internal:3000/" + repo + ".git"},
		"commits":    []any{map[string]any{"id": after, "message": "m", "author": map[string]any{"name": "Lee"}, "modified": files}}}
}

func TestNormalizeForgeBase(t *testing.T) {
	for in, want := range map[string]string{
		"https://GitLab.com/":                    "https://gitlab.com",
		"https://git.example.com:443":            "https://git.example.com",
		"http://git.example.com:80/":             "http://git.example.com",
		"https://git.example.com:8443/Gitea/":    "https://git.example.com:8443/Gitea",
		" https://git.example.com/a/../forge// ": "https://git.example.com/forge",
		"http://[FD00::1]:3000":                  "http://[fd00::1]:3000",
		"https://user:pw@git.example.com":        "",
		"https://git.example.com?x=1":            "",
		"ssh://git.example.com":                  "",
		"git.example.com":                        "",
		"https://github.com":                     "",
		"":                                       "",
	} {
		got, err := normalizeForgeBase(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v; want %q", in, got, err, want)
		}
	}
	for in, want := range map[string]string{"": "", "SSH.example.com": "ssh.example.com", "ssh.example.com:22": "ssh.example.com", "ssh.example.com:2222": "ssh.example.com:2222"} {
		if got, err := normalizeSSHHost(in); err != nil || got != want {
			t.Errorf("ssh host %q: %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"git@ssh.example.com", "-oProxyCommand=x", "a b", "host/path", "host:port"} {
		if _, err := normalizeSSHHost(bad); err == nil {
			t.Errorf("ssh host %q accepted", bad)
		}
	}
}

func TestForgeRepoMatching(t *testing.T) {
	c := &store.GitConnection{BaseURL: "https://git.example.com:8443/forge", SSHHost: "ssh.example.com:2222"}
	keys := forgeRepoKeys(c, "Group/Sub/App", "ssh://git@git.example.com:2200/Group/Sub/App.git")
	for repo, want := range map[string]bool{
		"https://git.example.com:8443/forge/group/sub/app.git":         true,
		"https://user:token@git.example.com:8443/forge/Group/Sub/App/": true,
		"ssh://git@git.example.com:2200/group/sub/app.git":             true,
		"ssh://forgejo@ssh.example.com:2222/group/sub/app":             true,
		"https://git.example.com/forge/group/sub/app":                  false, // 다른 포트는 다른 서버일 수 있다
		"https://git.example.com:8443/group/sub/app":                   false, // 하위 경로가 없다
		"https://git.example.com:8443/forge/group/sub/app2":            false,
		"https://github.com/group/sub/app":                             false,
		"":                                                             false,
	} {
		if got := keys[forgeRepoKey(repo)]; got != want {
			t.Errorf("%q: %v, want %v", repo, got, want)
		}
	}
	// 기본 포트를 적은 SSH URL과 scp 꼴은 같은 저장소다.
	if a, b := forgeRepoKey("ssh://git@gitlab.com:22/a/b.git"), forgeRepoKey("git@gitlab.com:A/b"); a != b || a != NormalizeRepo("https://gitlab.com/a/b") {
		t.Errorf("%q != %q", a, b)
	}
	// payload의 SSH 주소가 다른 서버를 가리키거나 경로가 다르면 쓰지 않는다.
	plain := &store.GitConnection{BaseURL: "https://git.example.com"}
	for _, evil := range []string{"git@github.com:acme/app.git", "git@git.example.com:other/app.git", "::bad"} {
		if k := forgeRepoKeys(plain, "acme/app", evil); len(k) != 1 || !k["git.example.com/acme/app"] {
			t.Errorf("%s: keys %v", evil, k)
		}
	}
	for _, bad := range []string{"", "app", "../acme/app", "acme/../../x/y", "/"} {
		if k := forgeRepoKeys(plain, bad, ""); len(k) != 0 {
			t.Errorf("full name %q: %v", bad, k)
		}
	}
}

func TestForgePushPinsCommitPerProvider(t *testing.T) {
	for _, provider := range []string{store.GitProviderGitLab, store.GitProviderGitea, store.GitProviderForgejo} {
		t.Run(provider, func(t *testing.T) {
			f := newForgeFixture(t)
			in := f.service(f.p.ID, f.env.ID, "web", "https://git.example.com:8443/forge/acme/app.git", nil)
			f.service(f.p.ID, f.env.ID, "dev", "https://git.example.com:8443/forge/acme/app", func(in *store.Instance) { in.Branch = "dev" })
			f.service(f.p.ID, f.env.ID, "manual", "https://git.example.com:8443/forge/acme/app", func(in *store.Instance) { in.AutoDeploy = false })
			f.service(f.p.ID, f.env.ID, "stopped", "https://git.example.com:8443/forge/acme/app", func(in *store.Instance) { in.Status = store.InstOffline })
			other := &store.Project{Name: "other"}
			oenv, err := f.st.CreateProject(f.ctx, other)
			if err != nil {
				t.Fatal(err)
			}
			f.service(other.ID, oenv.ID, "web", "https://git.example.com:8443/forge/acme/app", nil) // 다른 프로젝트
			c := f.connect(provider, "https://git.example.com:8443/forge/", "")
			if c.BaseURL != "https://git.example.com:8443/forge" || c.WebhookURL != "https://aven.example.com/api/webhooks/git/"+c.ID || len(c.Secret) < 40 {
				t.Fatalf("connection: %+v", c)
			}
			mk := giteaPush
			if provider == store.GitProviderGitLab {
				mk = gitlabPush
			}
			code, out := f.send(c, "push", mk("Acme/App", "main", sha('a'), sha('b'), "main.go"))
			if code != 202 || out.Result != deliveryDeployed || len(out.Deployments) != 1 || len(f.queued) != 1 {
				t.Fatalf("push: %d %+v queued=%v", code, out, f.queued)
			}
			d, err := f.st.GetDeployment(f.ctx, out.Deployments[0].ID)
			if err != nil || d.InstanceID != in.ID || d.Trigger != provider || d.CommitSHA == nil || *d.CommitSHA != sha('b') || *d.Branch != "main" || len(d.ChangedFiles) != 1 {
				t.Fatalf("deployment: %+v %v", d, err)
			}
		})
	}
}

func TestForgeWebhookRejectsBadCredentials(t *testing.T) {
	f := newForgeFixture(t)
	f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", nil)
	for _, provider := range []string{store.GitProviderGitLab, store.GitProviderGitea, store.GitProviderForgejo} {
		c := f.connect(provider, "https://git.example.com", "")
		push := gitlabPush
		if provider != store.GitProviderGitLab {
			push = giteaPush
		}
		bad := c
		bad.Secret = "wrong"
		if code, _ := f.send(bad, "push", push("acme/app", "main", sha('a'), sha('b'))); code != 401 {
			t.Errorf("%s wrong secret: %d", provider, code)
		}
		if got := f.last(c); got != deliveryBadSecret {
			t.Errorf("%s last delivery %q", provider, got)
		}
		w := req(f.h, "POST", "/api/webhooks/git/"+c.ID, `{"object_kind":"push"}`, nil)
		if w.Code != 401 {
			t.Errorf("%s without a signature: %d", provider, w.Code)
		}
		// 교체하면 이전 비밀은 바로 거부된다.
		rot := req(f.h, "POST", "/api/projects/"+f.p.ID+"/git-connections/"+c.ID+"/rotate", "", withCookie(f.owner))
		fresh := decodeBody[forgeConn](t, rot)
		if rot.Code != 200 || fresh.Secret == "" || fresh.Secret == c.Secret {
			t.Fatalf("rotate: %d %+v", rot.Code, fresh)
		}
		if code, _ := f.send(c, "push", push("acme/app", "main", sha('a'), sha('b'))); code != 401 {
			t.Errorf("%s old secret after rotation: %d", provider, code)
		}
		if verifyForge(provider, "", http.Header{"X-Gitlab-Token": {""}}, nil) {
			t.Errorf("%s: empty secret accepted", provider)
		}
	}
	if len(f.queued) != 0 {
		t.Errorf("deployed: %v", f.queued)
	}
	if w := req(f.h, "POST", "/api/webhooks/git/gcn_missing", "{}", nil); w.Code != 404 {
		t.Errorf("unknown connection: %d", w.Code)
	}
	if strings.Contains(f.logs.String(), "wrong") {
		t.Error("submitted secret was logged")
	}
}

func TestForgeBadSignatureLockDoesNotBlockValidRequests(t *testing.T) {
	f := newForgeFixture(t)
	f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", nil)
	c := f.connect(store.GitProviderGitLab, "https://git.example.com", "")
	bad, last := c, 0
	bad.Secret = "x"
	for range 21 {
		last, _ = f.send(bad, "push", gitlabPush("acme/app", "main", sha('a'), sha('b')))
	}
	if last != 429 {
		t.Errorf("after repeated failures: %d", last)
	}
	if code, out := f.send(c, "push", gitlabPush("acme/app", "main", sha('a'), sha('b'))); code != 202 || len(out.Deployments) != 1 {
		t.Errorf("valid request: %d %+v", code, out)
	}
}

func TestForgePushIgnoredAndInvalid(t *testing.T) {
	f := newForgeFixture(t)
	f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", nil)
	gl, gt := f.connect(store.GitProviderGitLab, "https://git.example.com", ""), f.connect(store.GitProviderGitea, "https://git.example.com", "")
	zero := strings.Repeat("0", 40)
	tag := gitlabPush("acme/app", "main", zero, sha('b'))
	tag["object_kind"], tag["ref"] = "tag_push", "refs/tags/v1"
	giteaTag := giteaPush("acme/app", "main", zero, sha('b'))
	giteaTag["ref"] = "refs/tags/v1"
	missing := gitlabPush("acme/app", "main", sha('a'), "")
	for name, tc := range map[string]struct {
		c       forgeConn
		event   string
		payload map[string]any
		code    int
		result  string
	}{
		"gitlab delete":   {gl, "", gitlabPush("acme/app", "main", sha('a'), zero), 202, deliveryIgnored},
		"gitea delete":    {gt, "push", giteaPush("acme/app", "main", sha('a'), zero), 202, deliveryIgnored},
		"gitlab tag":      {gl, "", tag, 202, deliveryIgnored},
		"gitea tag":       {gt, "push", giteaTag, 202, deliveryIgnored},
		"gitea issue":     {gt, "issues", map[string]any{"action": "opened"}, 202, deliveryIgnored},
		"gitea test":      {gt, "push", giteaPush("acme/app", "main", sha('b'), sha('b')), 202, deliveryTest},
		"other repo":      {gl, "", gitlabPush("acme/nope", "main", sha('a'), sha('b')), 202, deliveryNoMatch},
		"other branch":    {gl, "", gitlabPush("acme/app", "nope", sha('a'), sha('b')), 202, deliveryNoMatch},
		"no commit":       {gl, "", missing, 400, deliveryInvalid},
		"abbreviated sha": {gl, "", gitlabPush("acme/app", "main", sha('a'), "abc1234"), 400, deliveryInvalid},
		"option as sha":   {gt, "push", giteaPush("acme/app", "main", sha('a'), "--upload-pack=x"), 400, deliveryInvalid},
	} {
		code, out := f.send(tc.c, tc.event, tc.payload)
		if code != tc.code || len(out.Deployments) != 0 || f.last(tc.c) != tc.result {
			t.Errorf("%s: %d %+v last=%s", name, code, out, f.last(tc.c))
		}
	}
	if code, _ := f.send(gt, "push", giteaPush("acme/app", "main", sha('a'), sha('b')), "Content-Type", "application/x-www-form-urlencoded"); code != 415 {
		t.Errorf("form body: %d", code)
	}
	if len(f.queued) != 0 {
		t.Errorf("deployed: %v", f.queued)
	}
}

func TestForgePushWatchPaths(t *testing.T) {
	f := newForgeFixture(t)
	f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", func(in *store.Instance) { in.WatchPaths = []string{"/web/**"} })
	c := f.connect(store.GitProviderGitLab, "https://git.example.com", "")
	status := func(p map[string]any) store.DeployStatus {
		t.Helper()
		code, out := f.send(c, "", p)
		if code != 202 || len(out.Deployments) != 1 {
			t.Fatalf("%d %+v", code, out)
		}
		return out.Deployments[0].Status
	}
	if st := status(gitlabPush("acme/app", "main", sha('a'), sha('b'), "docs/x.md")); st != store.DepSkipped || f.last(c) != deliverySkipped {
		t.Errorf("unrelated files: %s", st)
	}
	if st := status(gitlabPush("acme/app", "main", sha('b'), sha('c'), "web/x.ts")); st != store.DepQueued {
		t.Errorf("matching files: %s", st)
	}
	// 변경 파일을 알 수 없으면 건너뛰지 않는다: commits 없음, 잘린 commits, 전체 수 없음.
	none := gitlabPush("acme/app", "main", sha('c'), sha('d'))
	none["commits"], none["total_commits_count"] = []any{}, 0
	cut := gitlabPush("acme/app", "main", sha('d'), sha('e'), "docs/x.md")
	cut["total_commits_count"] = 40
	absent := gitlabPush("acme/app", "main", sha('e'), sha('f'), "docs/x.md")
	delete(absent, "total_commits_count")
	nocommits := gitlabPush("acme/app", "main", sha('f'), sha('1'))
	delete(nocommits, "commits")
	for name, p := range map[string]map[string]any{"empty": none, "truncated": cut, "no total": absent, "no commits": nocommits} {
		if st := status(p); st != store.DepQueued {
			t.Errorf("%s: %s", name, st)
		}
	}
	deps, _ := f.st.ListDeployments(f.ctx, firstInstance(t, f).ID, 1)
	if deps[0].ChangedFiles != nil {
		t.Errorf("unknown change list must stay nil (config watchPatterns): %v", deps[0].ChangedFiles)
	}
}

func firstInstance(t *testing.T, f *forgeFixture) *store.Instance {
	t.Helper()
	insts, err := f.st.ListInstancesByEnv(f.ctx, f.env.ID)
	if err != nil || len(insts) == 0 {
		t.Fatal(err)
	}
	return insts[0]
}

func TestForgeDuplicateDeliveries(t *testing.T) {
	f := newForgeFixture(t)
	f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", nil)
	gl, gt := f.connect(store.GitProviderGitLab, "https://git.example.com", ""), f.connect(store.GitProviderGitea, "https://git.example.com", "")
	p := gitlabPush("acme/app", "main", sha('a'), sha('b'))
	want := func(name string, c forgeConn, payload any, result string, h ...string) {
		t.Helper()
		if _, out := f.send(c, "push", payload, h...); out.Result != result {
			t.Errorf("%s: %+v, want %s", name, out, result)
		}
	}
	want("first", gl, p, deliveryDeployed, "X-Gitlab-Event-UUID", "u1")
	want("retry", gl, p, deliveryDuplicate, "X-Gitlab-Event-UUID", "u1")
	want("same content pushed again", gl, p, deliveryDeployed, "X-Gitlab-Event-UUID", "u2")
	want("idempotency key", gl, p, deliveryDeployed, "Idempotency-Key", "k1")
	want("idempotency key retry", gl, p, deliveryDuplicate, "Idempotency-Key", "k1", "X-Gitlab-Event-UUID", "u9")
	g := giteaPush("acme/app", "main", sha('a'), sha('b'))
	want("gitea", gt, g, deliveryDeployed, "X-Gitea-Delivery", "d1")
	want("gitea replay with another unsigned header", gt, g, deliveryDuplicate, "X-Gitea-Delivery", "d2")
	want("gitea next push", gt, giteaPush("acme/app", "main", sha('b'), sha('c')), deliveryDeployed)

	// 동시에 온 같은 전달은 하나만 배포한다.
	var wg sync.WaitGroup
	before := len(f.queued)
	for range 8 {
		wg.Go(func() { f.send(gt, "push", giteaPush("acme/app", "main", sha('c'), sha('d'))) })
	}
	wg.Wait()
	if n := len(f.queued) - before; n != 1 {
		t.Errorf("concurrent duplicates deployed %d times", n)
	}
}

func TestForgeMaintenancePolicyAndHold(t *testing.T) {
	f := newForgeFixture(t)
	in := f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", nil)
	c := f.connect(store.GitProviderGitea, "https://git.example.com", "")
	p := giteaPush("acme/app", "main", sha('a'), sha('b'))
	set := func(m maintenanceState) {
		t.Helper()
		if err := f.srv.saveOwnerSetting(f.ctx, settingMaintenance, m); err != nil {
			t.Fatal(err)
		}
	}
	set(maintenanceState{Enabled: true, PauseWebhooks: true})
	if code, out := f.send(c, "push", p); code != 202 || string(out.Skipped) != `"maintenance"` || f.last(c) != deliveryMaintenance {
		t.Fatalf("paused: %d %+v", code, out)
	}
	set(maintenanceState{})

	pol, err := f.st.AccessControlSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	pol.RestrictDeploymentSources, pol.ApprovedGitHubOrgs = true, []string{"acme"}
	if err := f.st.SetAccessControlSettings(f.ctx, pol); err != nil {
		t.Fatal(err)
	}
	if _, out := f.send(c, "push", p); out.Result != deliveryBlocked || len(out.Blocked) != 1 || out.Blocked[0].Reason != "source_policy" {
		t.Fatalf("source policy: %+v", out)
	}
	pol.RestrictDeploymentSources = false
	if err := f.st.SetAccessControlSettings(f.ctx, pol); err != nil {
		t.Fatal(err)
	}

	for _, scope := range []string{store.HoldDeploy, store.HoldService} {
		if err := f.st.SetOwnerHold(f.ctx, &store.OwnerHold{Scope: scope, TargetID: in.ServiceID}); err != nil {
			t.Fatal(err)
		}
		if _, out := f.send(c, "push", p); out.Result != deliveryBlocked || out.Blocked[0].Reason != "suspended" {
			t.Fatalf("%s: %+v", scope, out)
		}
		f.st.DeleteOwnerHold(f.ctx, scope, in.ServiceID)
	}
	if len(f.queued) != 0 {
		t.Fatalf("deployed: %v", f.queued)
	}
	// 막힌 전달은 처리한 것으로 치지 않으므로 풀린 뒤 다시 보내면 배포된다.
	if _, out := f.send(c, "push", p); out.Result != deliveryDeployed {
		t.Fatalf("redelivery after the block: %+v", out)
	}
}

// CI 결과는 CI를 기다리는 배포에만 적용되고, 통과한 뒤에도 승인은 따로 기다린다.
func TestForgeCIWithApproval(t *testing.T) {
	f := newForgeFixture(t)
	if err := f.st.SetEnvironmentProtection(f.ctx, &store.EnvironmentProtection{EnvironmentID: f.env.ID, RequireApproval: true, Timezone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	f.service(f.p.ID, f.env.ID, "ci", "https://git.example.com/acme/ci", func(in *store.Instance) { in.WaitForCI = true })
	f.service(f.p.ID, f.env.ID, "plain", "https://git.example.com/acme/plain", nil)
	gl := f.connect(store.GitProviderGitLab, "https://git.example.com", "")
	push := func(repo string) *store.Deployment {
		t.Helper()
		_, out := f.send(gl, "push", gitlabPush(repo, "main", sha('a'), sha('b')))
		if len(out.Deployments) != 1 || out.Deployments[0].Status != store.DepWaiting {
			t.Fatalf("%s: %+v", repo, out)
		}
		d, err := f.st.GetDeployment(f.ctx, out.Deployments[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	pipeline := func(repo, status string) {
		f.send(gl, "", map[string]any{"object_kind": "pipeline", "object_attributes": map[string]any{"id": 1, "sha": sha('b'), "status": status}, "project": map[string]any{"path_with_namespace": repo}})
	}
	d := push("acme/plain")
	pipeline("acme/plain", "failed")
	if got, _ := f.st.GetDeployment(f.ctx, d.ID); got.Status != store.DepWaiting {
		t.Errorf("a pipeline skipped a deployment that only waits for approval: %s", got.Status)
	}
	d = push("acme/ci")
	pipeline("acme/ci", "success")
	if got, _ := f.st.GetDeployment(f.ctx, d.ID); got.Status != store.DepWaiting || len(f.queued) != 0 {
		t.Fatalf("CI released an unapproved deployment: %s", got.Status)
	}
	f.srv.Deploy.DescribeGates(f.ctx, d)
	if _, _, released, err := f.srv.Deploy.Approve(f.ctx, d.ID, deploy.Decision{By: "admin", Fingerprint: d.Gate.Fingerprint}); err != nil || !released {
		t.Fatalf("approved after CI passed: released=%v %v", released, err)
	}
}

func TestForgeWaitForCI(t *testing.T) {
	f := newForgeFixture(t)
	in := f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", func(in *store.Instance) { in.WaitForCI = true })
	gl, gt, fj := f.connect(store.GitProviderGitLab, "https://git.example.com", ""), f.connect(store.GitProviderGitea, "https://git.example.com", ""), f.connect(store.GitProviderForgejo, "https://git.example.com", "")
	pipeline := func(repo, sha, status string) map[string]any {
		return map[string]any{"object_kind": "pipeline", "object_attributes": map[string]any{"id": 1, "sha": sha, "status": status}, "project": map[string]any{"path_with_namespace": repo}}
	}
	wait := func(c forgeConn, p map[string]any) string {
		t.Helper()
		_, out := f.send(c, "push", p)
		if len(out.Deployments) != 1 || out.Deployments[0].Status != store.DepWaiting {
			t.Fatalf("waiting: %+v", out)
		}
		return out.Deployments[0].ID
	}
	id := wait(gl, gitlabPush("acme/app", "main", sha('a'), sha('b')))
	f.send(gl, "", pipeline("acme/app", sha('b'), "running"))
	f.send(gl, "", pipeline("acme/other", sha('b'), "success"))
	if len(f.queued) != 0 {
		t.Fatal("released too early")
	}
	if _, out := f.send(gl, "", pipeline("acme/app", sha('b'), "success")); len(out.Released) != 1 || out.Released[0] != id {
		t.Fatalf("release: %+v", out)
	}
	id = wait(gl, gitlabPush("acme/app", "main", sha('b'), sha('c')))
	f.send(gl, "", pipeline("acme/app", sha('c'), "failed"))
	if d, _ := f.st.GetDeployment(f.ctx, id); d.Status != store.DepSkipped {
		t.Errorf("failed pipeline: %s", d.Status)
	}
	run := func(sha, conclusion string) map[string]any {
		return map[string]any{"action": "completed", "workflow_run": map[string]any{"id": 1, "head_sha": sha, "conclusion": conclusion}, "repository": map[string]any{"full_name": "acme/app"}}
	}
	id = wait(gt, giteaPush("acme/app", "main", sha('c'), sha('d')))
	if _, out := f.send(gt, "workflow_run", run(sha('d'), "success")); len(out.Released) != 1 || out.Released[0] != id {
		t.Errorf("gitea release: %+v", out)
	}
	// 기다리는 동안 서비스가 막혔으면 CI가 통과해도 배포하지 않는다.
	id = wait(gt, giteaPush("acme/app", "main", sha('d'), sha('e')))
	if err := f.st.SetOwnerHold(f.ctx, &store.OwnerHold{Scope: store.HoldDeploy, TargetID: in.ServiceID}); err != nil {
		t.Fatal(err)
	}
	n := len(f.queued)
	f.send(gt, "workflow_run", run(sha('e'), "success"))
	if d, _ := f.st.GetDeployment(f.ctx, id); d.Status != store.DepSkipped || len(f.queued) != n {
		t.Errorf("release while blocked: %s", d.Status)
	}
	f.st.DeleteOwnerHold(f.ctx, store.HoldDeploy, in.ServiceID)
	_, out := f.send(fj, "push", giteaPush("acme/app", "main", sha('e'), sha('f')))
	if len(out.Deployments) != 1 || out.Deployments[0].Status != store.DepSkipped {
		t.Fatalf("forgejo: %+v", out)
	}
	if d, _ := f.st.GetDeployment(f.ctx, out.Deployments[0].ID); d.Error == nil || !strings.Contains(*d.Error, "Forgejo") {
		t.Errorf("forgejo reason: %+v", d.Error)
	}
}

func TestGitConnectionManagementPermissions(t *testing.T) {
	f := newForgeFixture(t)
	member, viewer := testUser(t, f.st, "m@example.com", store.RoleMember), testUser(t, f.st, "v@example.com", store.RoleMember)
	for u, role := range map[*store.User]string{member: store.RoleMember, viewer: store.RoleViewer} {
		if err := f.st.SetMember(f.ctx, f.p.ID, u.ID, role); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/projects/" + f.p.ID + "/git-connections"
	body := `{"provider":"gitlab","base_url":"https://gitlab.com"}`
	for _, u := range []*store.User{member, viewer} {
		if w := req(f.h, "POST", base, body, withCookie(testSessionCookie(t, f.srv, u))); w.Code != 403 {
			t.Errorf("%s create: %d", u.Email, w.Code)
		}
	}
	c := f.connect(store.GitProviderGitLab, "https://gitlab.com", "")
	if w := req(f.h, "POST", base, body, withCookie(f.owner)); w.Code != 409 {
		t.Errorf("duplicate: %d", w.Code)
	}
	for _, bad := range []string{`{"provider":"github","base_url":"https://x.com"}`, `{"provider":"gitea","base_url":"nope"}`, `{"provider":"gitea","base_url":"https://x.com","ssh_host":"a b"}`} {
		if w := req(f.h, "POST", base, bad, withCookie(f.owner)); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	w := req(f.h, "GET", base, "", withCookie(testSessionCookie(t, f.srv, viewer)))
	if w.Code != 200 || strings.Contains(w.Body.String(), c.Secret) || strings.Contains(w.Body.String(), "secret") {
		t.Errorf("list: %d %s", w.Code, w.Body)
	}
	other := &store.Project{Name: "other"}
	if _, err := f.st.CreateProject(f.ctx, other); err != nil {
		t.Fatal(err)
	}
	if w := req(f.h, "DELETE", "/api/projects/"+other.ID+"/git-connections/"+c.ID, "", withCookie(f.owner)); w.Code != 404 {
		t.Errorf("delete through another project: %d", w.Code)
	}
	if w := req(f.h, "DELETE", base+"/"+c.ID, "", withCookie(f.owner)); w.Code != 204 {
		t.Errorf("delete: %d", w.Code)
	}
	if code, _ := f.send(c, "", gitlabPush("a/b", "main", sha('a'), sha('b'))); code != 404 {
		t.Errorf("deleted connection: %d", code)
	}
	audit, _ := f.st.ListAudit(f.ctx, 50)
	kinds := map[string]bool{}
	for _, a := range audit {
		kinds[a.Kind] = true
		if strings.Contains(a.Message, c.Secret) {
			t.Error("secret in audit")
		}
	}
	if !kinds["gitconnection.created"] || !kinds["gitconnection.deleted"] {
		t.Errorf("audit kinds: %v", kinds)
	}
}

// ---- 배포 웹훅 ----

func (f *forgeFixture) hookPath(in *store.Instance) string {
	return "/api/services/" + in.ServiceID + "/instances/" + in.EnvironmentID + "/deploy-hook"
}

func (f *forgeFixture) newHook(in *store.Instance) string {
	f.t.Helper()
	w := req(f.h, "POST", f.hookPath(in), "", withCookie(f.owner))
	if w.Code != 201 {
		f.t.Fatalf("create hook: %d %s", w.Code, w.Body)
	}
	u := decodeBody[struct {
		URL string `json:"url"`
	}](f.t, w).URL
	p, ok := strings.CutPrefix(u, "https://aven.example.com")
	if !ok || !strings.HasPrefix(p, "/api/webhooks/deploy/dh_") {
		f.t.Fatalf("url %q", u)
	}
	return p
}

func TestDeployHookLifecycle(t *testing.T) {
	f := newForgeFixture(t)
	in := f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", func(in *store.Instance) { in.Variables = map[string]string{"TOP": "secret-value"} })
	if w := req(f.h, "GET", f.hookPath(in), "", withCookie(f.owner)); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"enabled":false}` {
		t.Fatalf("no hook: %d %s", w.Code, w.Body)
	}
	if w := req(f.h, "POST", f.hookPath(in)+"/rotate", "", withCookie(f.owner)); w.Code != 404 {
		t.Errorf("rotate without a hook: %d", w.Code)
	}
	path := f.newHook(in)
	token := path[strings.LastIndex(path, "/")+1:]
	if w := req(f.h, "POST", f.hookPath(in), "", withCookie(f.owner)); w.Code != 409 {
		t.Errorf("second create: %d", w.Code)
	}
	if w := req(f.h, "GET", f.hookPath(in), "", withCookie(f.owner)); strings.Contains(w.Body.String(), "dh_") || !strings.Contains(w.Body.String(), `"enabled":true`) {
		t.Errorf("url shown again: %s", w.Body)
	}
	w := req(f.h, "POST", path, `{"ref":"evil"}`, nil)
	if w.Code != 202 || strings.Contains(w.Body.String(), "secret-value") {
		t.Fatalf("deploy: %d %s", w.Code, w.Body)
	}
	d, err := f.st.GetDeployment(f.ctx, decodeBody[deployResult](t, w).ID)
	if err != nil || d.Trigger != deploy.TriggerWebhook || d.InstanceID != in.ID || d.CommitSHA != nil || *d.Branch != "main" {
		t.Fatalf("deployment: %+v %v", d, err)
	}
	if w := req(f.h, "GET", path, "", nil); w.Code != 404 || len(f.queued) != 1 {
		t.Errorf("GET must not deploy: %d", w.Code)
	}
	rot := decodeBody[struct {
		URL string `json:"url"`
	}](t, req(f.h, "POST", f.hookPath(in)+"/rotate", "", withCookie(f.owner))).URL
	if w := req(f.h, "POST", path, "", nil); w.Code != 404 {
		t.Errorf("old url after rotation: %d", w.Code)
	}
	next := strings.TrimPrefix(rot, "https://aven.example.com")
	if w := req(f.h, "POST", next, "", nil); w.Code != 202 {
		t.Errorf("rotated url: %d", w.Code)
	}
	if w := req(f.h, "DELETE", f.hookPath(in), "", withCookie(f.owner)); w.Code != 204 {
		t.Errorf("revoke: %d", w.Code)
	}
	if w := req(f.h, "POST", next, "", nil); w.Code != 404 {
		t.Errorf("revoked url: %d", w.Code)
	}

	// 토큰은 로그, 감사 기록, 활동 어디에도 남지 않는다.
	if s := f.logs.String(); strings.Contains(s, token) || !strings.Contains(s, "/api/webhooks/deploy/REDACTED") {
		t.Errorf("logs:\n%s", s)
	}
	audit, _ := f.st.ListAudit(f.ctx, 50)
	evs, _ := f.st.ListEvents(f.ctx, f.p.ID, "", 50)
	all, _ := json.Marshal([]any{audit, evs})
	for _, kind := range []string{"deployhook.created", "deployhook.used", "deployhook.rotated", "deployhook.revoked", "deploy.requested"} {
		if !bytes.Contains(all, []byte(kind)) {
			t.Errorf("no %s record", kind)
		}
	}
	if bytes.Contains(all, []byte("dh_")) {
		t.Error("token in audit or events")
	}
}

func TestDeployHookChecks(t *testing.T) {
	f := newForgeFixture(t)
	in := f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", nil)
	path := f.newHook(in)
	want := func(name string, code int) {
		t.Helper()
		if w := req(f.h, "POST", path, "", nil); w.Code != code {
			t.Errorf("%s: %d %s, want %d", name, w.Code, w.Body, code)
		}
	}
	f.srv.saveOwnerSetting(f.ctx, settingMaintenance, maintenanceState{Enabled: true, PauseWebhooks: true})
	want("maintenance", 503)
	f.srv.saveOwnerSetting(f.ctx, settingMaintenance, maintenanceState{})
	for _, scope := range []string{store.HoldDeploy, store.HoldService} {
		f.st.SetOwnerHold(f.ctx, &store.OwnerHold{Scope: scope, TargetID: in.ServiceID})
		want(scope, 409)
		f.st.DeleteOwnerHold(f.ctx, scope, in.ServiceID)
	}
	pol, _ := f.st.AccessControlSettings(f.ctx)
	pol.RestrictDeploymentSources = true
	f.st.SetAccessControlSettings(f.ctx, pol)
	want("source policy", 403)
	pol.RestrictDeploymentSources = false
	f.st.SetAccessControlSettings(f.ctx, pol)
	f.st.SetInstanceStatus(f.ctx, in.ID, store.InstOffline, nil)
	want("stopped", 409)
	f.st.SetInstanceStatus(f.ctx, in.ID, store.InstOnline, nil)
	if len(f.queued) != 0 {
		t.Fatalf("deployed while blocked: %v", f.queued)
	}
	for range deployHookPerMinute - 4 { // 위의 네 거부도 한도에 든다
		want("allowed", 202)
	}
	w := req(f.h, "POST", path, "", nil)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Errorf("over the limit: %d", w.Code)
	}
}

func TestDeployHookPermissions(t *testing.T) {
	f := newForgeFixture(t)
	in := f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", nil)
	viewer, member := testUser(t, f.st, "v@example.com", store.RoleMember), testUser(t, f.st, "m@example.com", store.RoleMember)
	f.st.SetMember(f.ctx, f.p.ID, viewer.ID, store.RoleViewer)
	f.st.SetMember(f.ctx, f.p.ID, member.ID, store.RoleMember)
	if w := req(f.h, "POST", f.hookPath(in), "", withCookie(testSessionCookie(t, f.srv, viewer))); w.Code != 403 {
		t.Errorf("viewer: %d", w.Code)
	}
	tok := &store.APIToken{UserID: member.ID, Name: "ci", Prefix: "aven_ci", Scope: store.ScopeWorkspace, Role: store.RoleMember}
	if err := f.st.CreateAPIToken(f.ctx, tok, hashSecret("aven_ci")); err != nil {
		t.Fatal(err)
	}
	if w := req(f.h, "POST", f.hookPath(in), "", withBearer("aven_ci")); w.Code != 403 {
		t.Errorf("scoped token: %d", w.Code) // 만료되는 토큰으로 만료 없는 자격을 만들 수 없다
	}
	if w := req(f.h, "POST", f.hookPath(in), "", withCookie(testSessionCookie(t, f.srv, member))); w.Code != 201 {
		t.Errorf("member: %d %s", w.Code, w.Body)
	}
}

func TestDeployHookUnknownTokensAreLimited(t *testing.T) {
	f := newForgeFixture(t)
	path := f.newHook(f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", nil))
	sameIP := func(r *http.Request) { r.RemoteAddr = "203.0.113.7:1000" }
	last := 0
	for range 21 {
		last = req(f.h, "POST", "/api/webhooks/deploy/dh_guess", "", sameIP).Code
	}
	if last != 429 {
		t.Errorf("guessing: %d", last)
	}
	if w := req(f.h, "POST", path, "", sameIP); w.Code != 202 {
		t.Errorf("valid url from the same address: %d", w.Code)
	}
}

func TestWindowLimiter(t *testing.T) {
	now := time.Now()
	l := newWindowLimiter(2, time.Minute)
	l.now = func() time.Time { return now }
	//lint:ignore SA4000 the first two calls must both be allowed
	if l.take("a") != 0 || l.take("a") != 0 || l.take("a") <= 0 || l.take("b") != 0 {
		t.Error("limit is per key")
	}
	now = now.Add(time.Minute)
	if l.take("a") != 0 || len(l.m) != 1 {
		t.Errorf("window did not reset: %v", l.m)
	}
}
