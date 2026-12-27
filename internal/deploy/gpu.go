package deploy

import (
	"context"

	"github.com/turin-dev/aven/internal/logbook"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/sysstat"
)

// nodeGPUs는 노드의 GPU 수다. 원격 노드는 agent가 연결할 때 보고한 값이다.
func (m *Manager) nodeGPUs(ctx context.Context, nodeID string) int {
	if isLocal(nodeID) {
		return len(sysstat.GPUs(ctx))
	}
	n, err := m.Store.GetNode(ctx, nodeID)
	if err != nil {
		return 0
	}
	return len(n.GPUs)
}

// isKubernetes는 노드가 Kubernetes 클러스터인지다.
func (m *Manager) isKubernetes(ctx context.Context, nodeID string) bool {
	if isLocal(nodeID) {
		return false
	}
	n, err := m.Store.GetNode(ctx, nodeID)
	return err == nil && n.Runtime == node.RuntimeKubernetes
}

// kubernetesGPUs는 GPU 설정을 Kubernetes 노드에서 쓸 수 있는지다(정해진 개수만 되고 MPS 제한은 안 된다).
func kubernetesGPUs(sp *store.Spec) bool {
	return sp.GPUCount != nil && *sp.GPUCount > 0 && sp.GPUMemoryMB == nil && sp.GPUPercent == nil
}

// gpusNeeded는 replica 하나를 띄우려면 노드에 있어야 하는 GPU 수다(전체를 쓰는 서비스는 하나 이상).
func gpusNeeded(sp *store.Spec) int {
	switch {
	case sp.GPUCount == nil:
		return 0
	case *sp.GPUCount == store.GPUAll:
		return 1
	}
	return *sp.GPUCount
}

// warnGPU는 GPU를 쓰는 서비스를 GPU가 모자라 보이는 노드에 배포할 때 배포 로그에 경고를 남긴다.
// 감지가 안 되는 환경(WSL2의 컨테이너 안 aven-server 등)도 있어 막지는 않는다. 정말 없으면 docker run이 실패한다.
func (m *Manager) warnGPU(ctx context.Context, d *store.Deployment, b *logbook.Book) {
	need := gpusNeeded(&d.Spec)
	if need == 0 {
		return
	}
	ids := []string{nodeKey(d.NodeID)}
	for _, p := range d.Spec.Placement {
		if nodeKey(p.NodeID) != ids[0] {
			ids = append(ids, nodeKey(p.NodeID))
		}
	}
	for _, id := range ids {
		// Kubernetes 노드는 GPU를 보고하지 않는다. GPU가 있는 노드는 클러스터의 스케줄러가 고른다.
		if m.isKubernetes(ctx, id) {
			continue
		}
		if have := m.nodeGPUs(ctx, id); have < need {
			b.Printf("WARN: 이 서비스는 GPU %d개가 필요한데 노드 %s에서 찾은 GPU는 %d개입니다. NVIDIA 드라이버와 NVIDIA Container Toolkit을 확인하고, 원격 노드면 aven-agent를 최신 버전으로 다시 시작하세요", need, id, have)
		}
	}
}
