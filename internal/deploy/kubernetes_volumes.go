package deploy

import (
	"context"
	"fmt"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

// kubernetesDefaultVolumeMB is the PVC request Aven uses when a volume has no size limit.
const kubernetesDefaultVolumeMB = 1024

// CheckVolumeGrowth rejects raising the size limit of a deployed Kubernetes volume when its
// StorageClass, as last reported by the cluster, does not allow volume expansion. The PVC exists
// only after the first deployment, so volumes that have not been deployed can take any limit.
// A volume without an explicit class got the cluster default at provisioning time, which may
// differ from today's default, so the controller checks its bound class instead.
func (m *Manager) CheckVolumeGrowth(ctx context.Context, v *store.Volume, limitMB *int) error {
	if v.InstanceID == nil {
		return nil
	}
	in, err := m.Store.GetInstance(ctx, *v.InstanceID)
	if err != nil || in.CurrentDeploymentID == nil {
		return nil
	}
	n, err := m.Store.GetNode(ctx, m.homeNode(ctx, in))
	if err != nil {
		return nil
	}
	return volumeGrowthBlocked(n, v, limitMB)
}

func volumeGrowthBlocked(n *store.Node, v *store.Volume, limitMB *int) error {
	if n.Runtime != node.RuntimeKubernetes || limitMB == nil || v.StorageClass == "" {
		return nil
	}
	currentMB := kubernetesDefaultVolumeMB
	if v.SizeLimitMB != nil {
		currentMB = *v.SizeLimitMB
	}
	if *limitMB <= currentMB {
		return nil
	}
	class, found := node.FindStorageClass(n.StorageClasses, v.StorageClass)
	if !found || class.AllowVolumeExpansion {
		return nil
	}
	return fmt.Errorf("StorageClass %q on %s does not allow volume expansion, so this volume cannot grow past %d MiB; keep the current limit or create a new volume", class.Name, n.Name, currentMB)
}
