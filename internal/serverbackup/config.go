package serverbackup

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/cronx"
	"github.com/turin-dev/aven/internal/store"
)

// 설정은 settings KV에 둔다(owner.* 설정과 같은 방식).
const (
	settingConfig   = "serverbackup.config"
	settingRestored = "serverbackup.restored" // 복원 명령이 남긴 표시: owner가 설정을 다시 저장할 때까지 일정을 멈춘다
	settingStale    = "serverbackup.stale"    // 이미 알린 오래됨 상태(같은 상태를 두 번 알리지 않는다)

	DefaultCron      = "0 3 * * *"
	DefaultRetention = 14
	maxRetention     = 365
	// staleGrace만큼 예정 시각을 넘기도록 성공한 백업이 없으면 오래된 것으로 본다.
	staleGrace = 6 * time.Hour
)

// ErrConfig는 받아들일 수 없는 설정이다(400).
var ErrConfig = errors.New("서버 백업 설정")

type config struct {
	Enabled       bool   `json:"enabled"`
	Cron          string `json:"cron"` // UTC
	Retention     int    `json:"retention"`
	DestinationID string `json:"destination_id"`
	KeyMode       string `json:"key_mode"`
	// 복구 암호 자체는 저장하지 않는다. 암호에서 만든 키를 마스터 키로 암호화해 둔다(정기 백업에 필요하다).
	KDF       *KDF   `json:"kdf,omitempty"`
	SealedKey string `json:"sealed_key,omitempty"`
	// MasterKeySavedAt은 owner가 master.key를 따로 보관했다고 확인한 시각이고, MasterKeySavedID는 그때의 키 지문이다.
	MasterKeySavedAt *time.Time `json:"master_key_saved_at,omitempty"`
	MasterKeySavedID string     `json:"master_key_saved_id,omitempty"`
	// ScheduleSince는 지금 일정이 시작된 시각이다(다음 실행과 오래됨 판단의 기준).
	ScheduleSince time.Time `json:"schedule_since"`
}

type restoredMark struct {
	At              time.Time `json:"at"`
	BackupCreatedAt time.Time `json:"backup_created_at"`
}

// ConfigView는 API로 내보내는 설정이다. 키와 salt는 넣지 않는다.
type ConfigView struct {
	Enabled          bool       `json:"enabled"`
	Cron             string     `json:"cron"`
	Retention        int        `json:"retention"`
	DestinationID    string     `json:"destination_id"`
	KeyMode          string     `json:"key_mode"`
	HasPassphrase    bool       `json:"has_passphrase"`
	MasterKeySavedAt *time.Time `json:"master_key_saved_at"`
}

// Input은 설정 변경 요청이다.
type Input struct {
	Enabled       bool   `json:"enabled"`
	Cron          string `json:"cron"`
	Retention     int    `json:"retention"`
	DestinationID string `json:"destination_id"`
	KeyMode       string `json:"key_mode"`
	// Passphrase가 비면 지금 복구 암호를 유지한다.
	Passphrase string `json:"passphrase"`
	// MasterKeySaved는 master_key 방식에서 owner가 키를 따로 보관했다고 확인한 것이다.
	MasterKeySaved bool `json:"master_key_saved"`
}

func (r *Runner) setting(ctx context.Context, key string, v any) (bool, error) {
	raw, err := r.Store.GetSetting(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return false, fmt.Errorf("%s: %w", key, err)
	}
	return true, nil
}

func (r *Runner) saveSetting(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return r.Store.SetSetting(ctx, key, string(b))
}

func (r *Runner) config(ctx context.Context) (*config, error) {
	c := &config{Cron: DefaultCron, Retention: DefaultRetention, KeyMode: ModePassphrase}
	_, err := r.setting(ctx, settingConfig, c)
	return c, err
}

func (c *config) view() ConfigView {
	return ConfigView{c.Enabled, c.Cron, c.Retention, c.DestinationID, c.KeyMode, c.SealedKey != "", c.MasterKeySavedAt}
}

// parseSchedule은 일정을 확인한다. 실행마다 DB 전체를 올리므로 한 시간보다 잦은 일정은 받지 않는다.
func parseSchedule(expr string, from time.Time) (*cronx.Schedule, error) {
	s, err := cronx.Parse(expr)
	if err != nil {
		return nil, fmt.Errorf("%w: 일정이 올바르지 않습니다: %v", ErrConfig, err)
	}
	prev := s.Next(from)
	if prev.IsZero() {
		return nil, fmt.Errorf("%w: 실행되지 않는 일정입니다", ErrConfig)
	}
	for range 60 {
		next := s.Next(prev)
		if next.IsZero() {
			break
		}
		if next.Sub(prev) < time.Hour {
			return nil, fmt.Errorf("%w: 백업 간격은 한 시간 이상이어야 합니다", ErrConfig)
		}
		prev = next
	}
	return s, nil
}

// SaveConfig는 설정을 확인하고 저장한다. 복원 뒤 멈춰 둔 일정도 이때 풀린다.
func (r *Runner) SaveConfig(ctx context.Context, in Input) (ConfigView, error) {
	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()
	cur, err := r.config(ctx)
	if err != nil {
		return ConfigView{}, err
	}
	box := r.Store.SecretBox()
	if box == nil {
		return ConfigView{}, errNoKey
	}
	now := r.now()
	next := *cur
	next.Enabled, next.Cron, next.Retention, next.DestinationID, next.KeyMode = in.Enabled, strings.TrimSpace(in.Cron), in.Retention, in.DestinationID, in.KeyMode
	if _, err := parseSchedule(next.Cron, now); err != nil {
		return ConfigView{}, err
	}
	if next.Retention < 1 || next.Retention > maxRetention {
		return ConfigView{}, fmt.Errorf("%w: 보관 개수는 1`%d입니다", ErrConfig, maxRetention)
	}
	d, err := r.Store.GetBackupDestination(ctx, next.DestinationID)
	if errors.Is(err, store.ErrNotFound) {
		return ConfigView{}, fmt.Errorf("%w: 백업 저장소를 고르세요", ErrConfig)
	}
	if err != nil {
		return ConfigView{}, err
	}
	if d.Type != store.DestS3 {
		return ConfigView{}, fmt.Errorf("%w: 이 서버 밖에 있는 S3 저장소만 쓸 수 있습니다", ErrConfig)
	}
	switch next.KeyMode {
	case ModePassphrase:
		if in.Passphrase == "" {
			if next.SealedKey == "" {
				return ConfigView{}, fmt.Errorf("%w: 복구 암호를 정하세요", ErrConfig)
			}
			break
		}
		if err := ValidPassphrase(in.Passphrase); err != nil {
			return ConfigView{}, fmt.Errorf("%w: %v", ErrConfig, err)
		}
		kdf, err := newKDF()
		if err != nil {
			return ConfigView{}, err
		}
		kek, err := kdf.derive(in.Passphrase)
		if err != nil {
			return ConfigView{}, err
		}
		next.KDF, next.SealedKey = kdf, box.Seal(base64.StdEncoding.EncodeToString(kek))
	case ModeMasterKey:
		if in.Passphrase != "" {
			return ConfigView{}, fmt.Errorf("%w: master_key 방식에는 복구 암호를 쓰지 않습니다", ErrConfig)
		}
		id := MasterKeyID(box)
		if in.MasterKeySaved && (next.MasterKeySavedAt == nil || next.MasterKeySavedID != id) {
			next.MasterKeySavedAt, next.MasterKeySavedID = &now, id
		}
		if !in.MasterKeySaved {
			next.MasterKeySavedAt, next.MasterKeySavedID = nil, ""
		}
		if next.MasterKeySavedAt == nil {
			return ConfigView{}, fmt.Errorf("%w: 백업에 master.key가 들어가지 않습니다. 키를 서버 밖에 따로 보관했는지 확인해 주세요", ErrConfig)
		}
		next.KDF, next.SealedKey = nil, ""
	default:
		return ConfigView{}, fmt.Errorf("%w: key_mode는 passphrase 또는 master_key입니다", ErrConfig)
	}
	restored, err := r.setting(ctx, settingRestored, &restoredMark{})
	if err != nil {
		return ConfigView{}, err
	}
	if next.Enabled != cur.Enabled || next.Cron != cur.Cron || restored || next.ScheduleSince.IsZero() {
		next.ScheduleSince = now
	}
	err = r.Store.Tx(ctx, func(tx *store.Store) error {
		t := &Runner{Store: tx}
		if err := t.saveSetting(ctx, settingConfig, next); err != nil {
			return err
		}
		return tx.DeleteSetting(ctx, settingRestored)
	})
	return next.view(), err
}

// UsesDestination은 일정이 이 저장소를 쓰는지다(저장소를 지우기 전에 확인한다).
func (r *Runner) UsesDestination(ctx context.Context, id string) (bool, error) {
	c, err := r.config(ctx)
	return err == nil && c.Enabled && c.DestinationID == id, err
}

// Status는 일정의 현재 상태다.
type Status struct {
	Running       bool       `json:"running"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	NextRunAt     *time.Time `json:"next_run_at"`
	// Stale은 켜 둔 일정이 백업을 만들지 못하고 있을 때다. StaleReason은 overdue(예정 시각을 넘김) 또는
	// restored(백업에서 복원한 서버라 owner가 설정을 확인할 때까지 멈춤)다.
	Stale       bool       `json:"stale"`
	StaleReason string     `json:"stale_reason"`
	RestoredAt  *time.Time `json:"restored_at"`
	MasterKeyID string     `json:"master_key_id"`

	marker string // 알림을 한 번만 보내기 위한 상태 이름
	due    bool   // 일정상 지금 백업해야 한다
}

func (r *Runner) status(ctx context.Context, c *config, runs []*store.ServerBackup) (*Status, error) {
	st := &Status{}
	if b := r.Store.SecretBox(); b != nil {
		st.MasterKeyID = MasterKeyID(b)
	}
	var lastRun time.Time
	for _, b := range runs {
		if b.CreatedAt.After(lastRun) {
			lastRun = b.CreatedAt
		}
		st.Running = st.Running || b.Status == "running"
		if b.Status == "done" && (st.LastSuccessAt == nil || b.CreatedAt.After(*st.LastSuccessAt)) {
			at := b.CreatedAt
			st.LastSuccessAt = &at
		}
	}
	if !c.Enabled {
		return st, nil
	}
	var mark restoredMark
	restored, err := r.setting(ctx, settingRestored, &mark)
	if err != nil {
		return nil, err
	}
	if restored {
		st.Stale, st.StaleReason, st.RestoredAt, st.marker = true, "restored", &mark.At, "restored:"+mark.At.Format(time.RFC3339)
		return st, nil
	}
	s, err := cronx.Parse(c.Cron)
	if err != nil {
		return nil, err
	}
	now := r.now()
	if lastRun.Before(c.ScheduleSince) {
		lastRun = c.ScheduleSince
	}
	next := s.Next(lastRun)
	st.due = !next.IsZero() && !now.Before(next)
	if !st.due && !next.IsZero() {
		st.NextRunAt = &next
	} else if n := s.Next(now); !n.IsZero() {
		st.NextRunAt = &n
	}
	base := c.ScheduleSince
	if st.LastSuccessAt != nil && st.LastSuccessAt.After(base) {
		base = *st.LastSuccessAt
	}
	if missed := s.Next(base); !missed.IsZero() && now.After(missed.Add(staleGrace)) {
		st.Stale, st.StaleReason, st.marker = true, "overdue", "overdue:"+missed.Format(time.RFC3339)
	}
	return st, nil
}

// Overview는 대시보드에 보일 설정, 상태, 기록이다.
func (r *Runner) Overview(ctx context.Context) (ConfigView, *Status, []*store.ServerBackup, error) {
	c, err := r.config(ctx)
	if err != nil {
		return ConfigView{}, nil, nil, err
	}
	runs, err := r.Store.ListServerBackups(ctx)
	if err != nil {
		return ConfigView{}, nil, nil, err
	}
	st, err := r.status(ctx, c, runs)
	return c.view(), st, runs, err
}
