package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// 백업 신뢰: 복원 검증 기록과 일정, 복원 작업 기록(논리 백업·시점 복구), 백업 누락 알림 상태.

func migrateBackupConfidence(ctx context.Context, tx *Store) error {
	for _, q := range []string{
		// 인스턴스가 지워져도 행은 남긴다: cleanup_pending이면 임시 컨테이너와 볼륨을 아직 지워야 한다.
		`CREATE TABLE IF NOT EXISTS db_verifications (id TEXT PRIMARY KEY, service_id TEXT NOT NULL, environment_id TEXT NOT NULL, instance_id TEXT NOT NULL,
			backup_id TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL, trigger TEXT NOT NULL, status TEXT NOT NULL, step TEXT NOT NULL DEFAULT '',
			error TEXT, counts TEXT NOT NULL DEFAULT '{}', cleanup_pending INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL, started_at TEXT, finished_at TEXT)`,
		`CREATE INDEX IF NOT EXISTS db_verifications_instance ON db_verifications (instance_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS db_verify_configs (instance_id TEXT PRIMARY KEY REFERENCES instances(id) ON DELETE CASCADE, config TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS db_restore_jobs (id TEXT PRIMARY KEY, type TEXT NOT NULL, backup_id TEXT NOT NULL DEFAULT '', source_instance_id TEXT NOT NULL,
			target_instance_id TEXT NOT NULL, target_service_id TEXT NOT NULL, target_time TEXT, in_place INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL, step TEXT NOT NULL DEFAULT '', error TEXT, interrupted INTEGER NOT NULL DEFAULT 0,
			started_at TEXT NOT NULL, finished_at TEXT)`,
		`CREATE INDEX IF NOT EXISTS db_restore_jobs_source ON db_restore_jobs (source_instance_id, started_at)`,
		`CREATE INDEX IF NOT EXISTS db_restore_jobs_target ON db_restore_jobs (target_instance_id, started_at)`,
		`CREATE INDEX IF NOT EXISTS db_restore_jobs_backup ON db_restore_jobs (backup_id, started_at)`,
		`CREATE TABLE IF NOT EXISTS db_backup_watches (instance_id TEXT PRIMARY KEY REFERENCES instances(id) ON DELETE CASCADE,
			since TEXT NOT NULL, firing_since TEXT)`,
	} {
		if _, err := tx.q.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// ---------------- 복원 검증 ----------------

const (
	VerifyQueued      = "queued"
	VerifyRunning     = "running"
	VerifyPassed      = "passed"
	VerifyFailed      = "failed"
	VerifySkipped     = "skipped"     // 자원 부족, 지원하지 않는 대상 등: 백업이 나쁘다는 뜻은 아니다
	VerifyInterrupted = "interrupted" // 검증 중에 서버가 멈췄다
)

// verificationsKept와 restoreJobsKept는 인스턴스마다 남기는 끝난 기록 수다.
const (
	verificationsKept = 50
	restoreJobsKept   = 50
)

// DBVerification은 백업을 임시 데이터베이스에 복원해 본 기록이다.
type DBVerification struct {
	ID            string           `json:"id"`
	ServiceID     string           `json:"service_id"`
	EnvironmentID string           `json:"environment_id"`
	InstanceID    string           `json:"instance_id"`
	BackupID      string           `json:"backup_id"` // 빈 값 = 검증할 백업이 없었다
	Kind          string           `json:"kind"`
	Trigger       string           `json:"trigger"` // manual | schedule
	Status        string           `json:"status"`
	Step          string           `json:"step"` // start | restore | check | done: 마지막으로 도달한 단계
	Error         *string          `json:"error"`
	Counts        map[string]int64 `json:"counts"` // databases, tables, rows, keys, collections, documents
	CreatedAt     time.Time        `json:"created_at"`
	StartedAt     *time.Time       `json:"started_at"`
	FinishedAt    *time.Time       `json:"finished_at"`
	DurationMS    *int64           `json:"duration_ms"` // 시작부터 끝까지(대기 시간 제외)
	// CleanupPending이면 임시 컨테이너와 볼륨이 남아 있을 수 있다.
	CleanupPending bool `json:"-"`
}

const dbVerificationCols = `id, service_id, environment_id, instance_id, backup_id, kind, trigger, status, step, error, counts, cleanup_pending, created_at, started_at, finished_at`

func scanDBVerification(r scanner) (*DBVerification, error) {
	var v DBVerification
	var errS, started, fin sql.NullString
	var counts, created string
	if err := r.Scan(&v.ID, &v.ServiceID, &v.EnvironmentID, &v.InstanceID, &v.BackupID, &v.Kind, &v.Trigger, &v.Status, &v.Step, &errS, &counts,
		&v.CleanupPending, &created, &started, &fin); err != nil {
		return nil, notFound(err)
	}
	json.Unmarshal([]byte(counts), &v.Counts)
	if v.Counts == nil {
		v.Counts = map[string]int64{}
	}
	v.Error, v.CreatedAt, v.StartedAt, v.FinishedAt = nullStr(errS), parseTS(created), parseNullTS(started), parseNullTS(fin)
	if v.StartedAt != nil && v.FinishedAt != nil {
		ms := v.FinishedAt.Sub(*v.StartedAt).Milliseconds()
		v.DurationMS = &ms
	}
	return &v, nil
}

func (s *Store) CreateDBVerification(ctx context.Context, v *DBVerification) error {
	v.ID, v.CreatedAt = NewID("dbv"), time.Now().UTC()
	if v.Counts == nil {
		v.Counts = map[string]int64{}
	}
	if _, err := s.q.ExecContext(ctx, `INSERT INTO db_verifications (`+dbVerificationCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.ID, v.ServiceID, v.EnvironmentID, v.InstanceID, v.BackupID, v.Kind, v.Trigger, v.Status, v.Step, v.Error, jsonStr(v.Counts), v.CleanupPending,
		ts(v.CreatedAt), nullTS(v.StartedAt), nullTS(v.FinishedAt)); err != nil {
		return err
	}
	_, err := s.q.ExecContext(ctx, `DELETE FROM db_verifications WHERE instance_id=? AND cleanup_pending=0 AND status NOT IN ('queued','running')
		AND id NOT IN (SELECT id FROM db_verifications WHERE instance_id=? ORDER BY created_at DESC, id DESC LIMIT ?)`, v.InstanceID, v.InstanceID, verificationsKept)
	return err
}

func (s *Store) UpdateDBVerification(ctx context.Context, v *DBVerification) error {
	return affected(s.q.ExecContext(ctx, `UPDATE db_verifications SET status=?, step=?, error=?, counts=?, cleanup_pending=?, started_at=?, finished_at=? WHERE id=?`,
		v.Status, v.Step, v.Error, jsonStr(v.Counts), v.CleanupPending, nullTS(v.StartedAt), nullTS(v.FinishedAt), v.ID))
}

func (s *Store) queryDBVerifications(ctx context.Context, where string, args ...any) ([]*DBVerification, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+dbVerificationCols+` FROM db_verifications `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*DBVerification{}
	for rows.Next() {
		v, err := scanDBVerification(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ListDBVerifications는 인스턴스의 검증 기록을 최신순으로 돌려준다.
func (s *Store) ListDBVerifications(ctx context.Context, instanceID string) ([]*DBVerification, error) {
	return s.queryDBVerifications(ctx, `WHERE instance_id=? ORDER BY created_at DESC, id DESC`, instanceID)
}

// ListDBVerificationsToClean은 임시 컨테이너나 볼륨이 남아 있을 수 있는 검증이다.
func (s *Store) ListDBVerificationsToClean(ctx context.Context) ([]*DBVerification, error) {
	return s.queryDBVerifications(ctx, `WHERE cleanup_pending=1 ORDER BY created_at`)
}

// ClearDBVerificationCleanup은 임시 자원을 모두 지웠다고 기록한다.
func (s *Store) ClearDBVerificationCleanup(ctx context.Context, id string) error {
	_, err := s.q.ExecContext(ctx, `UPDATE db_verifications SET cleanup_pending=0 WHERE id=?`, id)
	return err
}

// InterruptDBVerifications는 서버가 재시작하기 전에 끝나지 않은 검증을 interrupted로 바꾼다.
func (s *Store) InterruptDBVerifications(ctx context.Context) error {
	_, err := s.q.ExecContext(ctx, `UPDATE db_verifications SET status='interrupted', error='server restarted during verification', finished_at=? WHERE status IN ('queued','running')`, ts(time.Now().UTC()))
	return err
}

// DBVerifyConfig는 정기 복원 검증 설정이다.
type DBVerifyConfig struct {
	Enabled bool   `json:"enabled"`
	Cron    string `json:"cron"`
}

func (s *Store) GetDBVerifyConfig(ctx context.Context, instanceID string) (*DBVerifyConfig, error) {
	c := &DBVerifyConfig{Cron: "0 5 * * 0"}
	var raw string
	err := s.q.QueryRowContext(ctx, `SELECT config FROM db_verify_configs WHERE instance_id=?`, instanceID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	return c, json.Unmarshal([]byte(raw), c)
}

func (s *Store) SetDBVerifyConfig(ctx context.Context, instanceID string, c *DBVerifyConfig) error {
	_, err := s.q.ExecContext(ctx, `INSERT INTO db_verify_configs (instance_id, config) VALUES (?,?) ON CONFLICT(instance_id) DO UPDATE SET config=excluded.config`, instanceID, jsonStr(c))
	return err
}

// ListEnabledDBVerifyConfigs는 정기 검증이 켜진 인스턴스의 설정이다.
func (s *Store) ListEnabledDBVerifyConfigs(ctx context.Context) (map[string]*DBVerifyConfig, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT instance_id, config FROM db_verify_configs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*DBVerifyConfig{}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var c DBVerifyConfig
		if json.Unmarshal([]byte(raw), &c) == nil && c.Enabled {
			out[id] = &c
		}
	}
	return out, rows.Err()
}

// ---------------- 복원 작업 기록 ----------------

const (
	RestoreJobBackup = "backup" // 논리 백업 복원
	RestoreJobPITR   = "pitr"   // 시점 복원
)

// DBRestoreJob은 복원 작업 한 번의 기록이다. 서버가 재시작해 끊긴 작업은 failed이고 Interrupted가 true다
// (상태를 failed로 두는 것은 running이 아닌 다른 값을 성공으로 읽는 옛 CLI 때문이다).
type DBRestoreJob struct {
	ID               string     `json:"id"`
	Type             string     `json:"type"`
	BackupID         string     `json:"backup_id,omitempty"`
	SourceInstanceID string     `json:"source_instance_id"`
	TargetInstanceID string     `json:"target_instance_id"`
	TargetServiceID  string     `json:"target_service_id"`
	TargetTime       *time.Time `json:"target_time"` // pitr
	InPlace          bool       `json:"in_place"`
	Status           string     `json:"status"` // running | done | failed
	Step             string     `json:"step,omitempty"`
	Error            *string    `json:"error"`
	Interrupted      bool       `json:"interrupted"`
	StartedAt        time.Time  `json:"started_at"`
	FinishedAt       *time.Time `json:"finished_at"`
}

const dbRestoreJobCols = `id, type, backup_id, source_instance_id, target_instance_id, target_service_id, target_time, in_place, status, step, error, interrupted, started_at, finished_at`

func scanDBRestoreJob(r scanner) (*DBRestoreJob, error) {
	var j DBRestoreJob
	var at, errS, fin sql.NullString
	var started string
	if err := r.Scan(&j.ID, &j.Type, &j.BackupID, &j.SourceInstanceID, &j.TargetInstanceID, &j.TargetServiceID, &at, &j.InPlace, &j.Status, &j.Step,
		&errS, &j.Interrupted, &started, &fin); err != nil {
		return nil, notFound(err)
	}
	j.TargetTime, j.Error, j.StartedAt, j.FinishedAt = parseNullTS(at), nullStr(errS), parseTS(started), parseNullTS(fin)
	return &j, nil
}

func (s *Store) CreateDBRestoreJob(ctx context.Context, j *DBRestoreJob) error {
	j.ID = NewID("dbr")
	if _, err := s.q.ExecContext(ctx, `INSERT INTO db_restore_jobs (`+dbRestoreJobCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.ID, j.Type, j.BackupID, j.SourceInstanceID, j.TargetInstanceID, j.TargetServiceID, nullTS(j.TargetTime), j.InPlace, j.Status, j.Step, j.Error,
		j.Interrupted, ts(j.StartedAt), nullTS(j.FinishedAt)); err != nil {
		return err
	}
	_, err := s.q.ExecContext(ctx, `DELETE FROM db_restore_jobs WHERE source_instance_id=? AND status<>'running'
		AND id NOT IN (SELECT id FROM db_restore_jobs WHERE source_instance_id=? ORDER BY started_at DESC, id DESC LIMIT ?)`, j.SourceInstanceID, j.SourceInstanceID, restoreJobsKept)
	return err
}

func (s *Store) SetDBRestoreJobStep(ctx context.Context, id, step string) error {
	_, err := s.q.ExecContext(ctx, `UPDATE db_restore_jobs SET step=? WHERE id=? AND status='running'`, step, id)
	return err
}

func (s *Store) FinishDBRestoreJob(ctx context.Context, id, status string, errMsg *string, at time.Time) error {
	_, err := s.q.ExecContext(ctx, `UPDATE db_restore_jobs SET status=?, error=?, finished_at=? WHERE id=?`, status, errMsg, ts(at), id)
	return err
}

func (s *Store) queryDBRestoreJobs(ctx context.Context, where string, args ...any) ([]*DBRestoreJob, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+dbRestoreJobCols+` FROM db_restore_jobs `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*DBRestoreJob{}
	for rows.Next() {
		j, err := scanDBRestoreJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ListDBRestoreJobs는 인스턴스가 원본이거나 대상인 복원 작업을 최신순으로 돌려준다.
func (s *Store) ListDBRestoreJobs(ctx context.Context, instanceID string) ([]*DBRestoreJob, error) {
	return s.queryDBRestoreJobs(ctx, `WHERE source_instance_id=? OR target_instance_id=? ORDER BY started_at DESC, id DESC LIMIT ?`, instanceID, instanceID, restoreJobsKept)
}

// LastDBRestoreJob은 백업(key = 백업 ID)이나 시점 복원 원본(key = 인스턴스 ID)의 마지막 작업이다. 없으면 ErrNotFound다.
func (s *Store) LastDBRestoreJob(ctx context.Context, typ, key string) (*DBRestoreJob, error) {
	col := "backup_id"
	if typ == RestoreJobPITR {
		col = "source_instance_id"
	}
	return scanDBRestoreJob(s.q.QueryRowContext(ctx, `SELECT `+dbRestoreJobCols+` FROM db_restore_jobs WHERE type=? AND `+col+`=? ORDER BY started_at DESC, id DESC LIMIT 1`, typ, key))
}

// InterruptDBRestoreJobs는 서버가 재시작하기 전에 끝나지 않은 복원을 끊긴 것으로 표시하고 그 작업들을 돌려준다.
func (s *Store) InterruptDBRestoreJobs(ctx context.Context) ([]*DBRestoreJob, error) {
	jobs, err := s.queryDBRestoreJobs(ctx, `WHERE status='running'`)
	if err != nil {
		return nil, err
	}
	now, msg := time.Now().UTC(), "server restarted during the restore; the target may hold incomplete data"
	for _, j := range jobs {
		if _, err := s.q.ExecContext(ctx, `UPDATE db_restore_jobs SET status='failed', interrupted=1, error=?, finished_at=? WHERE id=?`, msg, ts(now), j.ID); err != nil {
			return nil, err
		}
		j.Status, j.Interrupted, j.Error, j.FinishedAt = "failed", true, &msg, &now
	}
	return jobs, nil
}

// PruneDBJobHistory는 지워진 인스턴스의 끝난 검증·복원 기록을 지운다. 임시 자원이 남은 검증은 정리가 끝날 때까지 둔다.
func (s *Store) PruneDBJobHistory(ctx context.Context) error {
	for _, q := range []string{
		`DELETE FROM db_verifications WHERE cleanup_pending=0 AND status NOT IN ('queued','running') AND instance_id NOT IN (SELECT id FROM instances)`,
		`DELETE FROM db_restore_jobs WHERE status<>'running' AND source_instance_id NOT IN (SELECT id FROM instances) AND target_instance_id NOT IN (SELECT id FROM instances)`,
	} {
		if _, err := s.q.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// ---------------- 백업 누락 알림 ----------------

// DBBackupWatch는 정기 백업이 켜진 인스턴스의 백업 누락 알림 상태다.
type DBBackupWatch struct {
	InstanceID  string
	Since       time.Time  // 지켜보기 시작한 시각: 이보다 이른 때부터 백업이 없었다고 알리지 않는다
	FiringSince *time.Time // 알림을 낸 시각(nil이면 정상)
}

func (s *Store) ListDBBackupWatches(ctx context.Context) (map[string]*DBBackupWatch, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT instance_id, since, firing_since FROM db_backup_watches`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*DBBackupWatch{}
	for rows.Next() {
		var w DBBackupWatch
		var since string
		var firing sql.NullString
		if err := rows.Scan(&w.InstanceID, &since, &firing); err != nil {
			return nil, err
		}
		w.Since, w.FiringSince = parseTS(since), parseNullTS(firing)
		out[w.InstanceID] = &w
	}
	return out, rows.Err()
}

// StartDBBackupWatch는 지켜보기 시작한 시각을 기록한다. 알림이 나 있는 행은 바꾸지 않는다.
func (s *Store) StartDBBackupWatch(ctx context.Context, instanceID string, at time.Time) error {
	_, err := s.q.ExecContext(ctx, `INSERT INTO db_backup_watches (instance_id, since) VALUES (?,?)
		ON CONFLICT(instance_id) DO UPDATE SET since=excluded.since WHERE firing_since IS NULL`, instanceID, ts(at))
	return err
}

// FireDBBackupWatch는 알림을 낸 것으로 바꾼다. 이미 알림이 나 있으면 false다(한 번만 알린다).
func (s *Store) FireDBBackupWatch(ctx context.Context, instanceID string, at time.Time) (bool, error) {
	return changedOne(s.q.ExecContext(ctx, `UPDATE db_backup_watches SET firing_since=? WHERE instance_id=? AND firing_since IS NULL`, ts(at), instanceID))
}

// ResolveDBBackupWatch는 알림을 푼다. 나 있는 알림이 없으면 false다.
func (s *Store) ResolveDBBackupWatch(ctx context.Context, instanceID string) (bool, error) {
	return changedOne(s.q.ExecContext(ctx, `UPDATE db_backup_watches SET firing_since=NULL WHERE instance_id=? AND firing_since IS NOT NULL`, instanceID))
}

func (s *Store) DeleteDBBackupWatch(ctx context.Context, instanceID string) error {
	_, err := s.q.ExecContext(ctx, `DELETE FROM db_backup_watches WHERE instance_id=?`, instanceID)
	return err
}

func changedOne(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// LastDBBackupSuccess는 마지막으로 성공한 백업이 끝난 시각이다(없으면 nil).
func (s *Store) LastDBBackupSuccess(ctx context.Context, instanceID string) (*time.Time, error) {
	b, err := scanDBBackup(s.q.QueryRowContext(ctx, `SELECT `+dbBackupCols+` FROM db_backups WHERE instance_id=? AND status='done' ORDER BY created_at DESC, id DESC LIMIT 1`, instanceID))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if b.FinishedAt != nil {
		return b.FinishedAt, nil
	}
	return &b.CreatedAt, nil
}
