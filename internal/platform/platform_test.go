package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAvenEnvironment(t *testing.T) {
	t.Setenv("KEEL_ADMIN_PASSWORD", "old-password")
	t.Setenv("AVEN_ADMIN_PASSWORD", "")
	if got := EnvDefault("ADMIN_PASSWORD", "default"); got != "default" {
		t.Fatalf("empty Aven setting: got %q", got)
	}
	t.Setenv("AVEN_ADMIN_PASSWORD", "new-password")
	if got := EnvFrom(nil, "ADMIN_PASSWORD"); got != "new-password" {
		t.Fatalf("Aven setting: got %q", got)
	}
}

func TestDBPathIgnoresKeelDatabase(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keel.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := DBPath(dir), filepath.Join(dir, "aven.db"); got != want {
		t.Fatalf("DBPath = %q, want %q", got, want)
	}
}
