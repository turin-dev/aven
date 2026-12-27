package store

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/turin-dev/aven/internal/secret"
)

// 변수를 암호화한 DB는 schema_version에 문장이 붙는다. 그래도 버전을 읽고, 변수가 이 키로 열리는지 확인한다.
func TestInspectEncryptedSnapshot(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "aven.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	box, other := testBox(t, 1), testBox(t, 2)
	st.SetSecretBox(box)
	if err := st.EncryptVariables(ctx, "", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(dir, "snap.db")
	if err := st.SnapshotTo(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if v, err := InspectSnapshot(ctx, snap, box, true); err != nil || v != SchemaVersion() {
		t.Fatalf("inspect: %d %v", v, err)
	}
	// 백업 목적지가 없어도 다른 키를 알아챈다.
	if _, err := InspectSnapshot(ctx, snap, other, true); !errors.Is(err, ErrSnapshotKey) {
		t.Errorf("other key: %v", err)
	}
	if _, err := st.db.Exec(`UPDATE schema_version SET version=?`, "9999"+sealedVersionNote); err != nil {
		t.Fatal(err)
	}
	newer := filepath.Join(dir, "newer.db")
	if err := st.SnapshotTo(ctx, newer); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectSnapshot(ctx, newer, box, true); !errors.Is(err, ErrSnapshotNewer) {
		t.Errorf("newer schema: %v", err)
	}
}

// 변수 암호화가 생기기 전의 스키마로 만든 DB도 복원하고, 서버가 처음 뜰 때 변수를 암호화할 수 있다.
func TestRestorePreEncryptionSnapshot(t *testing.T) {
	ctx := context.Background()
	path, want := newPlainDB(t)
	st := openAt(t, path)
	if _, err := st.db.Exec(`DROP TABLE variable_encryption; UPDATE schema_version SET version=version-1`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	box := testBox(t, 1)
	if v, err := InspectSnapshot(ctx, path, box, true); err != nil || v != SchemaVersion()-1 {
		t.Fatalf("inspect: %d %v", v, err)
	}
	if err := MarkServerRestored(ctx, path, "k", "v", &AuditEntry{Kind: "x"}); err != nil {
		t.Fatal(err)
	}
	st = openAt(t, path)
	st.SetSecretBox(box)
	if err := st.EncryptVariables(ctx, "", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	checkVariables(t, st, want)
}

func TestSnapshotInspectAndInUse(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	live := filepath.Join(dir, "aven.db")
	st, err := Open(live)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	box, _ := secret.NewBox(make([]byte, 32))
	other, _ := secret.NewBox([]byte("0123456789abcdef0123456789abcdef"))
	st.SetSecretBox(box)
	if err := st.CreateBackupDestination(ctx, &BackupDestination{Name: "d", Type: DestS3, SecretKey: "s"}); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(dir, "snap.db")
	if err := st.SnapshotTo(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if v, err := InspectSnapshot(ctx, snap, box, true); err != nil || v != SchemaVersion() {
		t.Fatalf("inspect: %d %v", v, err)
	}
	if _, err := InspectSnapshot(ctx, snap, other, false); !errors.Is(err, ErrSnapshotKey) {
		t.Errorf("other key: %v", err)
	}
	if err := CheckDatabaseUnused(ctx, live); !errors.Is(err, ErrDatabaseInUse) {
		t.Errorf("open database: %v", err)
	}
	if err := CheckDatabaseUnused(ctx, snap); err != nil {
		t.Errorf("closed database: %v", err)
	}
	if err := MarkServerRestored(ctx, snap, "k", "v", &AuditEntry{Kind: "x"}); err != nil {
		t.Fatal(err)
	}

	newer, err := Open(snap)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := newer.GetSetting(ctx, "k"); err != nil || v != "v" {
		t.Errorf("mark: %q %v", v, err)
	}
	if _, err := newer.db.Exec(`UPDATE schema_version SET version=version+1`); err != nil {
		t.Fatal(err)
	}
	newer.Close()
	if _, err := InspectSnapshot(ctx, snap, box, false); !errors.Is(err, ErrSnapshotNewer) {
		t.Errorf("newer schema: %v", err)
	}
	junk := filepath.Join(dir, "junk.db")
	os.WriteFile(junk, []byte("this is not a database, it is only some text"), 0o600)
	if _, err := InspectSnapshot(ctx, junk, box, false); !errors.Is(err, ErrSnapshotDamaged) {
		t.Errorf("junk: %v", err)
	}
}
