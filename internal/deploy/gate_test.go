package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

type ghAPI func(w http.ResponseWriter, r *http.Request)

func (f ghAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	f(w, r)
	return w.Result(), nil
}

type gateFixture struct {
	*scaleFixture
	t      *testing.T
	ctx    context.Context
	queued []string
	head   string
	// GitHub API responses; status != 0 fails both endpoints.
	runs, suites []map[string]any
	status       int
	header       map[string]string
}

var (
	shaA = strings.Repeat("a", 40)
	shaB = strings.Repeat("b", 40)
)

func newGateFixture(t *testing.T) *gateFixture {
	t.Helper()
	f := &gateFixture{scaleFixture: newScaleFixture(t), t: t, ctx: events.WithActor(context.Background(), "alice"), head: shaA}
	f.m.Events = &events.Bus{Store: f.st}
	f.m.Dispatch = func(_, id string) { f.queued = append(f.queued, id) }
	f.m.RemoteHead = func(context.Context, string, string) (string, error) {
		if f.head == "" {
			return "", errors.New("unreachable")
		}
		return f.head, nil
	}
	f.m.GitHubHTTP = &http.Client{Transport: ghAPI(func(w http.ResponseWriter, r *http.Request) {
		if f.status != 0 {
			for k, v := range f.header {
				w.Header().Set(k, v)
			}
			w.WriteHeader(f.status)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/actions/runs") {
			json.NewEncoder(w).Encode(map[string]any{"workflow_runs": f.runs})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"check_suites": f.suites})
	})}
	return f
}

// repo turns the fixture service into a github.com repository service.
func (f *gateFixture) repo() {
	f.t.Helper()
	svc := &store.Service{ProjectID: f.svc.ProjectID, Name: "app", SourceType: "repo"}
	if err := f.st.CreateService(f.ctx, svc); err != nil {
		f.t.Fatal(err)
	}
	repo := "https://github.com/acme/app"
	in := &store.Instance{ServiceID: svc.ID, EnvironmentID: f.env.ID, NodeID: store.LocalNodeID}
	in.RepoURL, in.Branch = &repo, "main"
	if err := f.st.CreateInstance(f.ctx, in); err != nil {
		f.t.Fatal(err)
	}
	f.svc, f.in = svc, in
}

func (f *gateFixture) protect(approval bool, ws ...store.FreezeWindow) {
	f.t.Helper()
	p := &store.EnvironmentProtection{EnvironmentID: f.env.ID, RequireApproval: approval, Timezone: "UTC", FreezeWindows: ws}
	if err := p.Normalize(); err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.SetEnvironmentProtection(f.ctx, p); err != nil {
		f.t.Fatal(err)
	}
}

// frozenNow is a window that covers the present whatever the time of day.
func frozenNow() store.FreezeWindow {
	now := time.Now().UTC()
	return store.FreezeWindow{Days: []int{int(now.Add(-2 * time.Hour).Weekday())}, Start: now.Add(-2 * time.Hour).Format("15:04"), End: now.Add(2 * time.Hour).Format("15:04")}
}

func (f *gateFixture) enqueue(o EnqueueOpts) *store.Deployment {
	f.t.Helper()
	in, err := f.st.GetInstance(f.ctx, f.in.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	d, err := f.m.Enqueue(f.ctx, in, o)
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

func (f *gateFixture) get(id string) *store.Deployment {
	f.t.Helper()
	d, err := f.st.GetDeployment(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	f.m.DescribeGates(f.ctx, d)
	return d
}

func (f *gateFixture) want(id string, status store.DeployStatus, reasons ...string) *store.Deployment {
	f.t.Helper()
	d := f.get(id)
	if d.Status != status || !slices.Equal(d.Gate.WaitingFor, reasons) && status == store.DepWaiting {
		f.t.Fatalf("deployment is %s %v, want %s %v (error %v)", d.Status, d.Gate.WaitingFor, status, reasons, d.Error)
	}
	return d
}

func (f *gateFixture) approve(id string) error {
	_, _, _, err := f.m.Approve(f.ctx, id, Decision{By: "admin", Fingerprint: f.get(id).Gate.Fingerprint})
	return err
}

func run1(id int, status, conclusion string) map[string]any {
	return map[string]any{"id": id, "workflow_id": id, "name": "wf", "event": "push", "status": status, "conclusion": conclusion}
}

func (f *gateFixture) ciDeploy(sha string) *store.Deployment {
	return f.enqueue(EnqueueOpts{Trigger: "github", Status: store.DepWaiting, Commit: &node.Commit{SHA: sha}, RequestedBy: "GitHub @bob"})
}

func TestUnprotectedEnvironmentDeploysAtOnce(t *testing.T) {
	f := newGateFixture(t)
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	if f.want(d.ID, store.DepQueued); len(f.queued) != 1 {
		t.Fatal("not dispatched")
	}
}

func TestEveryTriggerWaitsForApproval(t *testing.T) {
	f := newGateFixture(t)
	f.protect(true)
	img := "nginx:1"
	for _, trigger := range []string{"manual", "redeploy", "cli", "github", "image_update", "variables", "template", "drain"} {
		o := EnqueueOpts{Trigger: trigger}
		if trigger == "redeploy" {
			o.Image = &img
		}
		d := f.enqueue(o)
		if g := f.want(d.ID, store.DepWaiting, store.WaitApproval).Gate; g.RequestedBy != "alice" || g.Fingerprint == "" {
			t.Fatalf("%s: %+v", trigger, g)
		}
	}
	if len(f.queued) != 0 {
		t.Fatalf("queued without approval: %v", f.queued)
	}
}

func TestCISuccessNeverReleasesUnapproved(t *testing.T) {
	f := newGateFixture(t)
	f.repo()
	f.protect(true)
	d := f.ciDeploy(shaA)
	f.want(d.ID, store.DepWaiting, store.WaitCI, store.WaitApproval)
	f.runs = []map[string]any{run1(1, "completed", "success")}
	if ok, err := f.m.ReleaseWaiting(f.ctx, d.ID); ok || err != nil {
		t.Fatalf("released by CI: %v %v", ok, err)
	}
	f.want(d.ID, store.DepWaiting, store.WaitApproval)

	// A re-run that failed while the approval was pending is noticed on release.
	f.runs = []map[string]any{run1(1, "completed", "failure")}
	if err := f.approve(d.ID); err != nil {
		t.Fatal(err)
	}
	f.want(d.ID, store.DepSkipped)
	if len(f.queued) != 0 {
		t.Fatal("deployed a commit whose CI failed")
	}

	// Approval first, CI second.
	f.runs = []map[string]any{run1(1, "in_progress", "")}
	d = f.ciDeploy(shaB)
	if err := f.approve(d.ID); err != nil {
		t.Fatal(err)
	}
	f.want(d.ID, store.DepWaiting, store.WaitCI)
	f.runs = []map[string]any{run1(1, "completed", "success")}
	if ok, err := f.m.ReleaseWaiting(f.ctx, d.ID); !ok || err != nil {
		t.Fatalf("approved and passed, but %v %v", ok, err)
	}
	f.want(d.ID, store.DepQueued)
}

type blockedAPI struct{ asked chan struct{} }

func (b blockedAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	select {
	case b.asked <- struct{}{}:
	default:
	}
	<-r.Context().Done()
	return nil, r.Context().Err()
}

// A slow GitHub must not hold up the shutdown, and the deployment keeps waiting for the next start.
func TestGateLoopStopsDuringCICheck(t *testing.T) {
	f := newGateFixture(t)
	f.repo()
	d := f.ciDeploy(shaA)
	api := blockedAPI{make(chan struct{}, 1)}
	f.m.GitHubHTTP = &http.Client{Transport: api}
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { f.m.GateOnce(ctx); close(done) }()
	<-api.asked
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the gate loop ignores the shutdown while it asks GitHub")
	}
	f.want(d.ID, store.DepWaiting, store.WaitCI)
	if g, err := f.st.GetDeployGate(f.ctx, d.ID); err != nil || g.CICheckedAt != nil {
		t.Errorf("an interrupted check was recorded: %+v %v", g, err)
	}
}

func TestReleaseRechecksHolds(t *testing.T) {
	for _, hold := range []string{"deploy", "usage"} {
		t.Run(hold, func(t *testing.T) {
			f := newGateFixture(t)
			f.repo()
			d := f.ciDeploy(shaA)
			if hold == "usage" {
				now := time.Now().UTC()
				f.st.SetUsageSuspension(f.ctx, f.svc.ProjectID, &store.UsageSuspension{Month: now.Format("2006-01"), Reason: "CPU", SuspendedAt: now, Until: now.Add(time.Hour)})
			} else if err := f.st.SetOwnerHold(f.ctx, &store.OwnerHold{Scope: store.HoldDeploy, TargetID: f.svc.ID}); err != nil {
				t.Fatal(err)
			}
			f.runs = []map[string]any{run1(1, "completed", "success")}
			if ok, err := f.m.ReleaseWaiting(f.ctx, d.ID); ok || err != nil {
				t.Fatalf("released: %v %v", ok, err)
			}
			if got := f.want(d.ID, store.DepSkipped); got.Error == nil || len(f.queued) != 0 {
				t.Fatalf("%+v queued=%v", got, f.queued)
			}
		})
	}
	t.Run("approve", func(t *testing.T) {
		f := newGateFixture(t)
		f.protect(true)
		d := f.enqueue(EnqueueOpts{Trigger: "manual"})
		f.st.SetOwnerHold(f.ctx, &store.OwnerHold{Scope: store.HoldDeploy, TargetID: f.svc.ID})
		if err := f.approve(d.ID); !errors.Is(err, ErrProjectSuspended) {
			t.Fatalf("approved a blocked service: %v", err)
		}
		f.want(d.ID, store.DepWaiting, store.WaitApproval)
	})
}

func TestCIWaitsForEveryRun(t *testing.T) {
	f := newGateFixture(t)
	f.repo()
	old := time.Now().Add(-time.Hour)
	suite := func(app, status, conclusion string, checks int) map[string]any {
		return map[string]any{"id": 9, "status": status, "conclusion": conclusion, "latest_check_runs_count": checks, "created_at": old, "app": map[string]any{"slug": app}}
	}
	known := func(id int64, status, conclusion string) store.CIRun {
		return store.CIRun{Repo: "acme/app", Kind: store.CIWorkflowRun, RunID: id, Name: "hook", Status: status, Conclusion: conclusion}
	}
	ok := run1(1, "completed", "success")
	for _, c := range []struct {
		name   string
		runs   []map[string]any
		suites []map[string]any
		status int
		header map[string]string
		known  []store.CIRun
		want   store.DeployStatus
	}{
		{name: "all done", runs: []map[string]any{ok, run1(2, "completed", "skipped")}, want: store.DepQueued},
		{name: "another workflow running", runs: []map[string]any{ok, run1(2, "in_progress", "")}, want: store.DepWaiting},
		{name: "another workflow failed", runs: []map[string]any{ok, run1(2, "completed", "failure")}, want: store.DepSkipped},
		{name: "other app running", runs: []map[string]any{ok}, suites: []map[string]any{suite("circleci", "in_progress", "", 1)}, want: store.DepWaiting},
		{name: "app that never runs checks", runs: []map[string]any{ok}, suites: []map[string]any{suite("dependabot", "queued", "", 0)}, want: store.DepQueued},
		{name: "nothing reported", want: store.DepWaiting},
		{name: "not listed yet", runs: []map[string]any{ok}, known: []store.CIRun{known(5, "queued", "")}, want: store.DepWaiting},
		{name: "server error", status: 502, known: []store.CIRun{known(1, "completed", "success")}, want: store.DepWaiting},
		{name: "rate limit", status: 403, header: map[string]string{"X-RateLimit-Remaining": "0"}, known: []store.CIRun{known(1, "completed", "success")}, want: store.DepWaiting},
		{name: "no access, webhooks say done", status: 404, known: []store.CIRun{known(1, "completed", "success")}, want: store.DepQueued},
		{name: "no access, webhooks say running", status: 404, known: []store.CIRun{known(1, "completed", "success"), known(2, "in_progress", "")}, want: store.DepWaiting},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.t = t
			sha := strings.Repeat(string("0123456789abcdef"[len(c.name)%16]), 39) + string("0123456789abcdef"[len(c.runs)+len(c.known)+c.status%7])
			f.runs, f.suites, f.status, f.header = c.runs, c.suites, c.status, c.header
			for _, r := range c.known {
				r.SHA = sha
				if err := f.st.SaveCIRun(f.ctx, &r); err != nil {
					t.Fatal(err)
				}
			}
			d := f.ciDeploy(sha)
			if _, err := f.m.ReleaseWaiting(f.ctx, d.ID); err != nil {
				t.Fatal(err)
			}
			if got := f.get(d.ID); got.Status != c.want {
				t.Fatalf("%s (%q), want %s", got.Status, got.Gate.CIDetail, c.want)
			}
		})
	}
}

func TestApprovalCoversExactCommitAndSettings(t *testing.T) {
	f := newGateFixture(t)
	f.repo()
	f.protect(true)
	in, _ := f.st.GetInstance(f.ctx, f.in.ID)
	in.Variables = map[string]string{"URL": "${{shared.HOST}}"}
	if err := f.st.UpdateInstanceConfig(f.ctx, in); err != nil {
		t.Fatal(err)
	}
	f.st.SetSharedVars(f.ctx, f.env.ID, map[string]string{"HOST": "a", "OTHER": "x"})
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	seen := f.want(d.ID, store.DepWaiting, store.WaitApproval)
	if seen.CommitSHA == nil || *seen.CommitSHA != shaA {
		t.Fatalf("manual deploy is not pinned: %v", seen.CommitSHA)
	}
	f.st.SetSharedVars(f.ctx, f.env.ID, map[string]string{"HOST": "a", "OTHER": "y"})
	if f.get(d.ID).Gate.Fingerprint != seen.Gate.Fingerprint {
		t.Fatal("an unrelated shared variable changed the fingerprint")
	}
	f.st.SetSharedVars(f.ctx, f.env.ID, map[string]string{"HOST": "evil"})
	if _, _, _, err := f.m.Approve(f.ctx, d.ID, Decision{By: "admin", Fingerprint: seen.Gate.Fingerprint}); !errors.Is(err, ErrApprovalChanged) {
		t.Fatalf("approved settings nobody reviewed: %v", err)
	}

	// Approved, then changed while frozen: the approval no longer counts.
	f.protect(true, frozenNow())
	if err := f.approve(d.ID); err != nil {
		t.Fatal(err)
	}
	f.want(d.ID, store.DepWaiting, store.WaitFreeze)
	f.st.SetSharedVars(f.ctx, f.env.ID, map[string]string{"HOST": "changed again"})
	f.protect(true)
	f.m.GateOnce(f.ctx)
	if g := f.want(d.ID, store.DepWaiting, store.WaitApproval).Gate; g.Approval != store.GatePending {
		t.Fatalf("%+v", g)
	}
	if err := f.approve(d.ID); err != nil {
		t.Fatal(err)
	}
	got := f.want(d.ID, store.DepQueued)
	f.head = shaB // the branch moved on after the approval
	if pin, err := f.m.gatePin(f.ctx, got, ""); err != nil || pin != shaA {
		t.Fatalf("clone pin %q %v", pin, err)
	}
}

func TestApprovalNeedsResolvedCommit(t *testing.T) {
	f := newGateFixture(t)
	f.repo()
	f.protect(true)
	f.head = ""
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	if err := f.approve(d.ID); !errors.Is(err, ErrCommitUnresolved) {
		t.Fatalf("approved an unknown commit: %v", err)
	}
	f.head = shaB
	if err := f.approve(d.ID); !errors.Is(err, ErrApprovalChanged) {
		t.Fatalf("the approver has not seen the commit yet: %v", err)
	}
	if err := f.approve(d.ID); err != nil || *f.get(d.ID).CommitSHA != shaB {
		t.Fatal(err)
	}
}

func TestFreezeHoldsAndOverride(t *testing.T) {
	f := newGateFixture(t)
	f.protect(true, frozenNow())
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	f.want(d.ID, store.DepWaiting, store.WaitApproval, store.WaitFreeze)
	if err := f.approve(d.ID); err != nil {
		t.Fatal(err)
	}
	f.want(d.ID, store.DepWaiting, store.WaitFreeze)
	if err := f.approve(d.ID); !errors.Is(err, ErrNothingToApprove) {
		t.Fatalf("second approval: %v", err)
	}
	_, overrode, released, err := f.m.Approve(f.ctx, d.ID, Decision{By: "admin", Fingerprint: f.get(d.ID).Gate.Fingerprint, OverrideFreeze: true, Comment: "outage"})
	if err != nil || !overrode || !released {
		t.Fatalf("override: %v %v %v", overrode, released, err)
	}
	if g := f.want(d.ID, store.DepQueued).Gate; g.FreezeOverrideBy != "admin" || g.FreezeOverrideReason != "outage" {
		t.Fatalf("%+v", g)
	}
	// The override covers only the freeze it was given for.
	g, _ := f.st.GetDeployGate(f.ctx, d.ID)
	p, _ := f.st.GetEnvironmentProtection(f.ctx, f.env.ID)
	next, err := f.m.gateReasons(f.ctx, f.st, nil, g, p, time.Now().AddDate(0, 0, 7))
	if err != nil || !slices.Contains(next, store.WaitFreeze) {
		t.Fatalf("override still valid next week: %v %v", next, err)
	}
}

func TestWaitingSurvivesRestartAndFreezeEnd(t *testing.T) {
	f := newGateFixture(t)
	f.protect(false, frozenNow())
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	m2 := &Manager{Store: f.st, Agents: f.m.Agents, Logs: f.m.Logs, Log: f.m.Log, Cfg: f.m.Cfg, localDrv: f.m.localDrv, localProxy: f.m.localProxy, Dispatch: f.m.Dispatch}
	if err := m2.Init(f.ctx); err != nil {
		t.Fatal(err)
	}
	m2.GateOnce(f.ctx)
	f.want(d.ID, store.DepWaiting, store.WaitFreeze)
	f.protect(false)
	m2.GateOnce(f.ctx)
	f.want(d.ID, store.DepQueued)
	if len(f.queued) != 1 {
		t.Fatalf("queued %v", f.queued)
	}
}

func TestQueuedDeploymentRechecksBeforeStart(t *testing.T) {
	f := newGateFixture(t)
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	f.protect(false, frozenNow()) // the freeze began while an earlier deployment was running
	f.m.execute(d.ID)
	f.want(d.ID, store.DepWaiting, store.WaitFreeze)

	// A newer deployment may already exist by then: the old one must not come back later.
	newer := f.enqueue(EnqueueOpts{Trigger: "manual"})
	f.want(d.ID, store.DepRemoved)
	f.st.SetDeploymentStatus(f.ctx, d.ID, store.DepWaiting)
	f.protect(false)
	f.m.GateOnce(f.ctx)
	f.want(d.ID, store.DepRemoved)
	f.want(newer.ID, store.DepQueued)
}

func TestApprovalSettingChangesWhileWaiting(t *testing.T) {
	f := newGateFixture(t)
	f.protect(false, frozenNow())
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	f.protect(true)
	f.m.GateOnce(f.ctx)
	f.want(d.ID, store.DepWaiting, store.WaitApproval)
	f.protect(false) // turning the setting off does not release what is already waiting for a decision
	f.m.GateOnce(f.ctx)
	f.want(d.ID, store.DepWaiting, store.WaitApproval)
}

func TestRejectCleansUp(t *testing.T) {
	f := newGateFixture(t)
	f.protect(true)
	path := f.m.UploadPath()
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := f.enqueue(EnqueueOpts{Trigger: "cli", Source: "upload:" + path})
	if err := f.m.Reject(f.ctx, d.ID, Decision{By: "admin", Comment: "no"}); err != nil {
		t.Fatal(err)
	}
	got := f.want(d.ID, store.DepCancelled)
	if got.Gate.Approval != store.GateRejected || got.Gate.DecidedBy != "admin" || !strings.Contains(*got.Error, "no") {
		t.Fatalf("%+v %v", got.Gate, *got.Error)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("uploaded source kept")
	}
	if err := f.m.Reject(f.ctx, d.ID, Decision{}); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("second reject: %v", err)
	}
	if err := f.approve(d.ID); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("approve after reject: %v", err)
	}
}

func TestRejectedImageUpdateRestoresImage(t *testing.T) {
	f := newGateFixture(t)
	f.protect(true)
	mk := func(digest string) (*store.ImageUpdate, *store.Deployment) {
		u, err := f.st.SaveAvailableImageUpdate(f.ctx, &store.ImageUpdate{InstanceID: f.in.ID, CurrentImage: "nginx:1", TargetImage: "nginx:2", Digest: digest, DigestImage: "nginx@" + digest})
		if err != nil {
			t.Fatal(err)
		}
		in, _ := f.st.GetInstance(f.ctx, f.in.ID)
		d, err := f.m.ApplyImageUpdate(f.ctx, in, u, false)
		if err != nil {
			t.Fatal(err)
		}
		return u, d
	}
	image := func() string { in, _ := f.st.GetInstance(f.ctx, f.in.ID); return *in.Image }
	u, d := mk("sha256:1")
	f.want(d.ID, store.DepWaiting, store.WaitApproval)
	if err := f.m.Reject(f.ctx, d.ID, Decision{By: "admin"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.st.GetImageUpdate(f.ctx, u.ID); got.Status != "skipped" || image() != "nginx:1" {
		t.Fatalf("%s, image %s", got.Status, image())
	}
	// A newer deployment of the same image keeps the configured image.
	_, d = mk("sha256:2")
	f.enqueue(EnqueueOpts{Trigger: "manual"})
	f.want(d.ID, store.DepRemoved)
	if image() != "nginx:2" {
		t.Fatalf("configured image went back to %s", image())
	}
}

func TestRollbackGate(t *testing.T) {
	f := newGateFixture(t)
	target := f.live(t)
	set := func(v string) {
		in, _ := f.st.GetInstance(f.ctx, f.in.ID)
		in.Variables = map[string]string{"V": v}
		f.st.UpdateInstanceConfig(f.ctx, in)
	}
	value := func() string { in, _ := f.st.GetInstance(f.ctx, f.in.ID); return in.Variables["V"] }
	set("new")
	f.protect(true, frozenNow())
	in, _ := f.st.GetInstance(f.ctx, f.in.ID)
	// Never approved: needs an approval, but no freeze. The variables change only when it is released.
	d, err := f.m.EnqueueRollback(f.ctx, in, target)
	if err != nil {
		t.Fatal(err)
	}
	f.want(d.ID, store.DepWaiting, store.WaitApproval)
	if value() != "new" {
		t.Fatal("a pending rollback already restored the variables")
	}
	if err := f.approve(d.ID); err != nil {
		t.Fatal(err)
	}
	f.want(d.ID, store.DepQueued)
	if value() != "" {
		t.Fatalf("variables not restored on release: %q", value())
	}
	// Approved before: starts at once, also during the freeze.
	f.st.SetDeploymentStatus(f.ctx, d.ID, store.DepRemoved)
	approved := f.get(d.ID)
	approved.Image = target.Image
	d2, err := f.m.EnqueueRollback(f.ctx, in, approved)
	if err != nil {
		t.Fatal(err)
	}
	if g := f.want(d2.ID, store.DepQueued).Gate; g.DecidedBy != "admin" || !g.FreezeExempt {
		t.Fatalf("%+v", g)
	}
}

func TestOperationRunsWithoutWaiting(t *testing.T) {
	f := newGateFixture(t)
	f.protect(true, frozenNow())
	if admin, until, err := f.m.OperationBlocked(f.ctx, f.env.ID); !admin || until == nil || err != nil {
		t.Fatalf("%v %v %v", admin, until, err)
	}
	d := f.enqueue(EnqueueOpts{Trigger: "ha", Operation: true})
	if g := f.want(d.ID, store.DepQueued).Gate; g.Approval != store.GateApproved || g.DecidedBy != "alice" {
		t.Fatalf("%+v", g)
	}
	if !f.m.startable(f.ctx, f.get(d.ID)) {
		t.Fatal("operation stopped before start")
	}
}

func TestApprovalEvents(t *testing.T) {
	f := newGateFixture(t)
	f.protect(true, frozenNow())
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	f.m.Approve(f.ctx, d.ID, Decision{By: "admin", Fingerprint: f.get(d.ID).Gate.Fingerprint, OverrideFreeze: true, Comment: "outage"})
	d = f.enqueue(EnqueueOpts{Trigger: "manual"})
	f.m.Reject(f.ctx, d.ID, Decision{By: "admin"})
	evs, err := f.st.ListEvents(f.ctx, f.svc.ProjectID, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"deploy.approval_required", "deploy.frozen", "deploy.approved", "deploy.freeze_overridden", "deploy.rejected"} {
		if !slices.ContainsFunc(evs, func(e *store.Event) bool { return e.Kind == kind && e.DeploymentID != nil }) {
			t.Errorf("no %s event", kind)
		}
	}
}
