package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/turin-dev/aven/internal/secret"
	"github.com/turin-dev/aven/internal/store"
)

// loadMasterKey attaches AVEN_DATA/master.key to the store. A new key is only created while the database has no
// encrypted variables: after that, a missing or different key stops the server, because running with another key would
// make every variable unreadable and mix two keys in one database. Nothing is written in either case.
func loadMasterKey(ctx context.Context, st *store.Store, dataDir, dbPath string) error {
	path := filepath.Join(dataDir, "master.key")
	encrypted, err := st.VariablesEncrypted(ctx)
	if err != nil {
		return fmt.Errorf("read the variable encryption state: %w", err)
	}
	if encrypted {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("master key %s is missing, cannot decrypt the variables in %s: put back the master.key that belongs to this database (no new key was created)", path, dbPath)
		}
	}
	box, err := secret.LoadOrCreate(path)
	if err != nil {
		return fmt.Errorf("master key: %w", err)
	}
	st.SetSecretBox(box)
	if err := st.CheckMasterKey(ctx); err != nil {
		return fmt.Errorf("master key %s cannot decrypt the variables in %s: put back the master.key that belongs to this database: %w", path, dbPath, err)
	}
	return nil
}
