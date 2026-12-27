package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/turin-dev/aven/internal/secret"
)

// migrateServerBackups는 제어 평면(aven.db와 키 파일) 원격 백업의 실행 기록을 만든다. 일정은 settings KV에 있다.
func migrateServerBackups(ctx context.Context, tx *Store) error {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS server_backups (
			id TEXT PRIMARY KEY,
			status TEXT NOT NULL,
			trigger TEXT NOT NULL,
			destination_id TEXT NOT NULL,
			object_key TEXT NOT NULL DEFAULT '',
			key_mode TEXT NOT NULL,
			master_key_id TEXT NOT NULL DEFAULT '',
			sha256 TEXT NOT NULL DEFAULT '',
			size_bytes INTEGER NOT NULL DEFAULT 0,
			files TEXT NOT NULL DEFAULT '[]',
			warning TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			finished_at TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS server_backups_created ON server_backups(created_at DESC)`,
	} {
		if _, err := tx.q.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// ServerBackup은 제어 평면 백업 한 번의 기록이다.
type ServerBackup struct {
	ID            string     `json:"id"`
	Status        string     `json:"status"`  // running | done | failed
	Trigger       string     `json:"trigger"` // schedule | manual
	DestinationID string     `json:"destination_id"`
	ObjectKey     string     `json:"object_key"` // 목적지 접두어를 뺀 키
	KeyMode       string     `json:"key_mode"`
	MasterKeyID   string     `json:"master_key_id"`
	SHA256        string     `json:"sha256"`
	SizeBytes     int64      `json:"size_bytes"`
	Files         []string   `json:"files"`
	Warning       string     `json:"warning"`
	Error         string     `json:"error"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at"`
}

const serverBackupCols = `id, status, trigger, destination_id, object_key, key_mode, master_key_id, sha256, size_bytes, files, warning, error, created_at, finished_at`

func scanServerBackup(r scanner) (*ServerBackup, error) {
	var b ServerBackup
	var files, created string
	var fin sql.NullString
	if err := r.Scan(&b.ID, &b.Status, &b.Trigger, &b.DestinationID, &b.ObjectKey, &b.KeyMode, &b.MasterKeyID, &b.SHA256, &b.SizeBytes,
		&files, &b.Warning, &b.Error, &created, &fin); err != nil {
		return nil, notFound(err)
	}
	json.Unmarshal([]byte(files), &b.Files)
	if b.Files == nil {
		b.Files = []string{}
	}
	b.CreatedAt, b.FinishedAt = parseTS(created), parseNullTS(fin)
	return &b, nil
}

// CreateServerBackup은 기록을 만든다. ID와 CreatedAt은 비어 있으면 채운다(객체 키에 쓰므로 호출자가 먼저 정할 수 있다).
func (s *Store) CreateServerBackup(ctx context.Context, b *ServerBackup) error {
	if b.ID == "" {
		b.ID = NewID("sbk")
	}
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now().UTC()
	}
	if b.Files == nil {
		b.Files = []string{}
	}
	_, err := s.q.ExecContext(ctx, `INSERT INTO server_backups (`+serverBackupCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		b.ID, b.Status, b.Trigger, b.DestinationID, b.ObjectKey, b.KeyMode, b.MasterKeyID, b.SHA256, b.SizeBytes, jsonStr(b.Files), b.Warning, b.Error,
		ts(b.CreatedAt), nullTS(b.FinishedAt))
	return err
}

func (s *Store) UpdateServerBackup(ctx context.Context, b *ServerBackup) error {
	return affected(s.q.ExecContext(ctx, `UPDATE server_backups SET status=?, sha256=?, size_bytes=?, files=?, warning=?, error=?, finished_at=? WHERE id=?`,
		b.Status, b.SHA256, b.SizeBytes, jsonStr(b.Files), b.Warning, b.Error, nullTS(b.FinishedAt), b.ID))
}

func (s *Store) GetServerBackup(ctx context.Context, id string) (*ServerBackup, error) {
	return scanServerBackup(s.q.QueryRowContext(ctx, `SELECT `+serverBackupCols+` FROM server_backups WHERE id=?`, id))
}

// ListServerBackups는 모든 기록을 최신순으로 돌려준다(보관 개수로 정리하므로 많지 않다).
func (s *Store) ListServerBackups(ctx context.Context) ([]*ServerBackup, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+serverBackupCols+` FROM server_backups ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ServerBackup{}
	for rows.Next() {
		b, err := scanServerBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) DeleteServerBackup(ctx context.Context, id string) error {
	return affected(s.q.ExecContext(ctx, `DELETE FROM server_backups WHERE id=?`, id))
}

func (s *Store) CountServerBackupsOnDestination(ctx context.Context, destID string) (int, error) {
	var n int
	err := s.q.QueryRowContext(ctx, `SELECT count(*) FROM server_backups WHERE destination_id=? AND status<>'failed'`, destID).Scan(&n)
	return n, err
}

// FailRunningServerBackups는 서버가 멈추면서 끝나지 못한 기록을 실패로 바꾼다(시작할 때).
func (s *Store) FailRunningServerBackups(ctx context.Context) error {
	_, err := s.q.ExecContext(ctx, `UPDATE server_backups SET status='failed', error='server restarted during backup', finished_at=? WHERE status='running'`, ts(time.Now()))
	return err
}

// SecretBox는 이 Store가 비밀값에 쓰는 Box다(SetSecretBox 전이면 nil).
func (s *Store) SecretBox() *secret.Box { return *s.box }

// ---------------- 스냅숏 ----------------

// SchemaVersion은 이 바이너리가 아는 스키마 버전이다.
func SchemaVersion() int { return len(migrations) }

// SnapshotTo는 BackupTo처럼 일관된 사본을 쓰되 별도 커넥션을 쓴다. Store의 커넥션은 하나뿐이라 BackupTo가 도는 동안
// 다른 쿼리가 모두 기다린다. WAL에서는 따로 연 읽기 커넥션이 쓰기를 막지 않으므로 정기 백업은 이것을 쓴다.
func (s *Store) SnapshotTo(ctx context.Context, path string) error {
	var seq int
	var name, file string
	if err := s.q.QueryRowContext(ctx, `SELECT seq, name, file FROM pragma_database_list WHERE name='main'`).Scan(&seq, &name, &file); err != nil {
		return err
	}
	if file == "" {
		return errors.New("the database has no file")
	}
	db, err := sql.Open("sqlite", "file:"+uriPath(file)+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

var (
	// ErrSnapshotDamaged는 SQLite 무결성 검사를 통과하지 못한 파일이다.
	ErrSnapshotDamaged = errors.New("the database snapshot is damaged")
	// ErrSnapshotNewer는 이 바이너리보다 새 버전의 Aven이 만든 DB다.
	ErrSnapshotNewer = errors.New("the database was written by a newer Aven version")
	// ErrSnapshotKey는 DB의 비밀값이 이 마스터 키로 열리지 않을 때다.
	ErrSnapshotKey = errors.New("the secrets in the database do not open with this master.key")
	// ErrSnapshotValues는 DB와 키는 맞지만 읽을 수 없는 변수 값이 있을 때다. 나머지는 복원할 수 있다.
	ErrSnapshotValues = errors.New("the database holds stored variables that cannot be decrypted")
	// ErrDatabaseInUse는 다른 프로세스(실행 중인 aven-server)가 DB를 열고 있을 때다.
	ErrDatabaseInUse = errors.New("the database is in use by another process")
)

// InspectSnapshot은 실행 중이 아닌 DB 파일을 고치지 않고 확인하고 스키마 버전을 돌려준다: 무결성(full이면 색인까지),
// 스키마 버전, 그리고 키 확인 값과 백업 목적지의 secret key가 box로 열리는지. full이면 암호화된 변수도 모두 열어 보고,
// 열리지 않는 값이 있으면 버전과 함께 ErrSnapshotValues를 돌려준다. 마이그레이션은 하지 않는다.
func InspectSnapshot(ctx context.Context, path string, box *secret.Box, full bool) (int, error) {
	db, err := sql.Open("sqlite", "file:"+uriPath(path)+"?mode=ro&immutable=1")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	check := "quick_check"
	if full {
		check = "integrity_check"
	}
	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA "+check+"(1)").Scan(&res); err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, fmt.Errorf("%w: %v", ErrSnapshotDamaged, err)
	}
	if res != "ok" {
		return 0, fmt.Errorf("%w: %s", ErrSnapshotDamaged, res)
	}
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&raw); err != nil {
		return 0, fmt.Errorf("%w: not an Aven database: %v", ErrSnapshotDamaged, err)
	}
	version, _, err := parseSchemaVersion(raw) // 변수를 암호화한 DB에는 버전 뒤에 문장이 붙어 있다
	if err != nil {
		return 0, fmt.Errorf("%w: not an Aven database: %v", ErrSnapshotDamaged, err)
	}
	if version > SchemaVersion() {
		return version, fmt.Errorf("%w (schema %d, this binary knows %d)", ErrSnapshotNewer, version, SchemaVersion())
	}
	if box == nil {
		return version, nil
	}
	// 변수를 암호화하기 전의 DB에는 이 표가 없을 수 있다.
	if s := (&Store{db: db, q: db, box: &box}); s.tableExists(ctx, "variable_encryption") {
		if err := s.CheckMasterKey(ctx); errors.Is(err, ErrVariablesUnreadable) {
			return version, ErrSnapshotKey
		} else if err != nil {
			return version, err
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT config FROM backup_destinations`)
	if err != nil {
		return version, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return version, err
		}
		var c destConfig
		if json.Unmarshal([]byte(raw), &c) != nil || !strings.HasPrefix(c.SecretKey, secret.Prefix) {
			continue
		}
		if _, _, err := box.Open(c.SecretKey); err != nil {
			return version, ErrSnapshotKey
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil || !full {
		return version, err
	}
	return version, (&Store{db: db, q: db, box: &box}).checkSealedValues(ctx)
}

// checkSealedValues는 변수가 든 모든 열의 암호화된 값이 열리는지 본다. 오류에는 값을 넣지 않고 위치만 넣는다.
func (s *Store) checkSealedValues(ctx context.Context) error {
	if !s.tableExists(ctx, "variable_encryption") {
		return nil
	}
	if encrypted, err := s.VariablesEncrypted(ctx); err != nil || !encrypted {
		return err
	}
	var bad []string
	count := 0
	for _, c := range variableColumns {
		for _, col := range c.cols {
			rows, err := s.q.QueryContext(ctx, "SELECT "+strings.Join(c.keys, "||'/'||")+", "+col+" FROM "+c.table+
				" WHERE substr("+col+",1,"+strconv.Itoa(len(secret.Prefix))+")=?", secret.Prefix)
			if err != nil {
				return err
			}
			for rows.Next() {
				var key, v string
				if err := rows.Scan(&key, &v); err != nil {
					rows.Close()
					return err
				}
				if _, err := s.openVars(c.table, v); err != nil {
					if count++; count <= 5 {
						bad = append(bad, c.table+"."+col+" of "+key)
					}
				}
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				return err
			}
		}
	}
	if count > 0 {
		return fmt.Errorf("%w: %d values, for example %s", ErrSnapshotValues, count, strings.Join(bad, ", "))
	}
	return nil
}

// CheckDatabaseUnused는 path의 DB를 연 다른 프로세스가 있으면 ErrDatabaseInUse다. WAL로 연 커넥션은 닫을 때까지
// 파일에 shared 잠금을 잡고 있으므로 독점 잠금을 잡아 보면 안다(잠금 파일을 모르는 옛 버전의 서버도 알아챈다).
func CheckDatabaseUnused(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+uriPath(path)+"?mode=rw&_pragma=busy_timeout(1000)&_pragma=locking_mode(EXCLUSIVE)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	c, err := db.Conn(ctx)
	if err == nil {
		defer c.Close()
		if _, err = c.ExecContext(ctx, `BEGIN EXCLUSIVE`); err == nil {
			_, err = c.ExecContext(ctx, `ROLLBACK`)
		}
	}
	var se *sqlite.Error
	if errors.As(err, &se) && (se.Code()&0xff == 5 || se.Code()&0xff == 6) { // SQLITE_BUSY, SQLITE_LOCKED
		return ErrDatabaseInUse
	}
	return err
}

// MarkServerRestored는 복원할 DB 파일(실행 중이 아닌)에 복원 사실을 남긴다: settings[key]=value, 감사 기록,
// 그리고 백업하던 순간의 running 기록 정리. 마이그레이션은 하지 않는다(서버가 시작할 때 한다).
func MarkServerRestored(ctx context.Context, path, key, value string, a *AuditEntry) error {
	db, err := sql.Open("sqlite", "file:"+uriPath(path)+"?mode=rw&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	s := &Store{db: db, q: db, box: new(*secret.Box)}
	return s.Tx(ctx, func(tx *Store) error {
		if err := tx.SetSetting(ctx, key, value); err != nil {
			return err
		}
		if tx.tableExists(ctx, "server_backups") {
			if err := tx.FailRunningServerBackups(ctx); err != nil {
				return err
			}
		}
		return tx.CreateAudit(ctx, a)
	})
}
