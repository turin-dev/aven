package deploy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

// 정기 백업이 기록(dbb_, bak_)을 만들기도 전에 실패하는 경우(DB나 노드가 offline, 저장소가 없음)의 알림이다.
// 기록이 생긴 뒤의 실패는 백업 작업이 스스로 이벤트를 낸다. 일정이 매 분이어도 알림이 쏟아지지 않게
// store.ClaimBackupAlert가 간격을 정하고, 그 상태는 서버를 다시 시작해도 남는다.

// scheduledDBBackupResult는 정기 DB 백업을 시작한 결과(err)를 처리한다.
func (m *Manager) scheduledDBBackupResult(ctx context.Context, in *store.Instance, now time.Time, err error) {
	const kind = "dbbackup.failed"
	if !m.scheduledBackupFailed(ctx, kind, in.ID, now, err) || m.Events == nil {
		return
	}
	svc, serr := m.Store.GetService(ctx, in.ServiceID)
	if serr != nil {
		return // 그 사이 지워졌다
	}
	m.Events.Emit(ctx, svc.ProjectID, &in.EnvironmentID, &svc.ID, kind, fmt.Sprintf("%s: 정기 DB 백업을 시작하지 못했습니다: %v", svc.Name, err))
}

// scheduledVolumeBackupResult는 정기 볼륨 백업을 시작한 결과(err)를 처리한다.
func (m *Manager) scheduledVolumeBackupResult(ctx context.Context, v *store.Volume, now time.Time, err error) {
	const kind = "volume.backup.failed"
	if !m.scheduledBackupFailed(ctx, kind, v.ID, now, err) {
		return
	}
	m.emitVolume(ctx, v, kind, fmt.Sprintf("볼륨 %s 정기 백업을 시작하지 못했습니다: %v", v.Name, err))
}

// scheduledBackupFailed는 결과를 기록하고, 지금 실패를 알려야 하는지 돌려준다.
func (m *Manager) scheduledBackupFailed(ctx context.Context, kind, targetID string, now time.Time, err error) bool {
	if err == nil {
		if rerr := m.Store.RecoverBackupAlert(ctx, kind, targetID); rerr != nil {
			m.log().Warn("scheduled backup alert state", "target", targetID, "err", rerr)
		}
		return false
	}
	m.log().Warn("scheduled backup", "kind", kind, "target", targetID, "err", err)
	if errors.Is(err, ErrDBBusy) || ctx.Err() != nil {
		return false // 앞선 백업·복원이 아직 돌고 있거나 서버가 끝나는 중이다: 백업이 실패한 것이 아니다
	}
	ok, cerr := m.Store.ClaimBackupAlert(ctx, kind, targetID, now)
	if cerr != nil {
		m.log().Warn("scheduled backup alert state", "target", targetID, "err", cerr)
	}
	return ok
}
