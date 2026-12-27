package deploy

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/cronx"
	"github.com/turin-dev/aven/internal/store"
)

// 백업 누락 알림: 정기 백업이 켜진 데이터베이스에 정한 시간 동안 성공한 백업이 없으면 alert.backup_stale을 한 번 내고,
// 다시 백업이 성공하면 alert.backup_recovered를 낸다. 상태는 DB에 있어서 서버가 재시작해도 같은 일을 두 번 알리지 않는다.

// backupGraceHours는 자동 기준에서 일정 간격에 더하는 여유다(백업이 끝나는 데 걸리는 시간).
const backupGraceHours = 2

var cronGaps sync.Map // cron 식 → 가장 긴 간격(시간)

// cronGapHours는 일정의 실행 사이 가장 긴 간격이다(시간, 올림). 5년 안에 실행되지 않는 일정이면 0이다.
func cronGapHours(expr string) int {
	if v, ok := cronGaps.Load(expr); ok {
		return v.(int)
	}
	s, err := cronx.Parse(expr)
	if err != nil {
		return 0
	}
	const day = 24 * time.Hour
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	first := s.Next(start)
	if first.IsZero() {
		return 0
	}
	// 실행하는 날의 시각은 매일 같다. 하루의 간격은 첫날에서 구하고, 그 뒤로는 날짜만 건너뛰어 매 분 실행하는 일정도 1년을 다 본다.
	last, gap := first, time.Duration(0)
	for {
		next := s.Next(last)
		if next.IsZero() || !next.Truncate(day).Equal(first.Truncate(day)) {
			break
		}
		gap, last = max(gap, next.Sub(last)), next
	}
	lastOfDay := last.Sub(first.Truncate(day))
	date := first.Truncate(day)
	for n := 0; n < 3 || date.Before(start.AddDate(1, 0, 0)); n++ {
		next := s.Next(date.Add(day - time.Minute))
		if next.IsZero() {
			break
		}
		gap = max(gap, next.Sub(date.Add(lastOfDay)))
		date = next.Truncate(day)
	}
	h := int(math.Ceil(gap.Hours()))
	cronGaps.Store(expr, h)
	return h
}

// BackupAlertHours는 이 설정에서 성공한 백업이 없다고 알릴 때까지의 시간이다(0이면 알리지 않는다).
func BackupAlertHours(c *store.DBBackupConfig) int {
	if !c.Enabled {
		return 0
	}
	if c.AlertAfterHours != nil {
		return *c.AlertAfterHours
	}
	if gap := cronGapHours(c.Cron); gap > 0 {
		return gap + backupGraceHours
	}
	return 0
}

// BackupFreshness는 GET .../db-backups/freshness 응답이다.
type BackupFreshness struct {
	Enabled       bool       `json:"enabled"`           // 정기 백업과 알림이 모두 켜져 있다
	AfterHours    int        `json:"alert_after_hours"` // 실제로 쓰는 기준(자동이면 일정에서 계산한 값)
	Automatic     bool       `json:"automatic"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	Stale         bool       `json:"stale"` // 알림이 나 있다
	StaleSince    *time.Time `json:"stale_since"`
}

func (m *Manager) BackupFreshnessFor(ctx context.Context, instanceID string) (*BackupFreshness, error) {
	cfg, err := m.Store.GetDBBackupConfig(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	last, err := m.Store.LastDBBackupSuccess(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	ws, err := m.Store.ListDBBackupWatches(ctx)
	if err != nil {
		return nil, err
	}
	f := &BackupFreshness{AfterHours: BackupAlertHours(cfg), Automatic: cfg.AlertAfterHours == nil, LastSuccessAt: last}
	f.Enabled = f.AfterHours > 0
	if w := ws[instanceID]; w != nil && w.FiringSince != nil {
		f.Stale, f.StaleSince = true, w.FiringSince
	}
	return f, nil
}

// backupFreshnessTick은 백업 누락 알림을 내거나 푼다.
func (m *Manager) backupFreshnessTick(ctx context.Context, now time.Time) {
	cfgs, err := m.Store.ListEnabledDBBackupConfigs(ctx)
	if err != nil {
		return
	}
	ws, err := m.Store.ListDBBackupWatches(ctx)
	if err != nil {
		return
	}
	for id := range ws {
		if c := cfgs[id]; c != nil && BackupAlertHours(c) > 0 {
			continue
		}
		if ok, err := m.Store.ResolveDBBackupWatch(ctx, id); err != nil {
			continue
		} else if ok {
			m.emitInstance(ctx, id, "alert.backup_recovered", "백업 누락 알림을 닫았습니다(정기 백업이나 알림이 꺼졌습니다)")
		}
		m.Store.DeleteDBBackupWatch(ctx, id)
	}
	for id, c := range cfgs {
		hours := BackupAlertHours(c)
		if hours <= 0 {
			continue
		}
		if err := m.checkBackupFreshness(ctx, id, ws[id], hours, now); err != nil {
			m.log().Warn("backup freshness", "instance", id, "err", err)
		}
	}
}

func (m *Manager) checkBackupFreshness(ctx context.Context, id string, w *store.DBBackupWatch, hours int, now time.Time) error {
	in, err := m.Store.GetInstance(ctx, id)
	if err != nil {
		return nil // 지워진 인스턴스의 설정
	}
	if w == nil {
		// 처음 켰거나 업그레이드한 직후다: 지금부터 센다.
		return m.Store.StartDBBackupWatch(ctx, id, now)
	}
	if w.FiringSince == nil && (in.Status == store.InstOffline || in.Status == store.InstIdle) {
		// 일부러 멈춘 데이터베이스는 백업할 수 없다. 다시 켠 때부터 센다(매 분 쓰지 않게 10분 단위로 옮긴다).
		if now.Sub(w.Since) >= 10*time.Minute {
			return m.Store.StartDBBackupWatch(ctx, id, now)
		}
		return nil
	}
	last, err := m.Store.LastDBBackupSuccess(ctx, id)
	if err != nil {
		return err
	}
	ref := w.Since
	if last != nil && last.After(ref) {
		ref = *last
	}
	stale := now.Sub(ref) >= time.Duration(hours)*time.Hour
	switch {
	case stale && w.FiringSince == nil:
		if ok, err := m.Store.FireDBBackupWatch(ctx, id, now); err != nil || !ok {
			return err
		}
		when := "성공한 백업이 없습니다"
		if last != nil {
			when = "마지막 성공 " + last.UTC().Format(time.RFC3339)
		}
		m.emitInstance(ctx, id, "alert.backup_stale", fmt.Sprintf("%d시간 동안 성공한 DB 백업이 없습니다(%s)", hours, when))
	case !stale && w.FiringSince != nil:
		if ok, err := m.Store.ResolveDBBackupWatch(ctx, id); err != nil || !ok {
			return err
		}
		msg := "DB 백업 누락이 해소되었습니다"
		if last != nil && last.After(*w.FiringSince) {
			msg = "DB 백업이 다시 성공했습니다"
		}
		m.emitInstance(ctx, id, "alert.backup_recovered", msg)
	}
	return nil
}

// emitInstance는 인스턴스의 서비스와 환경 이름을 붙여 이벤트를 낸다.
func (m *Manager) emitInstance(ctx context.Context, instanceID, kind, msg string) {
	if t, err := m.Load(ctx, instanceID); err == nil {
		m.emit(ctx, t, kind, fmt.Sprintf("%s (%s): %s", t.Service.Name, t.Env.Name, msg))
	}
}
