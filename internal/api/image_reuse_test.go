package api

import (
	"testing"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
)

func TestRedeployIfCurrentRefusesStaleImage(t *testing.T) {
	ctx := t.Context()
	st := testStore(t)
	s := &Server{Store: st, Deploy: &deploy.Manager{Store: st}}
	p := &store.Project{Name: "p"}
	env, err := st.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	svc := &store.Service{ProjectID: p.ID, Name: "web", SourceType: "repo"}
	if err := st.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &store.Instance{ServiceID: svc.ID, EnvironmentID: env.ID}
	if err := st.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	add := func(status store.DeployStatus) *store.Deployment {
		t.Helper()
		d := &store.Deployment{ServiceID: svc.ID, EnvironmentID: env.ID, InstanceID: in.ID, Status: status, Trigger: "manual", Spec: in.Spec, ReqSpec: in.Spec}
		if err := st.CreateDeployment(ctx, d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	check := func(name string, target *store.Deployment, blocked bool) {
		t.Helper()
		reason, err := s.imageReuseBlocked(ctx, in, target)
		if err != nil || (reason != "") != blocked {
			t.Errorf("%s: %q, %v", name, reason, err)
		}
	}
	live := add(store.DepLive)
	check("not the live deployment", live, true)
	in.CurrentDeploymentID = &live.ID
	check("live", live, false)
	in.Variables = map[string]string{"A": "1"}
	check("variables changed", live, false)
	port := 9999
	in.Port = &port
	check("port changed", live, true)
	in.Port = live.ReqSpec.Port
	for _, status := range []store.DeployStatus{store.DepQueued, store.DepWaiting} {
		d := add(status)
		check(string(status), live, true)
		if ok, err := st.TransitionDeployment(ctx, d.ID, status, store.DepCancelled, nil); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	check("the other deployment ended", live, false)
}
