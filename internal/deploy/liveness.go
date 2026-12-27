package deploy

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

// 실행 중 헬스체크: 배포가 live가 된 뒤에도 배포 때 쓴 healthcheck로 모든 replica를 계속 검사한다.
// 프로세스는 살아 있지만 응답하지 않는 replica는 docker 이벤트(WatchCrashes)로는 알 수 없다.
//
//   - 연속 livenessFailures번 실패하면 service.unhealthy, 다시 응답하면 service.recovered 이벤트를 한 번씩 낸다.
//   - liveness_check가 "restart"면 비정상 replica를 재시작한다. 회복 없이 restart_max_retries번 재시작했으면 멈춘다.
//   - 새로 시작한 컨테이너는 처음 응답할 때까지 healthcheck_timeout_s 동안 실패를 세지 않는다.
//   - 노드에 닿지 못해서 확인하지 못한 것은 실패로 세지 않는다.
//
// 상태는 메모리에만 있다. aven-server가 다시 시작하면 처음부터 센다.

// LivenessInterval은 실행 중 헬스체크 주기다.
const LivenessInterval = 30 * time.Second

const (
	livenessFailures     = 3
	livenessProbeTimeout = 20 * time.Second
	livenessStopMargin   = time.Minute // 재시작 제한 시간 = 종료 대기 시간 + 이 값
	livenessParallel     = 16
)

// ReplicaHealth는 실행 중 헬스체크에 실패하고 있는 replica다.
type ReplicaHealth struct {
	Container string    `json:"container"`
	NodeID    string    `json:"node_id"`
	Since     time.Time `json:"since"`    // 연속 실패가 시작된 시각
	Detail    string    `json:"detail"`   // 마지막 실패 이유
	Restarts  int       `json:"restarts"` // 회복 없이 재시작한 횟수
}

type livenessRecord struct {
	instanceID string
	nodeID     string
	startedAt  time.Time // 컨테이너가 시작한 시각(바뀌면 새로 시작한 것이다)
	graceUntil time.Time
	fails      int
	since      time.Time
	detail     string
	unhealthy  bool
	restarts   int
	gaveUp     bool
}

type livenessState struct {
	mu   sync.Mutex
	recs map[string]*livenessRecord // 컨테이너 이름 →
	// restarts는 진행 중인 재시작이다. 오래 걸리는 재시작이 다른 replica의 검사를 막지 않도록 검사와 따로 돈다(테스트가 끝을 기다린다).
	restarts sync.WaitGroup
}

type livenessTarget struct {
	t      *Target
	d      *store.Deployment
	nodeID string
	name   string
}

type livenessAction int

const (
	livenessNone livenessAction = iota
	livenessUnhealthy
	livenessRecovered
	livenessRestart
	livenessGiveUp
)

// observe는 검사 결과 하나를 기록하고 할 일을 정한다. 비정상이 된 순간에는 unhealthy가 먼저이고, 재시작은 다음 실패 때 한다.
func (r *livenessRecord) observe(ok bool, detail string, restart bool, maxRestarts int, now time.Time) livenessAction {
	if ok {
		was := r.unhealthy
		r.fails, r.unhealthy, r.restarts, r.gaveUp, r.detail = 0, false, 0, false, ""
		r.graceUntil = time.Time{}
		if was {
			return livenessRecovered
		}
		return livenessNone
	}
	if now.Before(r.graceUntil) {
		return livenessNone
	}
	if r.fails == 0 && !r.unhealthy {
		r.since = now
	}
	r.fails++
	r.detail = detail
	if r.fails < livenessFailures {
		return livenessNone
	}
	if !r.unhealthy {
		r.unhealthy = true
		return livenessUnhealthy
	}
	if !restart || r.gaveUp {
		return livenessNone
	}
	if r.restarts >= maxRestarts {
		r.gaveUp = true
		return livenessGiveUp
	}
	return livenessRestart
}

// LivenessLoop은 every마다 실행 중인 모든 replica를 검사한다.
func (m *Manager) LivenessLoop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		m.livenessTick(ctx)
	}
}

func (m *Manager) livenessTick(ctx context.Context) {
	targets, unknown, err := m.livenessTargets(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.log().Warn("liveness: list instances", "err", err)
		}
		return
	}
	seen := make(map[string]bool, len(targets))
	for _, lt := range targets {
		seen[lt.name] = true
	}
	m.liveness.mu.Lock()
	for name, r := range m.liveness.recs {
		// 이번에 읽지 못한 인스턴스의 기록은 남긴다. 지우면 재시작 한도가 처음으로 돌아간다.
		if !seen[name] && !unknown[r.instanceID] {
			delete(m.liveness.recs, name)
		}
	}
	m.liveness.mu.Unlock()

	slots := make(chan struct{}, livenessParallel)
	var wg sync.WaitGroup
	for _, lt := range targets {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			m.checkLiveness(ctx, lt)
		}()
	}
	wg.Wait()
}

// livenessTargets는 지금 검사할 replica와, 저장소 오류로 상태를 읽지 못한 인스턴스다. 꺼진 노드의 replica도 넣어서 기록을 지우지 않는다(checkLiveness가 건너뛴다).
func (m *Manager) livenessTargets(ctx context.Context) ([]livenessTarget, map[string]bool, error) {
	insts, err := m.Store.ListInstances(ctx)
	if err != nil {
		return nil, nil, err
	}
	var out []livenessTarget
	unknown := map[string]bool{}
	for _, in := range insts {
		if in.Status != store.InstOnline || in.CurrentDeploymentID == nil || in.LivenessCheck == store.LivenessOff {
			continue
		}
		t, err := m.Load(ctx, in.ID)
		if err != nil {
			unknown[in.ID] = !errors.Is(err, store.ErrNotFound)
			continue
		}
		if t.Instance.CurrentDeploymentID == nil {
			continue
		}
		d, err := m.Store.GetDeployment(ctx, *t.Instance.CurrentDeploymentID)
		if err != nil {
			unknown[in.ID] = !errors.Is(err, store.ErrNotFound)
			continue
		}
		if d.Status != store.DepLive || d.Spec.CronSchedule != nil || d.Spec.HealthcheckType == "none" {
			continue
		}
		for _, g := range d.Groups() {
			for _, c := range g.Containers {
				out = append(out, livenessTarget{t: t, d: d, nodeID: nodeKey(g.NodeID), name: c})
			}
		}
	}
	return out, unknown, nil
}

// probeChecker는 검사 자체의 실패(노드 연결, 시간 초과)를 앱의 실패와 구분해 돌려주는 드라이버다.
type probeChecker interface {
	CheckProbe(ctx context.Context, name, network, kind string, port int, path string) (ok bool, detail string, err error)
}

// livenessBusy는 aven이 이 컨테이너를 멈추거나 바꾸는 중인지다.
func (m *Manager) livenessBusy(lt livenessTarget) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.drain[lt.name] || m.paused[lt.t.Instance.ID]
}

func (m *Manager) checkLiveness(ctx context.Context, lt livenessTarget) {
	if !m.nodeOnline(lt.nodeID) || m.livenessBusy(lt) {
		return
	}
	drv := m.driverForNode(lt.nodeID)
	pctx, cancel := context.WithTimeout(ctx, livenessProbeTimeout)
	defer cancel()
	st := m.livenessContainer(pctx, drv, lt.name)
	if st == nil {
		return // 없거나 멈춘 컨테이너는 reconcile과 crash 감지가 맡는다
	}
	kind := "http"
	if lt.d.Spec.HealthcheckType == "tcp" {
		kind = "tcp"
	}
	network, port, path := EnvNetwork(lt.t.Env.ID), lt.d.Spec.EffectivePort(lt.d.Env), lt.d.Spec.HealthcheckPath
	var ok bool
	var detail string
	var perr error
	switch d := drv.(type) {
	case probeChecker:
		ok, detail, perr = d.CheckProbe(pctx, lt.name, network, kind, port, path)
	case *node.Docker:
		ok, detail = node.ProbeState(pctx, st, network, kind, port, path)
	default:
		ok, detail = drv.Probe(pctx, lt.name, network, kind, port, path)
	}
	// 검사하지 못했으면 앱이 건강한지 모른다. 기록을 그대로 둔다.
	if perr != nil || (!ok && pctx.Err() != nil) || ctx.Err() != nil || m.livenessBusy(lt) {
		return
	}
	if !ok {
		// 검사하는 사이 노드가 끊기거나 컨테이너가 다시 시작했으면 앱의 실패가 아니다.
		if !m.nodeOnline(lt.nodeID) {
			return
		}
		rctx, rcancel := context.WithTimeout(ctx, livenessProbeTimeout)
		again := m.livenessContainer(rctx, drv, lt.name)
		rcancel()
		if again == nil || !again.StartedAt.Equal(st.StartedAt) {
			return
		}
	}

	in := lt.t.Instance
	restart := in.LivenessCheck == store.LivenessRestart && !m.IsSelfService(in.ServiceID)
	now := time.Now()
	m.liveness.mu.Lock()
	if m.liveness.recs == nil {
		m.liveness.recs = map[string]*livenessRecord{}
	}
	r := m.liveness.recs[lt.name]
	if r == nil {
		r = &livenessRecord{instanceID: in.ID, nodeID: lt.nodeID}
		m.liveness.recs[lt.name] = r
	}
	if !r.startedAt.Equal(st.StartedAt) {
		r.startedAt = st.StartedAt
		r.fails = 0
		r.graceUntil = st.StartedAt.Add(time.Duration(lt.d.Spec.HealthcheckTimeoutS) * time.Second)
	}
	action := r.observe(ok, detail, restart, lt.d.Spec.RestartMaxRetries, now)
	restarts := r.restarts
	m.liveness.mu.Unlock()

	where := fmt.Sprintf("%s (%s): 레플리카 %s", lt.t.Service.Name, lt.t.Env.Name, lt.name)
	switch action {
	case livenessUnhealthy:
		m.emit(ctx, lt.t, "service.unhealthy", fmt.Sprintf("%s가 헬스체크에 %d번 연속 응답하지 않았습니다 (%s)", where, livenessFailures, detail))
	case livenessRecovered:
		m.emit(ctx, lt.t, "service.recovered", where+"가 헬스체크에 다시 응답합니다")
	case livenessGiveUp:
		m.emit(ctx, lt.t, "service.unhealthy", fmt.Sprintf("%s를 %d번 재시작했지만 회복하지 않아 자동 재시작을 멈췄습니다 (%s)", where, restarts, detail))
	case livenessRestart:
		m.livenessRestart(ctx, lt, drv, where)
	}
}

// livenessContainer는 실행 중인 컨테이너의 상태다. 실행 중이 아니거나 확인할 수 없으면 nil.
func (m *Manager) livenessContainer(ctx context.Context, drv Driver, name string) *node.ContainerState {
	states, err := drv.InspectMany(ctx, []string{name})
	if err != nil {
		return nil
	}
	if st := states[name]; st != nil && st.Running && !st.Pending() {
		return st
	}
	return nil
}

// livenessRestart는 replica 하나를 재시작한다. 검사하는 사이 배포나 설정이 바뀌었으면 하지 않는다.
func (m *Manager) livenessRestart(ctx context.Context, lt livenessTarget, drv Driver, where string) {
	in, err := m.Store.GetInstance(ctx, lt.t.Instance.ID)
	if err != nil || in.Status != store.InstOnline || in.LivenessCheck != store.LivenessRestart ||
		in.CurrentDeploymentID == nil || *in.CurrentDeploymentID != lt.d.ID {
		return
	}
	// 확인과 표시를 한 번에 해서 배포 전환이나 scale이 멈추는 컨테이너를 다시 띄우지 않는다.
	m.mu.Lock()
	if m.drain[lt.name] || m.paused[in.ID] {
		m.mu.Unlock()
		return
	}
	m.drain[lt.name] = true
	m.mu.Unlock()
	m.liveness.restarts.Add(1)
	go func() {
		defer m.liveness.restarts.Done()
		m.livenessRestartNow(ctx, lt, drv, where)
	}()
}

// livenessRestartNow는 drain으로 표시한 replica를 다시 시작한다. drain 표시가 있는 동안은 검사하지 않으므로 겹쳐 돌지 않는다.
func (m *Manager) livenessRestartNow(ctx context.Context, lt livenessTarget, drv Driver, where string) {
	grace := lt.d.Spec.DrainGrace(10)
	rctx, cancel := context.WithTimeout(ctx, time.Duration(grace)*time.Second+livenessStopMargin)
	err := drv.Restart(rctx, lt.name, grace)
	cancel()
	m.undrain(lt.name)

	m.liveness.mu.Lock()
	n := 0
	if r := m.liveness.recs[lt.name]; r != nil {
		r.restarts++
		r.fails = 0
		n = r.restarts
	}
	m.liveness.mu.Unlock()
	if err != nil {
		m.log().Warn("liveness: restart", "container", lt.name, "node", lt.nodeID, "err", err)
		return
	}
	m.emit(ctx, lt.t, "service.restarted", fmt.Sprintf("%s가 헬스체크에 응답하지 않아 다시 시작했습니다 (%d/%d)", where, n, lt.d.Spec.RestartMaxRetries))
}

// UnhealthyReplicas는 지금 실행 중 헬스체크에 실패하고 있는 인스턴스의 replica다.
func (m *Manager) UnhealthyReplicas(in *store.Instance) []ReplicaHealth {
	out := []ReplicaHealth{}
	if in.Status != store.InstOnline || in.LivenessCheck == store.LivenessOff {
		return out
	}
	m.liveness.mu.Lock()
	defer m.liveness.mu.Unlock()
	for name, r := range m.liveness.recs {
		if r.instanceID == in.ID && r.unhealthy {
			out = append(out, ReplicaHealth{Container: name, NodeID: r.nodeID, Since: r.since.UTC(), Detail: r.detail, Restarts: r.restarts})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Container < out[b].Container })
	return out
}
