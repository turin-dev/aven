// Package storetest opens test stores from a database that is migrated once per test binary.
// Migrating an empty database takes about 2.5s under -race (the SQLite driver is pure Go and gets instrumented),
// while copying an already migrated file and opening it takes about 60ms.
package storetest

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/turin-dev/aven/internal/store"
)

var migratedDB = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "aven-storetest-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "aven.db")
	st, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	// Closing the last connection checkpoints the WAL, so the main file holds the whole schema.
	if err := st.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// Open returns a store backed by a fresh copy of the migrated database in t.TempDir().
// It behaves like store.Open on a new path, except that every copy shares the default project's ID. The caller closes it.
func Open(t testing.TB) (*store.Store, error) {
	data, err := migratedDB()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(t.TempDir(), "aven.db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, err
	}
	return store.Open(path)
}
