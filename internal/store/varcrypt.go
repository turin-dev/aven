package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/secret"
)

// 변수 저장 시 암호화. 변수 값이 들어가는 열은 JSON 전체를 마스터 키로 암호화한다(secret.Box, "enc:v1:" 접두어).
// Open은 마스터 키를 모르므로 마이그레이션(migrateVariableEncryption)은 상태 표만 만들고, 서버가 키를 읽은 뒤
// CheckMasterKey와 EncryptVariables를 부른다. 이후의 마이그레이션은 이 열들을 읽거나 쓰면 안 된다(키가 없다).

var (
	// ErrMasterKeyRequired는 암호화된 값이 있는데 마스터 키가 없을 때다.
	ErrMasterKeyRequired = errors.New("the database holds encrypted variables but no master key is loaded")
	// ErrVariablesUnreadable은 암호화된 값을 지금 마스터 키로 복호화할 수 없을 때다. 빈 변수로 바꾸지 않고 항상 이 에러를 낸다.
	ErrVariablesUnreadable = errors.New("cannot decrypt stored variables")
)

// keyCheckPlain을 암호화한 값을 저장해 두고 시작할 때 복호화해 본다(다른 master.key를 바로 알아낸다).
const keyCheckPlain = "aven variable encryption v1"

// PreEncryptionBackupPrefix는 변수를 암호화하기 전에 남기는 DB 사본 파일 이름의 접두어다.
const PreEncryptionBackupPrefix = "aven-pre-encryption-"

// partialBackupSuffix는 아직 암호화를 끝내지 않은 사본에 붙는다. 서버가 도중에 죽어 남은 것은 다음 시작 때 지운다.
const partialBackupSuffix = ".partial"

// maxAutoVacuumBytes보다 큰 DB는 시작할 때 VACUUM하지 않는다. VACUUM은 DB 크기의 두 배쯤 되는 여유 공간을 쓰고
// 그동안 서버가 뜨지 않는다(aven-on-aven은 4분 안에 healthy가 되지 않으면 되돌린다).
const maxAutoVacuumBytes = 512 << 20

// macPrefix는 마스터 키로 HMAC한 해시 앞에 붙는다. 접두어가 없는 값은 (옛) 단순 sha256이다.
const macPrefix = "mac1:"

// variableColumn은 변수 값이 들어가는 열이다. text면 JSON이 아닌 자유 텍스트라, 우연히 접두어로 시작하는 평문일 수 있다.
type variableColumn struct {
	table string
	keys  []string
	cols  []string
	text  bool
}

// variableColumns는 암호화하는 모든 열이다. 변수 값을 담는 열을 새로 만들면 sealVars/openVars로 읽고 쓰고 여기에 넣는다.
var variableColumns = []variableColumn{
	{table: "instances", keys: []string{"id"}, cols: []string{"variables"}},
	{table: "shared_variables", keys: []string{"environment_id"}, cols: []string{"data"}},
	{table: "deployments", keys: []string{"id"}, cols: []string{"vars_raw", "env"}},
	{table: "deployment_gates", keys: []string{"deployment_id"}, cols: []string{"salt"}},          // 승인 지문의 HMAC 키(값을 맞혀 볼 수 있다)
	{table: "ha_clusters", keys: []string{"id"}, cols: []string{"saved"}},                         // 전환 전 root 변수
	{table: "templates", keys: []string{"id"}, cols: []string{"definition"}},                      // 서비스 변수 기본값
	{table: "stack_envs", keys: []string{"stack_id", "environment_id"}, cols: []string{"source"}}, // compose YAML, .env
	{table: "agent_threads", keys: []string{"id"}, cols: []string{"messages"}},                    // set_variables 호출 인자
	{table: "agent_runs", keys: []string{"id"}, cols: []string{"pending"}},                        // 승인 대기 중인 호출
	{table: "agent_runs", keys: []string{"id"}, cols: []string{"response"}, text: true},           // 모델 답변
	{table: "agent_run_events", keys: []string{"run_id", "seq"}, cols: []string{"data"}},          // 답변·승인 요약
}

// migrateVariableEncryption은 변수 암호화 상태 표를 만든다. 값은 마스터 키를 읽은 뒤 EncryptVariables가 암호화한다.
func migrateVariableEncryption(ctx context.Context, tx *Store) error {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS variable_encryption (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			key_check TEXT NOT NULL DEFAULT '',
			backup TEXT NOT NULL DEFAULT '',
			scrub_pending INTEGER NOT NULL DEFAULT 0,
			encrypted_at TEXT
		)`,
		`INSERT OR IGNORE INTO variable_encryption (id) VALUES (1)`,
	} {
		if _, err := tx.q.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// ---------------- schema_version 표시 ----------------

// sealedVersionNote는 변수를 암호화한 DB의 schema_version 뒤에 붙인다. 이 기능이 없는 이전 aven-server는 복호화 못 한 변수를
// 에러 없이 빈 값으로 읽고 그대로 배포하거나 덮어쓴다. 버전을 정수로 읽는 이전 서버는 이 값에서 실패해 시작하지 않고,
// 에러 메시지에 이 문장이 그대로 나온다.
const sealedVersionNote = " (variables are encrypted: this aven-server is too old for this database, use a newer one or restore the pre-upgrade backup)"

func parseSchemaVersion(raw string) (version int, sealed bool, err error) {
	num, _, sealed := strings.Cut(raw, " ")
	version, err = strconv.Atoi(num)
	if err != nil {
		return 0, false, fmt.Errorf("schema_version %q: %w", raw, err)
	}
	return version, sealed, nil
}

// ---------------- 값 읽고 쓰기 ----------------

// emptyVars는 암호화하지 않고 두는 빈 값이다(숨길 내용이 없다). SQL 조건(plainCondition)과 같아야 한다.
func emptyVars(v string) bool { return v == "" || v == "{}" || v == "[]" || v == "null" }

func plainCondition(col string) string {
	return col + ` NOT IN ('','{}','[]','null') AND substr(` + col + `,1,` + strconv.Itoa(len(secret.Prefix)) + `)<>'` + secret.Prefix + `'`
}

// sealVars는 변수 값이 든 열에 쓸 값을 암호화한다(키가 없으면 그대로).
func (s *Store) sealVars(v string) string {
	if emptyVars(v) {
		return v
	}
	return s.Seal(v)
}

// openVars는 sealVars의 역변환이다. 아직 암호화하지 않은 평문은 그대로 돌려준다.
func (s *Store) openVars(what, v string) (string, error) {
	if !strings.HasPrefix(v, secret.Prefix) {
		return v, nil
	}
	b := *s.box
	if b == nil {
		return "", fmt.Errorf("%s: %w", what, ErrMasterKeyRequired)
	}
	p, _, err := b.Open(v)
	if err != nil {
		return "", fmt.Errorf("%s: %w: %w", what, ErrVariablesUnreadable, err)
	}
	return p, nil
}

// openVarsJSON은 열의 값을 복호화해 out에 읽는다.
func (s *Store) openVarsJSON(what, v string, out any) error {
	p, err := s.openVars(what, v)
	if err != nil || p == "" {
		return err
	}
	if err := json.Unmarshal([]byte(p), out); err != nil {
		return fmt.Errorf("%s: stored value is not valid JSON", what) // 원래 에러에는 값 일부가 들어갈 수 있다
	}
	return nil
}

// secretDigest는 변수 값에서 만든 sha256을 마스터 키로 HMAC한다. 키 없는 해시는 DB만 가진 사람이 짧은 값을 대입해 맞혀 볼 수 있다.
func (s *Store) secretDigest(purpose, hash string) string {
	b := *s.box
	if b == nil || hash == "" || strings.HasPrefix(hash, macPrefix) {
		return hash
	}
	return macPrefix + hex.EncodeToString(b.MAC(purpose+":"+hash))
}

const (
	digestSealedVariable = "sealed-variable"
	digestBuildCache     = "build-cache-key"
)

// ---------------- 키 확인과 이전 ----------------

type variableEncryptionState struct {
	keyCheck, backup string
	scrubPending     bool
}

func (s *Store) variableEncryptionState(ctx context.Context) (st variableEncryptionState, err error) {
	err = s.q.QueryRowContext(ctx, `SELECT key_check, backup, scrub_pending FROM variable_encryption WHERE id=1`).
		Scan(&st.keyCheck, &st.backup, &st.scrubPending)
	return st, err
}

// VariablesEncrypted는 이 DB의 변수를 이미 암호화했는지다. 그러면 그때 쓴 master.key가 꼭 있어야 한다.
func (s *Store) VariablesEncrypted(ctx context.Context) (bool, error) {
	st, err := s.variableEncryptionState(ctx)
	return st.keyCheck != "", err
}

// CheckMasterKey는 지금 마스터 키가 이 DB의 변수를 암호화한 키인지 확인한다. 아직 암호화하지 않은 DB는 통과한다.
func (s *Store) CheckMasterKey(ctx context.Context) error {
	st, err := s.variableEncryptionState(ctx)
	if err != nil || st.keyCheck == "" {
		return err
	}
	p, err := s.openVars("master key check", st.keyCheck)
	if err != nil {
		return err
	}
	if p != keyCheckPlain {
		return fmt.Errorf("master key check: %w", ErrVariablesUnreadable)
	}
	return nil
}

// EncryptVariables는 평문으로 저장된 변수를 마스터 키로 암호화한다. 서버가 시작할 때마다 부르고, 할 일이 없으면 바로 끝난다.
//
// 처음 암호화할 때는 backupDir에 암호화 전 사본을 먼저 남긴다(이전 버전으로 돌아가는 유일한 방법이다). 변환은 한 트랜잭션이라
// 실패하거나 중간에 죽으면 DB는 그대로이고 다음 시작 때 다시 한다. 이미 암호화된 값은 건너뛰되, 지금 키로 열리지 않으면 멈춘다.
// 변환이 끝나면 지워진 페이지와 WAL에 남은 평문을 없앤다(scrubVariables). 그 단계의 실패는 경고만 남기고 다음 시작 때 다시 한다.
func (s *Store) EncryptVariables(ctx context.Context, backupDir string, log *slog.Logger) error {
	if *s.box == nil {
		return ErrMasterKeyRequired
	}
	if err := s.CheckMasterKey(ctx); err != nil {
		return err
	}
	st, err := s.variableEncryptionState(ctx)
	if err != nil {
		return err
	}
	first := st.keyCheck == ""
	plain, err := s.hasPlainVariables(ctx)
	if err != nil {
		return err
	}
	if first || plain {
		backup, backupName := "", ""
		if first && plain && backupDir != "" {
			log.Info("encrypting stored variables: keeping a copy of the database first", "dir", backupDir)
			if backup, err = s.backupBeforeEncryption(ctx, backupDir); err != nil {
				return fmt.Errorf("copy the database before encrypting variables (nothing was changed): %w", err)
			}
			backupName = filepath.Base(backup)
		}
		// 바뀐 칸과 비워진 페이지를 0으로 덮는다. 커넥션이 하나뿐이라 아래 트랜잭션에도 적용된다.
		var secureDelete int
		s.db.QueryRowContext(ctx, `PRAGMA secure_delete`).Scan(&secureDelete)
		s.db.ExecContext(ctx, `PRAGMA secure_delete=ON`)
		rows := 0
		err := s.Tx(ctx, func(tx *Store) error {
			rows, err = tx.encryptVariableRows(ctx, first)
			if err != nil {
				return err
			}
			if rows > 0 {
				if _, err := tx.q.ExecContext(ctx, `UPDATE variable_encryption SET scrub_pending=1`); err != nil {
					return err
				}
			}
			if !first {
				return nil
			}
			if _, err := tx.q.ExecContext(ctx, `UPDATE variable_encryption SET key_check=?, backup=?, encrypted_at=?`,
				s.Seal(keyCheckPlain), backupName, ts(time.Now())); err != nil {
				return err
			}
			if _, err := tx.q.ExecContext(ctx, `UPDATE schema_version SET version=CAST(version AS INTEGER)||?`, sealedVersionNote); err != nil {
				return err
			}
			if backup == "" {
				return nil
			}
			return os.Rename(backup+partialBackupSuffix, backup)
		})
		s.db.ExecContext(context.WithoutCancel(ctx), `PRAGMA secure_delete=`+strconv.Itoa(secureDelete))
		if err != nil {
			if backup != "" {
				os.Remove(backup) // DB가 그대로이므로 사본이 필요 없다. 재시작을 반복해도 디스크를 채우지 않는다
				os.Remove(backup + partialBackupSuffix)
			}
			return fmt.Errorf("encrypt stored variables (nothing was changed): %w", err)
		}
		if rows > 0 {
			log.Info("encrypted stored variables with the master key", "rows", rows)
		}
		if backup != "" {
			log.Warn("the database copy from before encryption still holds variables in plain text; delete it once this version works for you", "file", backup)
		}
		st.scrubPending = st.scrubPending || rows > 0
	}
	if st.scrubPending {
		s.scrubVariables(ctx, log, maxAutoVacuumBytes)
	}
	return nil
}

func (s *Store) hasPlainVariables(ctx context.Context) (bool, error) {
	var parts []string
	for _, c := range variableColumns {
		for _, col := range c.cols {
			parts = append(parts, `EXISTS(SELECT 1 FROM `+c.table+` WHERE `+plainCondition(col)+`)`)
		}
	}
	parts = append(parts, `EXISTS(SELECT 1 FROM sealed_variables WHERE `+plainDigest("value_hash")+`)`,
		`EXISTS(SELECT 1 FROM deployments WHERE `+plainDigest("build_cache_key")+`)`)
	var found bool
	err := s.q.QueryRowContext(ctx, `SELECT `+strings.Join(parts, " OR ")).Scan(&found)
	return found, err
}

func plainDigest(col string) string {
	return col + `<>'' AND substr(` + col + `,1,` + strconv.Itoa(len(macPrefix)) + `)<>'` + macPrefix + `'`
}

// backupBeforeEncryption은 DB를 dir에 0600 파일로 복사하고(VACUUM INTO) 디스크에 쓴다. 파일에는 partialBackupSuffix가 붙어 있고,
// 호출자가 암호화를 커밋하기 직전에 돌려준 이름으로 바꾼다.
func (s *Store) backupBeforeEncryption(ctx context.Context, dir string) (path string, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	old, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, e := range old {
		if strings.HasPrefix(e.Name(), PreEncryptionBackupPrefix) && strings.Contains(e.Name(), partialBackupSuffix) {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	path = filepath.Join(dir, PreEncryptionBackupPrefix+time.Now().UTC().Format("20060102-150405.000")+".db")
	tmp := path + partialBackupSuffix
	// SQLite가 umask대로 만들지 않도록 빈 파일을 먼저 만든다(VACUUM INTO는 빈 파일에는 쓴다).
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	defer func() {
		if err != nil {
			os.Remove(tmp)
		}
	}()
	if err := s.BackupTo(ctx, tmp); err != nil {
		return "", err
	}
	return path, f.Sync()
}

// encryptVariableRows는 평문 값을 암호화하고 바꾼 행 수를 돌려준다. verify면 이미 암호화된 값이 지금 키로 열리는지도 본다.
func (s *Store) encryptVariableRows(ctx context.Context, verify bool) (int, error) {
	total := 0
	for _, c := range variableColumns {
		n, err := s.encryptVariableTable(ctx, c, verify)
		if err != nil {
			return 0, err
		}
		total += n
	}
	for _, d := range []struct {
		table, col, purpose string
		keys                []string
	}{
		{"sealed_variables", "value_hash", digestSealedVariable, []string{"owner", "key", "value_hash"}},
		{"deployments", "build_cache_key", digestBuildCache, []string{"id"}},
	} {
		keys, err := s.selectKeys(ctx, d.table, d.keys, plainDigest(d.col))
		if err != nil {
			return 0, fmt.Errorf("%s: %w", d.table, err)
		}
		where := keyCondition(d.keys)
		for _, k := range keys {
			var v string
			if err := s.q.QueryRowContext(ctx, `SELECT `+d.col+` FROM `+d.table+` WHERE `+where, k...).Scan(&v); err != nil {
				return 0, fmt.Errorf("%s: %w", d.table, err)
			}
			if _, err := s.q.ExecContext(ctx, `UPDATE OR REPLACE `+d.table+` SET `+d.col+`=? WHERE `+where,
				append([]any{s.secretDigest(d.purpose, v)}, k...)...); err != nil {
				return 0, fmt.Errorf("%s: %w", d.table, err)
			}
		}
		total += len(keys)
	}
	return total, nil
}

func (s *Store) encryptVariableTable(ctx context.Context, c variableColumn, verify bool) (int, error) {
	var conds []string
	for _, col := range c.cols {
		if verify {
			conds = append(conds, col+` NOT IN ('','{}','[]','null')`)
		} else {
			conds = append(conds, `(`+plainCondition(col)+`)`)
		}
	}
	// 키를 먼저 모은다: 커넥션이 하나라 표를 읽으면서 같은 표를 고치지 않는다. 값은 한 행씩 읽어 메모리를 적게 쓴다.
	keys, err := s.selectKeys(ctx, c.table, c.keys, strings.Join(conds, " OR "))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", c.table, err)
	}
	where, changed := keyCondition(c.keys), 0
	sel := `SELECT ` + strings.Join(c.cols, ",") + ` FROM ` + c.table + ` WHERE ` + where
	upd := `UPDATE ` + c.table + ` SET ` + strings.Join(c.cols, "=?,") + `=? WHERE ` + where
	for _, k := range keys {
		vals := make([]string, len(c.cols))
		dst := make([]any, len(c.cols))
		for i := range vals {
			dst[i] = &vals[i]
		}
		if err := s.q.QueryRowContext(ctx, sel, k...).Scan(dst...); err != nil {
			return 0, fmt.Errorf("%s %v: %w", c.table, k, err)
		}
		dirty, args := false, make([]any, 0, len(vals)+len(k))
		for i, v := range vals {
			out := v
			if strings.HasPrefix(v, secret.Prefix) && !c.text {
				if _, err := s.openVars(fmt.Sprintf("%s.%s %v", c.table, c.cols[i], k), v); err != nil {
					return 0, err
				}
			} else {
				out = s.sealVars(v)
			}
			dirty = dirty || out != v
			args = append(args, out)
		}
		if !dirty {
			continue
		}
		if err := affected(s.q.ExecContext(ctx, upd, append(args, k...)...)); err != nil {
			return 0, fmt.Errorf("%s %v: %w", c.table, k, err)
		}
		changed++
	}
	return changed, nil
}

func keyCondition(keys []string) string { return strings.Join(keys, "=? AND ") + "=?" }

func (s *Store) selectKeys(ctx context.Context, table string, keys []string, where string) ([][]any, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+strings.Join(keys, ",")+` FROM `+table+` WHERE `+where)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]any
	for rows.Next() {
		k, dst := make([]any, len(keys)), make([]any, len(keys))
		for i := range k {
			dst[i] = &k[i]
		}
		if err := rows.Scan(dst...); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// scrubVariables는 예전 평문이 남은 빈 페이지와 WAL을 없앤다: VACUUM으로 DB 파일을 다시 쓰고 WAL을 비운다.
// 변수는 이미 암호화되어 있으므로 실패해도 서버는 뜬다. maxBytes보다 큰 DB는 VACUUM하지 않고 방법을 로그로 알린다.
func (s *Store) scrubVariables(ctx context.Context, log *slog.Logger, maxBytes int64) {
	const hint = "stop aven-server and run VACUUM as described in docs/self-hosting.md (Backups and upgrades)"
	var pages, pageSize int64
	err := s.db.QueryRowContext(ctx, `SELECT page_count, page_size FROM pragma_page_count, pragma_page_size`).Scan(&pages, &pageSize)
	if err != nil {
		log.Warn("variables are encrypted, but old plain text may remain in free database pages", "err", err, "fix", hint)
		return
	}
	size := pages * pageSize
	if size > maxBytes {
		if err := s.truncateWAL(ctx); err != nil {
			log.Warn("truncate the write-ahead log", "err", err)
		}
		log.Warn("variables are encrypted, but old plain text may remain in free database pages: the database is too large to rewrite during startup",
			"bytes", size, "limit", maxBytes, "fix", hint)
		return
	}
	start := time.Now()
	log.Info("rewriting the database file to remove old plain text variables", "bytes", size)
	if _, err = s.db.ExecContext(ctx, `VACUUM`); err == nil {
		// 표시를 먼저 지워야 그 쓰기까지 WAL과 함께 비워진다. WAL을 못 비우면 표시를 되돌린다.
		if _, err = s.db.ExecContext(ctx, `UPDATE variable_encryption SET scrub_pending=0`); err == nil {
			if err = s.truncateWAL(ctx); err != nil {
				s.db.ExecContext(ctx, `UPDATE variable_encryption SET scrub_pending=1`)
			}
		}
	}
	if err != nil {
		log.Warn("variables are encrypted, but old plain text may remain in free database pages; retrying at the next start", "err", err, "fix", hint)
		return
	}
	log.Info("rewrote the database file", "took", time.Since(start).Round(time.Millisecond))
}

func (s *Store) truncateWAL(ctx context.Context) error {
	var busy, frames, done int
	if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &frames, &done); err != nil {
		return err
	}
	if busy != 0 {
		return errors.New("another process is reading the database, so its write-ahead log could not be emptied")
	}
	return nil
}

// ---------------- 업그레이드 되돌리기(internal/selfhost) ----------------

// VariablesEncryptedAt은 멈춰 있는 서버의 DB 파일이 변수를 암호화한 상태인지와 암호화 전 사본의 파일 이름을 돌려준다.
// 마이그레이션은 하지 않는다. 파일이 없으면 false다.
func VariablesEncryptedAt(path string) (encrypted bool, backup string, err error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, "", nil
		}
		return false, "", err
	}
	db, err := sql.Open("sqlite", "file:"+uriPath(path)+"?"+dsnPragmas)
	if err != nil {
		return false, "", err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.SetMaxOpenConns(1)
	s := &Store{db: db, q: db, box: new(*secret.Box)}
	ctx := context.Background()
	if !s.tableExists(ctx, "variable_encryption") {
		// 표가 없는 것과 DB를 못 읽는 것을 구분한다.
		var n int
		return false, "", db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n)
	}
	st, err := s.variableEncryptionState(ctx)
	return st.keyCheck != "", st.backup, err
}

// RestorePreEncryptionBackup은 멈춰 있는 서버의 DB를 암호화 전 사본(backupDir/name)으로 바꾼다. 사본은 남겨 둔다.
// name이 비면 암호화할 변수가 없어 사본을 만들지 않은 DB다: 암호화했다는 표시만 지운다.
func RestorePreEncryptionBackup(path, backupDir, name string) error {
	if name == "" {
		return unmarkEmptyEncryption(path)
	}
	if name != filepath.Base(name) || name == "." {
		return errors.New("no copy of the database from before encryption was recorded")
	}
	src, tmp := filepath.Join(backupDir, name), path+".restore"
	defer os.Remove(tmp)
	if err := copyFileSync(src, tmp); err != nil {
		return err
	}
	if enc, _, err := VariablesEncryptedAt(tmp); err != nil {
		return fmt.Errorf("%s: %w", src, err)
	} else if enc {
		return fmt.Errorf("%s is already encrypted", src)
	}
	// 새 파일에 옛 WAL이 적용되지 않게 먼저 지운다. 바꿀 DB의 내용은 버리는 것이라 잃어도 된다.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		os.Remove(tmp + suffix)
	}
	return os.Rename(tmp, path)
}

// unmarkEmptyEncryption은 암호화된 값이 하나도 없는 DB에서 암호화 표시를 지워 이전 aven-server가 다시 열 수 있게 한다.
func unmarkEmptyEncryption(path string) (err error) {
	db, err := sql.Open("sqlite", "file:"+uriPath(path)+"?"+dsnPragmas)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.SetMaxOpenConns(1)
	s := &Store{db: db, q: db, box: new(*secret.Box)}
	ctx := context.Background()
	return s.Tx(ctx, func(tx *Store) error {
		starts := func(table, col, prefix string) string {
			return `EXISTS(SELECT 1 FROM ` + table + ` WHERE substr(` + col + `,1,` + strconv.Itoa(len(prefix)) + `)='` + prefix + `')`
		}
		parts := []string{starts("sealed_variables", "value_hash", macPrefix), starts("deployments", "build_cache_key", macPrefix)}
		for _, c := range variableColumns {
			for _, col := range c.cols {
				parts = append(parts, starts(c.table, col, secret.Prefix))
			}
		}
		var found bool
		if err := tx.q.QueryRowContext(ctx, `SELECT `+strings.Join(parts, " OR ")).Scan(&found); err != nil {
			return err
		}
		if found {
			return errors.New("no copy of the database from before encryption was recorded")
		}
		if _, err := tx.q.ExecContext(ctx, `UPDATE variable_encryption SET key_check='', encrypted_at=NULL`); err != nil {
			return err
		}
		_, err := tx.q.ExecContext(ctx, `UPDATE schema_version SET version=CAST(version AS INTEGER)`)
		return err
	})
}

func copyFileSync(src, dst string) error {
	b, err := os.Open(src)
	if err != nil {
		return err
	}
	defer b.Close()
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.ReadFrom(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
