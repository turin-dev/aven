package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// 알림을 한 번만(또는 드물게) 내기 위한 상태다. 서버를 다시 시작해도 같은 알림을 되풀이하지 않도록 DB에 둔다.
//   - backup_schedule_alerts: 기록이 생기기 전에 실패한 정기 백업(대상마다 한 행)
//   - domain_cert_alerts: 인증서마다 이미 보낸 단계(14·7·1일, invalid)
//   - domain_cert_invalid: 인증서가 계속 잘못된 상태인 기간(발급 중인 짧은 순간에 알리지 않기 위해)

// legacyBackupFailed는 문서와 화면에 있었지만 실제로는 나온 적이 없는 kind다. 실제 이벤트는 backupFailedKinds다.
const legacyBackupFailed = "backup.failed"

var backupFailedKinds = []string{"volume.backup.failed", "dbbackup.failed"}

// migrateNotificationAlerts는 위 테이블을 만들고, backup.failed를 구독한 채널과 사용자 설정을 실제 이벤트로 바꾼다.
func migrateNotificationAlerts(ctx context.Context, tx *Store) error {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS backup_schedule_alerts (
			kind TEXT NOT NULL,
			target_id TEXT NOT NULL,
			alerted_at TEXT NOT NULL,
			recovered INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (kind, target_id)
		)`,
		`CREATE TABLE IF NOT EXISTS domain_cert_alerts (
			host TEXT NOT NULL REFERENCES domain_states(host) ON DELETE CASCADE ON UPDATE CASCADE,
			fingerprint TEXT NOT NULL,
			stage TEXT NOT NULL,
			alerted_at TEXT NOT NULL,
			PRIMARY KEY (host, fingerprint, stage)
		)`,
		`CREATE TABLE IF NOT EXISTS domain_cert_invalid (
			host TEXT PRIMARY KEY REFERENCES domain_states(host) ON DELETE CASCADE ON UPDATE CASCADE,
			since TEXT NOT NULL,
			last_seen TEXT NOT NULL,
			checks INTEGER NOT NULL
		)`,
	} {
		if _, err := tx.q.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if err := tx.rewriteBackupFailed(ctx, `SELECT id, events FROM notification_channels`, `UPDATE notification_channels SET events=? WHERE id=?`); err != nil {
		return err
	}
	return tx.rewriteBackupFailed(ctx, `SELECT id, notification_events FROM users WHERE notification_events IS NOT NULL`, `UPDATE users SET notification_events=? WHERE id=?`)
}

func (s *Store) rewriteBackupFailed(ctx context.Context, sel, upd string) error {
	rows, err := s.q.QueryContext(ctx, sel)
	if err != nil {
		return err
	}
	changed := map[string][]string{}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return err
		}
		var ev []string
		if json.Unmarshal([]byte(raw), &ev) != nil || !slices.Contains(ev, legacyBackupFailed) {
			continue
		}
		changed[id] = expandBackupFailed(ev)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, ev := range changed {
		if _, err := s.q.ExecContext(ctx, upd, jsonStr(ev), id); err != nil {
			return err
		}
	}
	return nil
}

// expandBackupFailed는 backup.failed를 그 자리에서 실제 kind들로 바꾼다(순서 유지, 중복 제거).
func expandBackupFailed(ev []string) []string {
	out := []string{}
	add := func(k string) {
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	for _, k := range ev {
		if k == legacyBackupFailed {
			for _, r := range backupFailedKinds {
				add(r)
			}
			continue
		}
		add(k)
	}
	return out
}

// 정기 백업 실패 알림 간격.
const (
	// BackupAlertRepeat은 계속 실패하는 동안 다시 알리는 간격이다.
	BackupAlertRepeat = 24 * time.Hour
	// BackupAlertMinGap은 복구됐다가 다시 실패해도 지켜야 하는 최소 간격이다(노드가 붙었다 끊겼다 할 때).
	BackupAlertMinGap = time.Hour
)

// ClaimBackupAlert는 정기 백업 실패를 지금 알려도 되는지 보고, 되면 알린 것으로 기록한다.
// 처음 실패했을 때, 복구된 뒤 다시 실패했을 때(BackupAlertMinGap 이후), 계속 실패하면 BackupAlertRepeat마다 true다.
func (s *Store) ClaimBackupAlert(ctx context.Context, kind, targetID string, now time.Time) (bool, error) {
	claimed := false
	err := s.Tx(ctx, func(tx *Store) error {
		// 지워진 볼륨·DB의 행이 쌓이지 않게 오래된 행을 치운다(어차피 다시 알릴 때가 지난 행이다).
		if _, err := tx.q.ExecContext(ctx, `DELETE FROM backup_schedule_alerts WHERE alerted_at < ?`, ts(now.Add(-30*24*time.Hour))); err != nil {
			return err
		}
		var at string
		var recovered bool
		err := tx.q.QueryRowContext(ctx, `SELECT alerted_at, recovered FROM backup_schedule_alerts WHERE kind=? AND target_id=?`, kind, targetID).Scan(&at, &recovered)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			gap := BackupAlertRepeat
			if recovered {
				gap = BackupAlertMinGap
			}
			if now.Sub(parseTS(at)) < gap {
				return nil
			}
		}
		claimed = true
		_, err = tx.q.ExecContext(ctx, `INSERT INTO backup_schedule_alerts (kind, target_id, alerted_at, recovered) VALUES (?,?,?,0)
			ON CONFLICT(kind, target_id) DO UPDATE SET alerted_at=excluded.alerted_at, recovered=0`, kind, targetID, ts(now))
		return err
	})
	return claimed && err == nil, err
}

// RecoverBackupAlert는 정기 백업이 다시 시작됐음을 적는다. 다음 실패는 새 장애로 알린다.
func (s *Store) RecoverBackupAlert(ctx context.Context, kind, targetID string) error {
	_, err := s.q.ExecContext(ctx, `UPDATE backup_schedule_alerts SET recovered=1 WHERE kind=? AND target_id=? AND recovered=0`, kind, targetID)
	return err
}

// ClaimCertAlert는 host의 이 인증서(fingerprint, 인증서가 없으면 "")에 대해 stage 알림을 처음 보내는지다. 처음이면 보낸 것으로 기록한다.
// 그 사이 호스트가 지워졌거나 다른 인스턴스로 옮겨졌으면 false다.
func (s *Store) ClaimCertAlert(ctx context.Context, host, instanceID, fingerprint, stage string, now time.Time) (bool, error) {
	host = claimHost(host)
	// 갱신으로 바뀐 옛 인증서의 기록을 치운다.
	if _, err := s.q.ExecContext(ctx, `DELETE FROM domain_cert_alerts WHERE host=? AND fingerprint NOT IN (?, '') AND alerted_at < ?`,
		host, fingerprint, ts(now.Add(-90*24*time.Hour))); err != nil {
		return false, err
	}
	res, err := s.q.ExecContext(ctx, `INSERT OR IGNORE INTO domain_cert_alerts (host, fingerprint, stage, alerted_at)
		SELECT host, ?, ?, ? FROM domain_states WHERE host=? AND instance_id=?`, fingerprint, stage, ts(now), host, instanceID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// MarkCertInvalid는 인증서가 잘못됐다는 확인 하나를 더하고, 그 상태가 시작된 시각과 이어진 확인 수를 돌려준다.
// 마지막 확인에서 maxGap보다 오래 지났으면(서버가 꺼져 있었거나 DNS가 다른 곳을 가리켰음) 처음부터 다시 센다.
func (s *Store) MarkCertInvalid(ctx context.Context, host, instanceID string, now time.Time, maxGap time.Duration) (since time.Time, checks int, err error) {
	host = claimHost(host)
	err = s.Tx(ctx, func(tx *Store) error {
		var first, last string
		since, checks = now, 0
		err := tx.q.QueryRowContext(ctx, `SELECT since, last_seen, checks FROM domain_cert_invalid WHERE host=?`, host).Scan(&first, &last, &checks)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			if now.Sub(parseTS(last)) > maxGap {
				checks = 0
			} else {
				since = parseTS(first)
			}
		}
		checks++
		_, err = tx.q.ExecContext(ctx, `INSERT INTO domain_cert_invalid (host, since, last_seen, checks)
			SELECT host, ?, ?, ? FROM domain_states WHERE host=? AND instance_id=?
			ON CONFLICT(host) DO UPDATE SET since=excluded.since, last_seen=excluded.last_seen, checks=excluded.checks`,
			ts(since), ts(now), checks, host, instanceID)
		return err
	})
	return since, checks, err
}

// ClearCertInvalid는 올바른 인증서를 확인했을 때 부른다. "인증서 없음"(fingerprint "") 알림도 다시 낼 수 있게 한다.
func (s *Store) ClearCertInvalid(ctx context.Context, host string) error {
	host = claimHost(host)
	if _, err := s.q.ExecContext(ctx, `DELETE FROM domain_cert_invalid WHERE host=?`, host); err != nil {
		return err
	}
	_, err := s.q.ExecContext(ctx, `DELETE FROM domain_cert_alerts WHERE host=? AND fingerprint=''`, host)
	return err
}

// resetCertAlerts는 이름을 바꾸는 호스트의 인증서 알림 상태를 지운다(새 이름은 새 인증서를 받는다).
func (s *Store) resetCertAlerts(ctx context.Context, host string) error {
	for _, q := range []string{`DELETE FROM domain_cert_alerts WHERE host=?`, `DELETE FROM domain_cert_invalid WHERE host=?`} {
		if _, err := s.q.ExecContext(ctx, q, host); err != nil {
			return err
		}
	}
	return nil
}
