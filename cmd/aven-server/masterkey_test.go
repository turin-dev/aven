package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/turin-dev/aven/internal/store"
)

func TestLoadMasterKey(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath, keyPath := filepath.Join(dir, "aven.db"), filepath.Join(dir, "master.key")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// First start: the key is created and the variables are encrypted with it.
	if err := loadMasterKey(ctx, st, dir, dbPath); err != nil {
		t.Fatal(err)
	}
	if err := st.EncryptVariables(ctx, filepath.Join(dir, "backups"), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	if err := loadMasterKey(ctx, st, dir, dbPath); err != nil {
		t.Fatalf("restart with the same key: %v", err)
	}
	key, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	// The installer recognizes these failures by this pattern (install-server.sh, hint master-key).
	hint := regexp.MustCompile(`master\.key.*(permission|invalid|decrypt|corrupt)`)

	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if err := loadMasterKey(ctx, st, dir, dbPath); err == nil || !hint.MatchString(err.Error()) {
		t.Fatalf("missing key: %v", err)
	}
	if _, err := os.Stat(keyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a new key was created for a database encrypted with another one")
	}
	other := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	if err := os.WriteFile(keyPath, []byte(other+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadMasterKey(ctx, st, dir, dbPath); !errors.Is(err, store.ErrVariablesUnreadable) || !hint.MatchString(err.Error()) {
		t.Fatalf("wrong key: %v", err)
	}
	if err := os.WriteFile(keyPath, key, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadMasterKey(ctx, st, dir, dbPath); err != nil {
		t.Fatalf("restored key: %v", err)
	}
}
