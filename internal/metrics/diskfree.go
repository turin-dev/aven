package metrics

import (
	"context"
	"fmt"
)

// 노드 디스크 부족 알림. 여유 공간이 기준 아래로 내려가면 단계마다 한 번 알린다. 기준은 대시보드의 표시(web/lib/metrics.ts)와 같다.
// 여유 공간이 기준보다 20% 넘게 회복해야 그 단계를 다시 알린다(기준 근처에서 오르내릴 때 반복하지 않는다).
// 상태는 메모리에만 있어서 aven-server가 다시 시작하면 아직 부족한 노드를 한 번 더 알린다.
const (
	DiskLowBytes      = 10_000_000_000
	DiskCriticalBytes = 2_000_000_000
)

const (
	diskOK = iota
	diskLow
	diskCritical
)

// nextDiskLevel은 이전 단계와 지금 여유 공간으로 새 단계를 정한다.
func nextDiskLevel(prev int, free uint64) int {
	below := func(level int, limit uint64) bool {
		if prev >= level {
			limit += limit / 5
		}
		return free < limit
	}
	switch {
	case below(diskCritical, DiskCriticalBytes):
		return diskCritical
	case below(diskLow, DiskLowBytes):
		return diskLow
	}
	return diskOK
}

// diskState는 노드 하나의 디스크 단계와, 그 단계의 알림을 아직 저장하지 못한 프로젝트를 다시 찾기 위한 기록이다.
type diskState struct {
	level   int
	pending bool            // 알림을 끝내지 못했다. 다음 표본에서 이어서 보낸다
	sent    map[string]bool // 이 단계의 알림을 저장한 프로젝트
}

// checkDiskFree는 노드의 여유 공간 표본 하나를 보고 더 나쁜 단계로 갔으면 알린다. ok가 false면 옛 agent일 수 있어서
// 0이 아닌 값만 믿는다. 디스크가 가득 차면 이벤트 저장도 실패할 수 있으므로, 저장할 때까지 표본마다 다시 시도한다.
func (c *Collector) checkDiskFree(ctx context.Context, nodeID string, free uint64, ok bool) {
	if !ok && free == 0 {
		return
	}
	c.mu.Lock()
	if c.disks == nil {
		c.disks = map[string]*diskState{}
	}
	st := c.disks[nodeID]
	if st == nil {
		st = &diskState{}
		c.disks[nodeID] = st
	}
	c.mu.Unlock()
	// 표본은 한 goroutine이 차례로 처리한다(collectNodes).
	if level := nextDiskLevel(st.level, free); level != st.level {
		*st = diskState{level: level, pending: level > st.level, sent: map[string]bool{}}
	}
	if st.pending {
		st.pending = !c.sendDiskAlert(ctx, nodeID, free, st)
	}
}

// sendDiskAlert는 아직 받지 못한 프로젝트에 알리고, 모두 저장했는지 돌려준다.
func (c *Collector) sendDiskAlert(ctx context.Context, nodeID string, free uint64, st *diskState) bool {
	if c.Events == nil {
		return true
	}
	projects, err := c.Store.ProjectsOnNode(ctx, nodeID)
	if err != nil {
		return false
	}
	name := nodeID
	if n, err := c.Store.GetNode(ctx, nodeID); err == nil {
		name = n.Name
	}
	kind, what := "node.disk_low", "부족합니다"
	if st.level == diskCritical {
		kind, what = "node.disk_critical", "거의 없습니다. 배포와 데이터베이스 쓰기가 실패할 수 있습니다"
	}
	if c.Log != nil && len(st.sent) == 0 {
		c.Log.Warn("node disk space", "node", name, "kind", kind, "free_bytes", free)
	}
	msg := fmt.Sprintf("노드 %s의 디스크 여유 공간이 %.1fGB로 %s", name, float64(free)/1e9, what)
	done := true
	for _, p := range projects {
		if st.sent[p] {
			continue
		}
		if c.Events.TryEmitNamed(ctx, p, nil, nil, nil, kind, msg) != nil {
			done = false
			continue
		}
		st.sent[p] = true
	}
	return done
}
