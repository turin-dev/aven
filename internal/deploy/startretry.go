package deploy

import (
	"context"
	"slices"
	"sync"

	"github.com/turin-dev/aven/internal/store"
)

// startRetryState는 저장소 오류로 시작 조건을 확인하지 못한 배포다. DB를 쓸 수 없을 때도 기록해야 하므로 메모리에만 둔다.
// 서버가 다시 시작하면 queued 배포는 실패로 끝나고, waiting 배포는 첫 GateOnce가 다시 확인한다.
type startRetryState struct {
	mu        sync.Mutex
	unchecked map[string]bool // 마지막 확인에 실패한 배포(WaitStatusCheck로 보인다)
	stuck     map[string]bool // worker가 꺼냈지만 waiting으로도 바꾸지 못해 queued로 남은 배포
}

func (s *startRetryState) setUnchecked(depID string, v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !v {
		delete(s.unchecked, depID)
		return
	}
	if s.unchecked == nil {
		s.unchecked = map[string]bool{}
	}
	s.unchecked[depID] = true
}

func (s *startRetryState) isUnchecked(depID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unchecked[depID]
}

// keepWaiting은 더 기다리지 않는 배포의 기록을 지운다.
func (s *startRetryState) keepWaiting(waiting []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.unchecked {
		if !s.stuck[id] && !slices.Contains(waiting, id) {
			delete(s.unchecked, id)
		}
	}
}

// holdForRetry는 확인하지 못한 queued 배포를 waiting으로 돌려 게이트가 모든 조건을 다시 보게 한다. 큐에 바로 다시 넣으면
// worker가 그사이 들어온 더 새 배포를 오래된 것으로 볼 수 있다. waiting으로 바꾸지 못했으면 다음 GateOnce가 다시 바꾼다.
func (m *Manager) holdForRetry(ctx context.Context, depID string) bool {
	s := &m.startRetry
	s.setUnchecked(depID, true)
	ok, err := m.Store.TransitionDeployment(ctx, depID, store.DepQueued, store.DepWaiting, nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		if s.stuck == nil {
			s.stuck = map[string]bool{}
		}
		s.stuck[depID] = true
		m.log().Warn("hold deployment for another check", "deployment", depID, "err", err)
		return false
	}
	delete(s.stuck, depID)
	if !ok { // 그사이 취소되거나 대체됐다
		delete(s.unchecked, depID)
	}
	return ok
}

// holdStuck은 waiting으로 바꾸지 못했던 배포를 다시 바꾼다.
func (m *Manager) holdStuck(ctx context.Context) {
	m.startRetry.mu.Lock()
	ids := make([]string, 0, len(m.startRetry.stuck))
	for id := range m.startRetry.stuck {
		ids = append(ids, id)
	}
	m.startRetry.mu.Unlock()
	for _, id := range ids {
		if m.holdForRetry(ctx, id) {
			m.announceHeld(ctx, id)
		}
	}
}

// announceHeld는 뒤늦게 waiting이 된 배포의 상태와 대기 이유를 알린다. 저장소 오류는 이미 지나갔으므로 이유에서 뺀다.
func (m *Manager) announceHeld(ctx context.Context, depID string) {
	d, err := m.Store.GetDeployment(ctx, depID)
	if err != nil || d.Status != store.DepWaiting {
		return
	}
	m.DescribeGates(ctx, d)
	m.notifyStatus(d)
	if d.Gate != nil {
		m.emitWaiting(ctx, d, slices.DeleteFunc(slices.Clone(d.Gate.WaitingFor), func(r string) bool { return r == store.WaitStatusCheck }))
	}
}

// finishQueued는 worker가 꺼낸 queued 배포를 시작하지 않고 끝낸다. 끝 상태를 쓰지 못했으면 게이트가 다시 판단하도록 waiting으로 돌린다.
// 다른 쪽이 먼저 끝냈으면 holdForRetry는 아무것도 바꾸지 않는다.
func (m *Manager) finishQueued(ctx context.Context, d *store.Deployment, s store.DeployStatus, errMsg string) bool {
	if m.finishFrom(ctx, d, store.DepQueued, s, errMsg) {
		return true
	}
	m.holdForRetry(ctx, d.ID)
	return false
}
