package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/secret"
)

func TestGitConnectionSecretsAndCascade(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "g.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	box, err := secret.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	s.SetSecretBox(box)
	p := &Project{Name: "p"}
	env, err := s.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	c := &GitConnection{ProjectID: p.ID, Provider: GitProviderGitea, BaseURL: "https://git.example.com"}
	if err := s.CreateGitConnection(ctx, c, "hook-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateGitConnection(ctx, &GitConnection{ProjectID: p.ID, Provider: GitProviderGitea, BaseURL: c.BaseURL}, "x"); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate: %v", err)
	}
	check := func(want string) {
		t.Helper()
		var raw string
		if err := s.q.QueryRowContext(ctx, `SELECT secret FROM git_connections WHERE id=?`, c.ID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, want) || !strings.HasPrefix(raw, "enc:v1:") {
			t.Errorf("secret stored as %q", raw)
		}
		got, err := s.GetGitConnection(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if v, err := s.GitConnectionSecret(got); err != nil || v != want {
			t.Errorf("unsealed %q, %v", v, err)
		}
	}
	check("hook-secret")
	if err := s.RotateGitConnectionSecret(ctx, c.ID, "rotated-secret"); err != nil {
		t.Fatal(err)
	}
	check("rotated-secret")

	for i, want := range []bool{true, false} {
		if ok, err := s.ClaimGitDelivery(ctx, c.ID, "k"); err != nil || ok != want {
			t.Errorf("claim %d: %v %v", i, ok, err)
		}
	}
	if err := s.ReleaseGitDelivery(ctx, c.ID, "k"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ClaimGitDelivery(ctx, c.ID, "k"); !ok {
		t.Error("released delivery can't be claimed again")
	}
	// 보관 기간이 지난 기록은 다음 전달 때 지운다.
	if _, err := s.q.ExecContext(ctx, `UPDATE git_webhook_deliveries SET created_at='2000-01-01T00:00:00.000000000Z'`); err != nil {
		t.Fatal(err)
	}
	s.ClaimGitDelivery(ctx, c.ID, "k2")
	var n int
	s.q.QueryRowContext(ctx, `SELECT count(*) FROM git_webhook_deliveries`).Scan(&n)
	if n != 1 {
		t.Errorf("%d delivery records after pruning", n)
	}

	svc := &Service{ProjectID: p.ID, Name: "web", SourceType: "repo"}
	if err := s.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &Instance{ServiceID: svc.ID, EnvironmentID: env.ID}
	if err := s.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateDeployHook(ctx, &DeployHook{InstanceID: in.ID}, "hash"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateDeployHook(ctx, &DeployHook{InstanceID: in.ID}, "hash2"); !errors.Is(err, ErrConflict) {
		t.Errorf("second hook: %v", err)
	}
	if err := s.DeleteService(ctx, svc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDeployHookByHash(ctx, "hash"); !errors.Is(err, ErrNotFound) {
		t.Errorf("hook outlived its service: %v", err)
	}
	if err := s.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetGitConnection(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("connection outlived its project: %v", err)
	}
}
