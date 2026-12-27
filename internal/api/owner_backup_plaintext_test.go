package api

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
)

// 변수를 암호화하기 전 사본은 목록에서 평문이 들어 있다고 알린다.
func TestOwnerBackupsMarkPlaintextCopies(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "backups"), 0o700); err != nil {
		t.Fatal(err)
	}
	pre := store.PreEncryptionBackupPrefix + "20261225-000000.000.db"
	for _, name := range []string{pre, "aven-owner-20261225-000001.db"} {
		if err := os.WriteFile(filepath.Join(dir, "backups", name), []byte("copy"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{Deploy: &deploy.Manager{Cfg: deploy.Config{DataDir: dir}}}
	w := httptest.NewRecorder()
	s.listOwnerBackups(w, httptest.NewRequest("GET", "/api/owner/backups", nil))
	list := decodeBody[[]ownerBackup](t, w)
	if w.Code != 200 || len(list) != 2 {
		t.Fatalf("%d %+v", w.Code, list)
	}
	for _, b := range list {
		if b.PlaintextVariables != (b.Name == pre) {
			t.Errorf("%+v", b)
		}
	}
}
