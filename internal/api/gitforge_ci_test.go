package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
)

type noGitHub struct{ t *testing.T }

func (n noGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	n.t.Errorf("GitHub API used for a non-GitHub repository: %s", r.URL)
	return nil, errors.New("blocked")
}

func newForgeCIFixture(t *testing.T) *forgeFixture {
	f := newForgeFixture(t)
	f.srv.Deploy.Cfg.GitHubToken = "ghp_must_not_be_used"
	f.srv.Deploy.GitHubHTTP = &http.Client{Transport: noGitHub{t}}
	return f
}

func waitCI(in *store.Instance) { in.WaitForCI = true }

func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func gitlabPipeline(id int, repo, sha, status string) map[string]any {
	return map[string]any{"object_kind": "pipeline", "object_attributes": map[string]any{"id": id, "sha": sha, "status": status},
		"project": map[string]any{"path_with_namespace": repo, "git_ssh_url": "git@git.example.com:" + repo + ".git"}}
}

func giteaRun(id int, repo, sha, action, conclusion string) map[string]any {
	run := map[string]any{"id": id, "path": "ci.yml", "head_sha": sha, "run_attempt": 1, "conclusion": nil}
	if conclusion != "" {
		run["conclusion"] = conclusion
	}
	return map[string]any{"action": action, "workflow": map[string]any{"name": "ci"}, "workflow_run": run, "repository": map[string]any{"full_name": repo}}
}

func (f *forgeFixture) want(id string, status store.DeployStatus, reasons ...string) *store.Deployment {
	f.t.Helper()
	d, err := f.st.GetDeployment(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	f.srv.Deploy.DescribeGates(f.ctx, d)
	if d.Status != status || status == store.DepWaiting && !slices.Equal(d.Gate.WaitingFor, reasons) {
		f.t.Fatalf("%s %v %q, want %s %v", d.Status, d.Gate.WaitingFor, d.Gate.CIDetail, status, reasons)
	}
	return d
}

func (f *forgeFixture) push(c forgeConn, p map[string]any) string {
	f.t.Helper()
	code, out := f.send(c, "push", p)
	if code != 202 || len(out.Deployments) != 1 {
		f.t.Fatalf("push: %d %+v", code, out)
	}
	return out.Deployments[0].ID
}

func (f *forgeFixture) protect(approval, frozen bool) {
	f.t.Helper()
	p := &store.EnvironmentProtection{EnvironmentID: f.env.ID, RequireApproval: approval, Timezone: "UTC"}
	if frozen {
		now := time.Now().UTC()
		p.FreezeWindows = []store.FreezeWindow{{Days: []int{int(now.Add(-2 * time.Hour).Weekday())}, Start: now.Add(-2 * time.Hour).Format("15:04"), End: now.Add(2 * time.Hour).Format("15:04")}}
	}
	if err := p.Normalize(); err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.SetEnvironmentProtection(f.ctx, p); err != nil {
		f.t.Fatal(err)
	}
}

func (f *forgeFixture) approve(id string) {
	f.t.Helper()
	d := f.want(id, store.DepWaiting, f.reasons(id)...)
	if _, _, _, err := f.srv.Deploy.Approve(f.ctx, id, deploy.Decision{By: "admin", Fingerprint: d.Gate.Fingerprint}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *forgeFixture) reasons(id string) []string {
	d, _ := f.st.GetDeployment(f.ctx, id)
	f.srv.Deploy.DescribeGates(f.ctx, d)
	return d.Gate.WaitingFor
}

func TestForgeCIWaitsForEveryRun(t *testing.T) {
	for _, provider := range []string{store.GitProviderGitLab, store.GitProviderGitea} {
		t.Run(provider, func(t *testing.T) {
			f := newForgeCIFixture(t)
			f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", waitCI)
			c := f.connect(provider, "https://git.example.com", "")
			push := giteaPush
			run := func(id int, sha, conclusion string) forgeReply {
				action := "completed"
				if conclusion == "" {
					action = "in_progress"
				}
				_, out := f.send(c, "workflow_run", giteaRun(id, "acme/app", sha, action, conclusion))
				return out
			}
			if provider == store.GitProviderGitLab {
				push = gitlabPush
				run = func(id int, sha, conclusion string) forgeReply {
					status := map[string]string{"": "running", "success": "success", "failure": "failed"}[conclusion]
					_, out := f.send(c, "", gitlabPipeline(id, "acme/app", sha, status))
					return out
				}
			}
			run(1, sha('b'), "") // the CI may report before the push
			id := f.push(c, push("acme/app", "main", sha('a'), sha('b')))
			run(2, sha('b'), "")
			if out := run(1, sha('b'), "success"); len(out.Released) != 0 || len(f.queued) != 0 {
				t.Fatalf("released while another run is in progress: %+v", out)
			}
			f.want(id, store.DepWaiting, store.WaitCI)
			if out := run(2, sha('b'), "success"); !slices.Equal(out.Released, []string{id}) {
				t.Fatalf("all runs passed: %+v", out)
			}
			id = f.push(c, push("acme/app", "main", sha('b'), sha('c')))
			run(3, sha('c'), "")
			run(4, sha('c'), "failure")
			if d := f.want(id, store.DepSkipped); d.Error == nil || !strings.Contains(*d.Error, "CI") {
				t.Fatalf("reason: %v", d.Error)
			}
			if len(f.queued) != 1 {
				t.Fatalf("queued %v", f.queued)
			}
		})
	}
}

func TestForgeCIKeepsOtherReasons(t *testing.T) {
	f := newForgeCIFixture(t)
	f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", waitCI)
	c := f.connect(store.GitProviderGitLab, "https://git.example.com", "")
	f.protect(true, true)
	id := f.push(c, gitlabPush("acme/app", "main", sha('a'), sha('b')))
	f.want(id, store.DepWaiting, store.WaitCI, store.WaitApproval, store.WaitFreeze)
	if _, out := f.send(c, "", gitlabPipeline(1, "acme/app", sha('b'), "success")); len(out.Released) != 0 {
		t.Fatalf("released by CI alone: %+v", out)
	}
	f.want(id, store.DepWaiting, store.WaitApproval, store.WaitFreeze)
	f.approve(id)
	f.want(id, store.DepWaiting, store.WaitFreeze)
	// A second pipeline of the commit starts while the freeze still holds the deployment.
	f.send(c, "", gitlabPipeline(2, "acme/app", sha('b'), "running"))
	f.want(id, store.DepWaiting, store.WaitCI, store.WaitFreeze)
	f.send(c, "", gitlabPipeline(2, "acme/app", sha('b'), "success"))
	f.protect(true, false)
	f.srv.Deploy.GateOnce(f.ctx)
	if d := f.want(id, store.DepQueued); *d.CommitSHA != sha('b') || len(f.queued) != 1 {
		t.Fatalf("commit %s, queued %v", *d.CommitSHA, f.queued)
	}
	// Only waiting for an approval: a failure is still noticed.
	f.protect(true, false)
	id = f.push(c, gitlabPush("acme/app", "main", sha('b'), sha('c')))
	f.send(c, "", gitlabPipeline(3, "acme/app", sha('c'), "success"))
	f.send(c, "", gitlabPipeline(4, "acme/app", sha('c'), "failed"))
	f.want(id, store.DepSkipped)
}

func TestForgeCIDoesNotMixServersOrProjects(t *testing.T) {
	f := newForgeCIFixture(t)
	f.service(f.p.ID, f.env.ID, "a", "https://git.example.com/acme/app", waitCI)
	f.service(f.p.ID, f.env.ID, "b", "git@other.example.com:acme/app.git", waitCI)
	a, b := f.connect(store.GitProviderGitLab, "https://git.example.com", ""), f.connect(store.GitProviderGitLab, "https://other.example.com", "")
	other := &store.Project{Name: "other"}
	oenv, err := f.st.CreateProject(f.ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	f.service(other.ID, oenv.ID, "c", "https://git.example.com/acme/app", waitCI)
	mine := f.p
	f.p = other
	c := f.connect(store.GitProviderGitLab, "https://git.example.com", "")
	f.p = mine

	otherPush := gitlabPush("acme/app", "main", sha('a'), sha('b'))
	otherPush["project"] = map[string]any{"path_with_namespace": "acme/app", "git_ssh_url": "git@other.example.com:acme/app.git"}
	ida := f.push(a, gitlabPush("acme/app", "main", sha('a'), sha('b')))
	idb := f.push(b, otherPush)
	idc := f.push(c, gitlabPush("acme/app", "main", sha('a'), sha('b')))

	// The same pipeline ID and commit on another server, and a connection of another project.
	f.send(c, "", gitlabPipeline(1, "acme/app", sha('b'), "failed"))
	f.want(idc, store.DepSkipped)
	f.srv.Deploy.GateOnce(f.ctx)
	f.want(ida, store.DepWaiting, store.WaitCI)
	f.want(idb, store.DepWaiting, store.WaitCI)
	f.send(b, "", gitlabPipeline(1, "acme/app", sha('b'), "success"))
	f.srv.Deploy.GateOnce(f.ctx)
	f.want(ida, store.DepWaiting, store.WaitCI)
	f.want(idb, store.DepQueued)

	// Events of the GitHub webhook do not count for a Git connection either.
	f.srv.GitHubSecret = "gh"
	body := fmt.Sprintf(`{"action":"completed","workflow_run":{"id":1,"head_sha":%q,"conclusion":"failure"},"repository":{"full_name":"acme/app","clone_url":"https://git.example.com/acme/app.git"}}`, sha('b'))
	if w := req(f.h, "POST", "/api/webhooks/github", body, func(r *http.Request) {
		r.Header.Set("X-GitHub-Event", "workflow_run")
		r.Header.Set("X-Hub-Signature-256", sign("gh", []byte(body)))
	}); w.Code != 202 {
		t.Fatalf("github event: %d %s", w.Code, w.Body)
	}
	f.want(ida, store.DepWaiting, store.WaitCI)
}

// A GitHub-compatible webhook of another server must not decide for the github.com repository with the same name.
func TestGitHubCIFromAnotherHostIsSeparate(t *testing.T) {
	f := newForgeFixture(t)
	in := f.service(f.p.ID, f.env.ID, "web", "https://github.com/acme/app", nil)
	d, err := f.srv.Deploy.Enqueue(f.ctx, in, deploy.EnqueueOpts{Trigger: "github", Status: store.DepWaiting, Commit: &nodeCommit{SHA: sha('b')}})
	if err != nil {
		t.Fatal(err)
	}
	f.srv.GitHubSecret = "gh"
	body := fmt.Sprintf(`{"action":"completed","workflow_run":{"id":1,"head_sha":%q,"conclusion":"failure"},"repository":{"full_name":"acme/app","clone_url":"https://git.example.com/acme/app.git"}}`, sha('b'))
	req(f.h, "POST", "/api/webhooks/github", body, func(r *http.Request) {
		r.Header.Set("X-GitHub-Event", "workflow_run")
		r.Header.Set("X-Hub-Signature-256", sign("gh", []byte(body)))
	})
	f.want(d.ID, store.DepWaiting, store.WaitCI)
	if rs, _ := f.st.ListCIRuns(f.ctx, "acme/app", sha('b')); len(rs) != 0 {
		t.Errorf("recorded for github.com: %+v", rs)
	}
}

func TestForgeCIDuringMaintenance(t *testing.T) {
	f := newForgeCIFixture(t)
	in := f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", waitCI)
	c := f.connect(store.GitProviderGitea, "https://git.example.com", "")
	path := f.newHook(in)
	id := f.push(c, giteaPush("acme/app", "main", sha('a'), sha('b')))
	set := func(on bool) {
		if err := f.srv.saveOwnerSetting(f.ctx, settingMaintenance, maintenanceState{Enabled: on, PauseWebhooks: on}); err != nil {
			t.Fatal(err)
		}
	}
	set(true)
	f.send(c, "workflow_run", giteaRun(1, "acme/app", sha('b'), "completed", "success"))
	f.srv.Deploy.GateOnce(f.ctx)
	f.want(id, store.DepWaiting, store.WaitCI)
	set(false)
	f.srv.Deploy.GateOnce(f.ctx)
	f.want(id, store.DepQueued)

	// A deploy hook call that waits for a freeze is held in the same way.
	f.protect(false, true)
	hook := decodeBody[deployResult](t, req(f.h, "POST", path, "", nil))
	f.want(hook.ID, store.DepWaiting, store.WaitFreeze)
	set(true)
	f.protect(false, false)
	f.srv.Deploy.GateOnce(f.ctx)
	if d, _ := f.st.GetDeployment(f.ctx, hook.ID); d.Status != store.DepWaiting {
		t.Fatalf("started during maintenance: %s", d.Status)
	}
	set(false)
	f.srv.Deploy.GateOnce(f.ctx)
	f.want(hook.ID, store.DepQueued)
}

func TestWebhookDeploymentsWaitForApproval(t *testing.T) {
	f := newForgeCIFixture(t)
	f.srv.Deploy.RemoteHead = func(_ context.Context, _, _ string) (string, error) { return sha('9'), nil }
	in := f.service(f.p.ID, f.env.ID, "web", "https://git.example.com/acme/app", nil)
	path := f.newHook(in)
	f.protect(true, false)
	gl := gitlabPush("acme/app", "main", sha('a'), sha('b'))
	gl["user_username"] = "kim"
	gt := giteaPush("acme/app", "main", sha('a'), sha('c'))
	gt["sender"] = map[string]any{"login": "lee"}
	for _, tc := range []struct {
		by, commit string
		id         func() string
	}{
		{"GitLab @kim", sha('b'), func() string { return f.push(f.connect(store.GitProviderGitLab, "https://git.example.com", ""), gl) }},
		{"Gitea @lee", sha('c'), func() string { return f.push(f.connect(store.GitProviderGitea, "https://git.example.com", ""), gt) }},
		{deployHookActor, sha('9'), func() string { return decodeBody[deployResult](t, req(f.h, "POST", path, "", nil)).ID }},
	} {
		n := len(f.queued)
		id := tc.id()
		d := f.want(id, store.DepWaiting, store.WaitApproval)
		if d.Gate.RequestedBy != tc.by || d.CommitSHA == nil || *d.CommitSHA != tc.commit || len(f.queued) != n {
			t.Fatalf("%s: requested by %q, commit %v", tc.by, d.Gate.RequestedBy, d.CommitSHA)
		}
		f.approve(id)
		if d := f.want(id, store.DepQueued); *d.CommitSHA != tc.commit {
			t.Fatalf("%s: commit changed to %s", tc.by, *d.CommitSHA)
		}
	}
}

func TestBlockReason(t *testing.T) {
	for err, want := range map[error]string{store.ErrDeploymentSourceRestricted: "source_policy", deploy.ErrProjectSuspended: "suspended",
		deploy.ErrNodeUnavailable: "node_unavailable", store.ErrResourceLimit: "resource_limit", errors.New("x"): "error"} {
		if got := blockReason(fmt.Errorf("wrapped: %w", err)); got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
}
