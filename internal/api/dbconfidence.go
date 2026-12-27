package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/turin-dev/aven/internal/cronx"
	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
)

// 백업 신뢰: 복원 검증, 복원 작업 기록, 백업 누락 알림.

type dbVerificationsView struct {
	Supported bool                    `json:"supported"`
	Reason    string                  `json:"reason,omitempty"`
	Config    *store.DBVerifyConfig   `json:"config"`
	Runs      []*store.DBVerification `json:"runs"`
}

func (s *Server) listDBVerifications(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := s.loadInstance(w, r)
	if !ok {
		return
	}
	cfg, err := s.Store.GetDBVerifyConfig(ctx, c.in.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	runs, err := s.Store.ListDBVerifications(ctx, c.in.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	v := dbVerificationsView{Supported: true, Config: cfg, Runs: runs}
	if err := s.Deploy.DBVerifySupport(ctx, c.svc, c.in); err != nil {
		v.Supported, v.Reason = false, err.Error()
	}
	writeJSON(w, 200, v)
}

// startDBVerification은 백업을 임시 데이터베이스에 복원해 본다. body: {backup_id?}(비우면 최근 성공한 백업).
func (s *Server) startDBVerification(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadInstance(w, r)
	if !ok {
		return
	}
	var body struct {
		BackupID string `json:"backup_id"`
	}
	if r.ContentLength != 0 && !decode(w, r, &body) {
		return
	}
	v, err := s.Deploy.StartDBVerification(r.Context(), c.in, "manual", body.BackupID)
	if err != nil {
		code := 400
		if errors.Is(err, deploy.ErrVerifyBusy) || errors.Is(err, deploy.ErrVerifyNoBackup) {
			code = 409
		}
		writeErr(w, code, err.Error())
		return
	}
	s.audit(r, "database.verify_started", c.in.ID, fmt.Sprintf("%s (%s): 백업 %s의 복원 검증을 시작했습니다", c.svc.Name, c.env.Name, v.BackupID))
	writeJSON(w, 202, v)
}

func (s *Server) putDBVerifyConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := s.loadInstance(w, r)
	if !ok {
		return
	}
	cfg, err := s.Store.GetDBVerifyConfig(ctx, c.in.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	var body struct {
		Enabled *bool   `json:"enabled"`
		Cron    *string `json:"cron"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Enabled != nil {
		cfg.Enabled = *body.Enabled
	}
	if body.Cron != nil {
		cfg.Cron = strings.TrimSpace(*body.Cron)
	}
	if _, err := cronx.Parse(cfg.Cron); err != nil {
		writeErr(w, 400, "invalid cron: "+err.Error())
		return
	}
	// 끄는 것은 원격 노드로 옮긴 뒤에도 할 수 있어야 한다.
	if cfg.Enabled {
		if err := s.Deploy.DBVerifySupport(ctx, c.svc, c.in); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	if err := s.Store.SetDBVerifyConfig(ctx, c.in.ID, cfg); err != nil {
		s.storeErr(w, err)
		return
	}
	state := "껐습니다"
	if cfg.Enabled {
		state = "켰습니다(" + cfg.Cron + ")"
	}
	s.audit(r, "database.verify_schedule", c.in.ID, fmt.Sprintf("%s (%s): 정기 복원 검증을 %s", c.svc.Name, c.env.Name, state))
	writeJSON(w, 200, cfg)
}

// listDBRestores는 이 데이터베이스가 원본이거나 대상인 복원 작업의 기록이다.
func (s *Server) listDBRestores(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadInstance(w, r)
	if !ok {
		return
	}
	jobs, err := s.Store.ListDBRestoreJobs(r.Context(), c.in.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, 200, jobs)
}

func (s *Server) getDBBackupFreshness(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadInstance(w, r)
	if !ok {
		return
	}
	f, err := s.Deploy.BackupFreshnessFor(r.Context(), c.in.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, 200, f)
}

// maxAlertAfterHours는 백업 누락 알림 기준의 최댓값이다(1년).
const maxAlertAfterHours = 8760

// parseAlertAfterHours는 요청의 alert_after_hours를 읽는다: null = 자동, 0 = 끔, 1..8760 = 시간.
func parseAlertAfterHours(raw json.RawMessage) (*int, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil || n < 0 || n > maxAlertAfterHours {
		return nil, fmt.Errorf("alert_after_hours must be null (automatic), 0 (off) or 1..%d", maxAlertAfterHours)
	}
	return &n, nil
}
