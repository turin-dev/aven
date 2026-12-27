package deploy

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/logbook"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/secret"
	"github.com/turin-dev/aven/internal/store"
)

func (f *gateFixture) sharedRef(value string) {
	f.t.Helper()
	in, err := f.st.GetInstance(f.ctx, f.in.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	in.Variables = map[string]string{"URL": "${{shared.HOST}}"}
	if err := f.st.UpdateInstanceConfig(f.ctx, in); err != nil {
		f.t.Fatal(err)
	}
	f.shared(value)
}

func (f *gateFixture) shared(value string) {
	f.t.Helper()
	if err := f.st.SetSharedVars(f.ctx, f.env.ID, map[string]string{"HOST": value}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *gateFixture) box(b byte) {
	f.t.Helper()
	box, err := secret.NewBox(bytes.Repeat([]byte{b}, 32))
	if err != nil {
		f.t.Fatal(err)
	}
	f.st.SetSecretBox(box)
}

// References are resolved after the build, so a change made while an approved deployment is building must not go live.
func TestApprovedReferencesCannotChangeDuringBuild(t *testing.T) {
	for _, change := range []bool{false, true} {
		f := newGateFixture(t)
		f.box(1)
		f.sharedRef("reviewed")
		f.protect(true)
		d := f.enqueue(EnqueueOpts{Trigger: "manual"})
		if err := f.approve(d.ID); err != nil {
			t.Fatal(err)
		}
		f.m.StatusHook = func(cur store.Deployment) {
			if change && cur.ID == d.ID && cur.Status == store.DepInitializing {
				f.shared("nobody approved this")
			}
		}
		f.m.execute(d.ID)
		got := f.get(d.ID)
		if !change && (got.Status != store.DepLive || got.Env["URL"] != "reviewed") {
			t.Fatalf("unchanged: %s %v %v", got.Status, got.Error, got.Env)
		}
		if change && (got.Status != store.DepFailed || got.Error == nil || *got.Error != errReferencesChanged.Error() || len(f.local.names()) != 0) {
			t.Fatalf("changed: %s %v %v", got.Status, got.Error, got.Env)
		}
	}
}

// deploy.region re-creates the deployment on another node and inherits the approval.
func TestRegionMoveChecksApprovedReferences(t *testing.T) {
	f := newGateFixture(t)
	f.sharedRef("reviewed")
	f.protect(true)
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	if err := f.approve(d.ID); err != nil {
		t.Fatal(err)
	}
	f.shared("nobody approved this")
	tg, err := f.m.Load(f.ctx, f.in.ID)
	if err != nil {
		t.Fatal(err)
	}
	queued := len(f.queued)
	if err := f.m.applyRegion(f.ctx, tg, f.get(d.ID), &logbook.Book{}, "remote"); err != errReferencesChanged {
		t.Fatalf("move: %v", err)
	}
	if in, _ := f.st.GetInstance(f.ctx, f.in.ID); in.NodeID != store.LocalNodeID || len(f.queued) != queued {
		t.Fatalf("moved to %s, queued %v", in.NodeID, f.queued)
	}
}

// A failover rewires variables while its deployments are queued. Stopping there would leave the database down.
func TestOperationIsNotStoppedHalfway(t *testing.T) {
	for _, approval := range []bool{true, false} {
		f := newGateFixture(t)
		f.sharedRef("old-primary")
		f.protect(approval)
		d := f.enqueue(EnqueueOpts{Trigger: "ha.promote", Operation: true})
		f.protect(true, frozenNow())
		f.shared("new-primary")
		f.m.execute(d.ID)
		if got := f.get(d.ID); got.Status != store.DepLive || got.Env["URL"] != "new-primary" {
			t.Fatalf("approval=%v: %s %v %v", approval, got.Status, got.Gate.WaitingFor, got.Error)
		}
	}
}

// Two requests at once: each lists the waiting deployments after both were created. The newest must survive.
func TestConcurrentWaitingDeploymentsKeepTheNewest(t *testing.T) {
	f := newGateFixture(t)
	f.protect(true)
	older := f.enqueue(EnqueueOpts{Trigger: "manual"})
	newer := f.enqueue(EnqueueOpts{Trigger: "manual"})
	f.m.supersedeWaiting(f.ctx, older)
	f.want(newer.ID, store.DepWaiting, store.WaitApproval)
	f.want(older.ID, store.DepRemoved)
}

func TestUnreadableDeploymentDoesNotBlockOthers(t *testing.T) {
	f := newGateFixture(t)
	f.box(1)
	first := f.in
	svc := &store.Service{ProjectID: f.svc.ProjectID, Name: "broken", SourceType: "image"}
	if err := f.st.CreateService(f.ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &store.Instance{ServiceID: svc.ID, EnvironmentID: f.env.ID}
	if err := f.st.CreateInstance(f.ctx, in); err != nil {
		t.Fatal(err)
	}
	f.box(2)
	bad := &store.Deployment{ServiceID: svc.ID, EnvironmentID: f.env.ID, InstanceID: in.ID, Trigger: "manual", Status: store.DepWaiting, VarsRaw: map[string]string{"A": "b"}}
	if err := f.st.CreateDeployment(f.ctx, bad); err != nil {
		t.Fatal(err)
	}
	f.box(1)
	f.in = first
	f.protect(false, frozenNow())
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	f.protect(false)
	f.m.GateOnce(f.ctx)
	f.want(d.ID, store.DepQueued)
	if ids, err := f.st.ListWaitingIDs(f.ctx); err != nil || len(ids) != 1 || ids[0] != bad.ID {
		t.Fatalf("the unreadable deployment must stay waiting: %v %v", ids, err)
	}
}

// Not being able to read the instance is not a reason to skip the holds.
func TestStartFailsClosedWhenInstanceIsUnreadable(t *testing.T) {
	f := newGateFixture(t)
	f.box(1)
	d := f.enqueue(EnqueueOpts{Trigger: "manual"})
	in, _ := f.st.GetInstance(f.ctx, f.in.ID)
	f.box(2)
	in.Variables = map[string]string{"A": "b"}
	if err := f.st.UpdateInstanceConfig(f.ctx, in); err != nil {
		t.Fatal(err)
	}
	f.box(1)
	if f.m.startable(f.ctx, d) {
		t.Fatal("started without checking the holds")
	}
}

// The release checks the source that will be built, not what the service is configured to use by then.
func TestReleaseChecksTheSnapshotSource(t *testing.T) {
	f := newGateFixture(t)
	f.repo()
	f.protect(true)
	d := f.enqueue(EnqueueOpts{Trigger: "manual"}) // github.com/acme/app
	if err := f.st.SetAccessControlSettings(f.ctx, &store.AccessControlSettings{RestrictDeploymentSources: true, ApprovedGitHubOrgs: []string{"trusted"}}); err != nil {
		t.Fatal(err)
	}
	in, _ := f.st.GetInstance(f.ctx, f.in.ID)
	repo := "https://github.com/trusted/app"
	in.RepoURL = &repo
	if err := f.st.UpdateInstanceConfig(f.ctx, in); err != nil {
		t.Fatal(err)
	}
	if err := f.approve(d.ID); err == nil || !strings.Contains(err.Error(), "acme") {
		t.Fatalf("approved a source that is no longer allowed: %v", err)
	}
	if len(f.queued) != 0 {
		t.Fatal("queued")
	}
}

// A waiting deployment outlives a restart, so it must never exist without its image update.
func TestImageUpdateLinkIsAtomic(t *testing.T) {
	f := newGateFixture(t)
	f.protect(true)
	in, _ := f.st.GetInstance(context.Background(), f.in.ID)
	if _, err := f.m.Enqueue(f.ctx, in, EnqueueOpts{Trigger: "image_update", ImageUpdateID: "missing"}); err == nil {
		t.Fatal("enqueued without an image update")
	}
	if deps, err := f.st.ListDeployments(f.ctx, in.ID, 10); err != nil || len(deps) != 0 {
		t.Fatalf("deployment left behind: %v %v", deps, err)
	}
}

// Waiting GitLab and Gitea deployments continue after a restart, from the stored runs alone.
func TestForgeCIContinuesAfterRestart(t *testing.T) {
	for _, provider := range []string{store.GitProviderGitLab, store.GitProviderGitea} {
		f := newGateFixture(t)
		f.repo()
		in, _ := f.st.GetInstance(f.ctx, f.in.ID)
		repo := "ssh://git@git.example.com:22/acme/app.git"
		in.RepoURL = &repo
		if err := f.st.UpdateInstanceConfig(f.ctx, in); err != nil {
			t.Fatal(err)
		}
		d := f.enqueue(EnqueueOpts{Trigger: provider, Status: store.DepWaiting, Commit: &node.Commit{SHA: shaA}})
		m2 := &Manager{Store: f.st, Agents: f.m.Agents, Logs: f.m.Logs, Log: f.m.Log, Cfg: f.m.Cfg, localDrv: f.m.localDrv, localProxy: f.m.localProxy, Dispatch: f.m.Dispatch,
			GitHubHTTP: &http.Client{Transport: ghAPI(func(http.ResponseWriter, *http.Request) { t.Error("GitHub API used") })}}
		if err := m2.Init(f.ctx); err != nil {
			t.Fatal(err)
		}
		m2.GateOnce(f.ctx) // records that CI was checked just now
		f.want(d.ID, store.DepWaiting, store.WaitCI)
		run := store.CIRun{Repo: ForgeCIRepo(f.svc.ProjectID, provider, "https://git.example.com/acme/app"), SHA: shaA, Kind: store.CIPipeline, RunID: 1, Status: "completed", Conclusion: "success"}
		if err := f.st.SaveCIRun(f.ctx, &run); err != nil {
			t.Fatal(err)
		}
		m2.GateOnce(f.ctx)
		got := f.want(d.ID, store.DepQueued)
		if pin, err := checkoutSHA(got); err != nil || pin != shaA {
			t.Fatalf("%s pin %q %v", provider, pin, err)
		}
	}
}

func TestApprovedSHA256CommitIsPinned(t *testing.T) {
	f := newGateFixture(t)
	f.repo()
	f.protect(true)
	f.head = strings.Repeat("c", 64)
	d := f.enqueue(EnqueueOpts{Trigger: TriggerWebhook})
	if err := f.approve(d.ID); err != nil {
		t.Fatal(err)
	}
	if pin, err := f.m.gatePin(f.ctx, f.want(d.ID, store.DepQueued), ""); err != nil || pin != f.head {
		t.Fatalf("clone pin %q %v", pin, err)
	}
}
