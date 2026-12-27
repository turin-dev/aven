package selfhost

import (
	"path/filepath"

	"github.com/turin-dev/aven/internal/platform"
	"github.com/turin-dev/aven/internal/store"
)

// dbGuard는 새 aven-server가 변수를 암호화한 뒤 healthy가 되지 못했을 때 DB를 암호화 전 사본으로 되돌린다.
// 암호화를 모르는 이전 aven-server는 암호화된 DB로 시작하지 않으므로, DB를 두면 되돌린 서버도 뜨지 못한다.
// 두 서버가 모두 멈춰 있을 때만 쓴다.
type dbGuard struct {
	path, backups string
	plainBefore   bool // 교체 전에는 변수가 평문이었다(이전 서버가 암호화를 모를 수 있다)
}

func newDBGuard(p Paths, logf func(string, ...any)) dbGuard {
	dir := p.withDefaults().DataDir
	g := dbGuard{path: platform.DBPath(dir), backups: filepath.Join(dir, "backups")}
	encrypted, _, err := store.VariablesEncryptedAt(g.path)
	if err != nil {
		logf("WARN: DB의 변수 암호화 상태를 읽지 못했습니다. 되돌리더라도 DB는 바꾸지 않습니다: %v", err)
		return g
	}
	g.plainBefore = !encrypted
	return g
}

// rollback은 교체하는 동안 변수가 암호화됐으면 DB를 암호화 전 사본으로 바꾼다.
func (g dbGuard) rollback(logf func(string, ...any)) {
	if !g.plainBefore {
		return
	}
	encrypted, backup, err := store.VariablesEncryptedAt(g.path)
	if err == nil && !encrypted {
		return
	}
	if err == nil {
		err = store.RestorePreEncryptionBackup(g.path, g.backups, backup)
	}
	if err != nil {
		logf("WARN: DB를 변수 암호화 전 사본으로 되돌리지 못했습니다. 이전 aven-server가 시작하지 않으면 %s의 사본으로 직접 복원하세요(docs/self-hosting.md): %v", g.backups, err)
		return
	}
	logf("새 aven-server가 변수를 암호화했으므로 DB를 암호화 전 사본(%s)으로 되돌렸습니다", backup)
}
