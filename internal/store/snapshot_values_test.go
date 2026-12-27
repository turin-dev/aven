package store

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/secret"
)

func TestInspectSnapshotReadsEverySealedValue(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s, err := Open(filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	box, err := secret.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	s.SetSecretBox(box)
	if err := s.EncryptVariables(ctx, dir, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	env, err := s.CreateProject(ctx, &Project{Name: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSharedVars(ctx, env.ID, map[string]string{"A": "b"}); err != nil {
		t.Fatal(err)
	}
	inspect := func(name string, full bool) error {
		path := filepath.Join(dir, name)
		if err := s.SnapshotTo(ctx, path); err != nil {
			t.Fatal(err)
		}
		_, err := InspectSnapshot(ctx, path, box, full)
		return err
	}
	if err := inspect("good.db", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE shared_variables SET data=?", secret.Prefix+"AAAA"); err != nil {
		t.Fatal(err)
	}
	if err := inspect("quick.db", false); err != nil {
		t.Errorf("quick check: %v", err)
	}
	if err := inspect("bad.db", true); !errors.Is(err, ErrSnapshotValues) || !strings.Contains(err.Error(), "shared_variables.data of "+env.ID) {
		t.Errorf("full check: %v", err)
	}
}
