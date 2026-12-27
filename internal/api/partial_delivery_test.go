package api

import (
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
)

// 서비스 하나만 배포하지 못한 전달은 원인을 고친 뒤 다시 보내면 그 서비스만 배포한다.
func TestForgeRedeliveryDeploysOnlyBlockedServices(t *testing.T) {
	f := newForgeFixture(t)
	if err := f.st.CreateJoinToken(f.ctx, "h", "remote", time.Now().Add(time.Hour), store.NodeTraits{}); err != nil {
		t.Fatal(err)
	}
	n, err := f.st.ConsumeJoinToken(f.ctx, "h", "")
	if err != nil {
		t.Fatal(err)
	}
	schedulable := func(v bool) {
		t.Helper()
		cur, err := f.st.GetNode(f.ctx, n.ID)
		if err != nil {
			t.Fatal(err)
		}
		cur.Schedulable = v
		if err := f.st.UpdateNode(f.ctx, cur); err != nil {
			t.Fatal(err)
		}
	}
	schedulable(false)
	const repo = "https://git.example.com/acme/app"
	one := f.service(f.p.ID, f.env.ID, "one", repo, nil)
	two := f.service(f.p.ID, f.env.ID, "two", repo, func(in *store.Instance) { in.NodeID = n.ID })
	c := f.connect(store.GitProviderGitea, "https://git.example.com", "")
	push := giteaPush("acme/app", "main", sha('a'), sha('b'))
	if _, r := f.send(c, "push", push); len(r.Deployments) != 1 || len(r.Blocked) != 1 {
		t.Fatalf("first delivery: %+v", r)
	}
	schedulable(true)
	if _, r := f.send(c, "push", push); r.Result != deliveryDeployed || len(r.Deployments) != 1 {
		t.Errorf("redelivery: %+v", r)
	}
	if _, r := f.send(c, "push", push); r.Result != deliveryDuplicate {
		t.Errorf("third delivery: %+v", r)
	}
	for _, in := range []*store.Instance{one, two} {
		if ds, err := f.st.ListDeployments(f.ctx, in.ID, 10); err != nil || len(ds) != 1 {
			t.Errorf("%s: %d deployments, %v", in.ID, len(ds), err)
		}
	}
}

func TestApprovalShowsFunctionCodeChange(t *testing.T) {
	f := newForgeFixture(t)
	sv := &store.Service{ProjectID: f.p.ID, Name: "fn", SourceType: "function"}
	if err := f.st.CreateService(f.ctx, sv); err != nil {
		t.Fatal(err)
	}
	in := &store.Instance{ServiceID: sv.ID, EnvironmentID: f.env.ID}
	if err := f.st.CreateInstance(f.ctx, in); err != nil {
		t.Fatal(err)
	}
	enqueue := func(code string) *store.Deployment {
		t.Helper()
		if _, err := f.st.SetFunctionCode(f.ctx, in.ID, code); err != nil {
			t.Fatal(err)
		}
		d, err := f.srv.Deploy.Enqueue(f.ctx, in, deploy.EnqueueOpts{Trigger: "manual"})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	live := enqueue("v1")
	if err := f.st.SetInstanceStatus(f.ctx, in.ID, store.InstOnline, &live.ID); err != nil {
		t.Fatal(err)
	}
	changes := func(d *store.Deployment) []string {
		t.Helper()
		v, err := f.srv.viewApproval(f.ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		return v.Changes
	}
	next := enqueue("v2")
	// 편집 중인 코드가 아니라 배포에 고정된 코드를 비교한다.
	if _, err := f.st.SetFunctionCode(f.ctx, in.ID, "v1"); err != nil {
		t.Fatal(err)
	}
	if got := changes(next); len(got) != 1 || got[0] != PendingFunctionCode {
		t.Errorf("changed code: %v", got)
	}
	if got := changes(enqueue("v1")); len(got) != 0 {
		t.Errorf("same code: %v", got)
	}
}
