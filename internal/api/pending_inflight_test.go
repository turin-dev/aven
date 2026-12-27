package api

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

// While a deploy that carries the saved changes is still running, they are no longer "pending":
// the staged-changes bar used to stay up ("saved, not deployed") for the whole build.
func TestPendingChangesCountInFlightDeploy(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	s := &Server{Store: st, SessionKey: make([]byte, 32), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	p := &store.Project{Name: "app"}
	env, err := st.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	svc := &store.Service{ProjectID: p.ID, Name: "web", SourceType: "image"}
	if err := st.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &store.Instance{ServiceID: svc.ID, EnvironmentID: env.ID}
	if err := st.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	in, _ = st.GetInstanceFor(ctx, svc.ID, env.ID)
	live := &store.Deployment{ServiceID: svc.ID, EnvironmentID: env.ID, InstanceID: in.ID, Status: store.DepLive, Trigger: "manual",
		ReqSpec: in.Spec, VarsRaw: map[string]string{}}
	if err := st.CreateDeployment(ctx, live); err != nil {
		t.Fatal(err)
	}
	st.SetInstanceStatus(ctx, in.ID, "online", &live.ID)
	in.Variables = map[string]string{"DATABASE_URL": "${{postgres.DATABASE_URL}}"}
	if err := st.UpdateInstanceConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	in, _ = st.GetInstanceFor(ctx, svc.ID, env.ID)
	if pc := s.instanceView(ctx, svc, env, in).PendingChanges; len(pc) != 1 {
		t.Fatalf("saved change before deploying: %v", pc)
	}
	time.Sleep(10 * time.Millisecond) // created_at orders the deployments
	building := &store.Deployment{ServiceID: svc.ID, EnvironmentID: env.ID, InstanceID: in.ID, Status: store.DepBuilding, Trigger: "variables",
		ReqSpec: in.Spec, VarsRaw: in.Variables}
	if err := st.CreateDeployment(ctx, building); err != nil {
		t.Fatal(err)
	}
	if pc := s.instanceView(ctx, svc, env, in).PendingChanges; len(pc) != 0 {
		t.Fatalf("changes still pending while their deploy builds: %v", pc)
	}
	st.SetDeploymentStatus(ctx, building.ID, store.DepFailed)
	if pc := s.instanceView(ctx, svc, env, in).PendingChanges; len(pc) != 1 {
		t.Fatalf("a failed deploy did not apply the change: %v", pc)
	}
}
