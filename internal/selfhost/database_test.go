package selfhost

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/turin-dev/aven/internal/secret"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

// 새 서버가 변수를 암호화한 뒤 실패하면 이전 서버가 읽을 수 있는 DB로 되돌린다. 암호화하지 않았거나 원래 암호화된 DB는 두고 간다.
func TestDBGuardRollback(t *testing.T) {
	ctx := context.Background()
	logf := func(f string, a ...any) { t.Logf(f, a...) }
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "aven.db")
	seed, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := seed.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	env := ps[0].DefaultEnvironmentID
	if err := seed.SetSharedVars(ctx, env, map[string]string{"A": "before"}); err != nil {
		t.Fatal(err)
	}
	if err := seed.BackupTo(ctx, dbPath); err != nil {
		t.Fatal(err)
	}
	seed.Close()
	encrypted := func() bool {
		t.Helper()
		enc, _, err := store.VariablesEncryptedAt(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		return enc
	}
	newServer := func(value string) {
		t.Helper()
		st, err := store.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		box, err := secret.NewBox(bytes.Repeat([]byte{1}, 32))
		if err != nil {
			t.Fatal(err)
		}
		st.SetSecretBox(box)
		if err := st.EncryptVariables(ctx, filepath.Join(dir, "backups"), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
			t.Fatal(err)
		}
		if err := st.SetSharedVars(ctx, env, map[string]string{"A": value}); err != nil {
			t.Fatal(err)
		}
	}

	g := newDBGuard(Paths{DataDir: dir}, logf)
	g.rollback(logf) // 새 서버가 암호화 전에 실패했다
	if encrypted() {
		t.Fatal("database changed")
	}
	newServer("after")
	if !encrypted() {
		t.Fatal("precondition: encrypted")
	}
	g.rollback(logf)
	if encrypted() {
		t.Fatal("the previous server cannot start with this database")
	}
	old, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	v, err := old.GetSharedVars(ctx, env)
	old.Close()
	if err != nil || v["A"] != "before" {
		t.Fatalf("restored variables: %v %v", v, err)
	}

	// 이전 서버도 암호화를 아는 경우: DB를 되돌리지 않는다.
	newServer("kept")
	newDBGuard(Paths{DataDir: dir}, logf).rollback(logf)
	if !encrypted() {
		t.Fatal("rolled an already encrypted database back")
	}
}

// 변수가 하나도 없던 DB는 암호화 전 사본이 없다. 그래도 되돌린 이전 서버가 시작할 수 있어야 한다.
func TestDBGuardRollbackWithoutVariables(t *testing.T) {
	ctx := context.Background()
	logf := func(f string, a ...any) { t.Logf(f, a...) }
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "aven.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	g := newDBGuard(Paths{DataDir: dir}, logf)
	upgrade := func(vars map[string]string) {
		t.Helper()
		st, err := store.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		box, err := secret.NewBox(bytes.Repeat([]byte{1}, 32))
		if err != nil {
			t.Fatal(err)
		}
		st.SetSecretBox(box)
		if err := st.EncryptVariables(ctx, filepath.Join(dir, "backups"), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
			t.Fatal(err)
		}
		if vars == nil {
			return
		}
		ps, err := st.ListProjects(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetSharedVars(ctx, ps[0].DefaultEnvironmentID, vars); err != nil {
			t.Fatal(err)
		}
	}
	encrypted := func() bool {
		t.Helper()
		enc, _, err := store.VariablesEncryptedAt(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		return enc
	}
	upgrade(nil)
	if !encrypted() {
		t.Fatal("precondition: marked as encrypted")
	}
	g.rollback(logf)
	if encrypted() {
		t.Fatal("the previous server cannot start with this database")
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var version int // 이전 서버는 버전을 정수로 읽는다
	err = db.QueryRow("SELECT version FROM schema_version").Scan(&version)
	db.Close()
	if err != nil || version == 0 {
		t.Fatalf("schema version %d: %v", version, err)
	}

	// 그 사이 암호화된 값이 생겼으면 표시를 지우지 않는다(이전 서버가 빈 변수로 읽는다).
	upgrade(map[string]string{"A": "new"})
	g.rollback(logf)
	if !encrypted() {
		t.Fatal("encrypted values were left without the marker")
	}
}
