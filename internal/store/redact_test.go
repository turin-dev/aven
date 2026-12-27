package store

import (
	"context"
	"testing"
)

// The assistant's redaction reads old values from deployment rows, which are encrypted at rest.
// Reading them as plain JSON would find nothing and silently send old secrets to the model.
func TestRecentDeploymentVariablesReadsEncryptedColumns(t *testing.T) {
	s, ctx := openTestStore(t), context.Background()
	s.SetSecretBox(testBox(t, 1))
	p := &Project{Name: "acme"}
	env, err := s.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{ProjectID: p.ID, Name: "web", SourceType: "image"}
	if err := s.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &Instance{ServiceID: svc.ID, EnvironmentID: env.ID}
	if err := s.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		d := &Deployment{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID, Status: DepLive, Trigger: "manual",
			VarsRaw: map[string]string{"API_KEY": "old-secret"}, Env: map[string]string{"API_KEY": "old-secret", "AVEN_DEPLOYMENT_ID": NewID("dep")}}
		if err := s.CreateDeployment(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.RecentDeploymentVariables(ctx, in.EnvironmentID, 20, "")
	if err != nil || len(got) != 1 || got[0].Raw["API_KEY"] != "old-secret" || got[0].Env["API_KEY"] != "old-secret" {
		t.Fatalf("%+v %v", got, err)
	}
	s.SetSecretBox(testBox(t, 2))
	if got, err := s.RecentDeploymentVariables(ctx, in.EnvironmentID, 20, ""); err == nil {
		t.Fatalf("unreadable variables must be an error, got %+v", got)
	}
}
