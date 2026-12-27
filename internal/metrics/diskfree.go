package metrics

import (
	"context"
	"fmt"

	"github.com/turin-dev/aven/internal/store"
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

// checkDiskFree는 노드의 여유 공간 표본 하나를 보고 더 나쁜 단계로 갔으면 알린다. 값을 한 번도 보고하지 않은 노드의
// 0은 재지 못한다는 뜻이라 건너뛴다.
func (c *Collector) checkDiskFree(ctx context.Context, nodeID string, free uint64) {
	c.mu.Lock()
	prev, known := c.diskLevels[nodeID]
	if free == 0 && !known {
		c.mu.Unlock()
		return
	}
	level := nextDiskLevel(prev, free)
	if c.diskLevels == nil {
		c.diskLevels = map[string]int{}
	}
	c.diskLevels[nodeID] = level
	c.mu.Unlock()
	if level <= prev {
		return
	}
	n, err := c.Store.GetNode(ctx, nodeID)
	if err != nil {
		n = &store.Node{ID: nodeID, Name: nodeID}
	}
	kind, what := "node.disk_low", "부족합니다"
	if level == diskCritical {
		kind, what = "node.disk_critical", "거의 없습니다. 배포와 데이터베이스 쓰기가 실패할 수 있습니다"
	}
	c.emitNode(ctx, n, kind, fmt.Sprintf("노드 %s의 디스크 여유 공간이 %.1fGB로 %s", n.Name, float64(free)/1e9, what))
}
