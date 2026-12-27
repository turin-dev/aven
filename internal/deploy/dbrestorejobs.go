package deploy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

// 복원 작업(논리 백업·시점 복구)의 기록. 진행 중인 상태는 메모리에도 있지만 서버가 재시작해도 볼 수 있게 DB에 남긴다.

// finishRestoreJob은 복원 작업의 결과를 기록한다.
func (m *Manager) finishRestoreJob(ctx context.Context, id string, jobErr error, at time.Time) {
	status := "done"
	var msg *string
	if jobErr != nil {
		s := jobErr.Error()
		status, msg = "failed", &s
	}
	if err := m.Store.FinishDBRestoreJob(ctx, id, status, msg, at); err != nil {
		m.log().Warn("restore history", "job", id, "err", err)
	}
}

// LastRestoreOf는 백업의 마지막 복원 상태다. 서버가 재시작하기 전의 복원은 기록에서 읽는다(없으면 nil).
func (m *Manager) LastRestoreOf(ctx context.Context, backupID string) (*RestoreStatus, error) {
	if r := LastRestore(backupID); r != nil {
		return r, nil
	}
	j, err := m.Store.LastDBRestoreJob(ctx, store.RestoreJobBackup, backupID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &RestoreStatus{ID: j.ID, Status: j.Status, Error: derefStr(j.Error), Interrupted: j.Interrupted, TargetID: j.TargetInstanceID,
		StartedAt: j.StartedAt, FinishedAt: j.FinishedAt}, nil
}

// LastPITRRestoreOf는 원본 인스턴스의 마지막 시점 복원 상태다(없으면 nil).
func (m *Manager) LastPITRRestoreOf(ctx context.Context, sourceInstanceID string) (*PITRRestoreStatus, error) {
	if r := LastPITRRestore(sourceInstanceID); r != nil {
		return r, nil
	}
	j, err := m.Store.LastDBRestoreJob(ctx, store.RestoreJobPITR, sourceInstanceID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := &PITRRestoreStatus{ID: j.ID, Status: j.Status, Step: j.Step, Error: derefStr(j.Error), Interrupted: j.Interrupted,
		TargetServiceID: j.TargetServiceID, TargetInstance: j.TargetInstanceID, InPlace: j.InPlace, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt}
	if j.TargetTime != nil {
		r.TargetTime = *j.TargetTime
	}
	return r, nil
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// recoverDBJobs는 서버가 재시작하기 전에 끝나지 않은 복원과 검증을 끊긴 것으로 기록하고, 남은 임시 자원을 지우기 시작한다.
func (m *Manager) recoverDBJobs(ctx context.Context) {
	if err := m.Store.InterruptDBVerifications(ctx); err != nil {
		m.log().Warn("interrupted db verifications", "err", err)
	}
	jobs, err := m.Store.InterruptDBRestoreJobs(ctx)
	if err != nil {
		m.log().Warn("interrupted db restores", "err", err)
	}
	for _, j := range jobs {
		t, err := m.Load(ctx, j.TargetInstanceID)
		if err != nil {
			continue
		}
		kind := "dbbackup.restore_failed"
		if j.Type == store.RestoreJobPITR {
			kind = "pitr.restore_failed"
		}
		m.emit(ctx, t, kind, fmt.Sprintf("%s: 서버가 재시작해 DB 복원이 중단되었습니다. 데이터가 일부만 복원되었을 수 있으니 다시 복원하세요", t.Service.Name))
	}
	if err := m.Store.PruneDBJobHistory(ctx); err != nil {
		m.log().Warn("prune db job history", "err", err)
	}
	go m.cleanVerifications(ctx)
}
