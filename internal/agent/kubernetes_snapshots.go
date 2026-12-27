package agent

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/node"
)

var volumeSnapshotNameRe = regexp.MustCompile(`^aven-bak-[a-z0-9]{4,64}$`)

// kubernetesVolumeSnapshot creates, deletes or restores a VolumeSnapshot of an Aven PVC in the
// controller's namespace.
func (h *Handler) kubernetesVolumeSnapshot(ctx context.Context, op string, payload []byte) (any, error) {
	if h.Runtime != node.RuntimeKubernetes || h.Kubernetes == nil || h.KubernetesNamespace == "" {
		return nil, errors.New("volume snapshots need a Kubernetes controller with a namespace")
	}
	var r agentprotocol.KubernetesVolumeSnapshotRequest
	if err := decodeStrict(payload, &r); err != nil {
		return nil, err
	}
	if !volumeRe.MatchString(r.Volume) || !volumeSnapshotNameRe.MatchString(r.Snapshot) {
		return nil, fmt.Errorf("volume %q or snapshot %q is not allowed", r.Volume, r.Snapshot)
	}
	switch op {
	case agentprotocol.OpKubernetesVolumeSnapshotCreate:
		size, err := h.Kubernetes.CreateVolumeSnapshot(ctx, h.KubernetesNamespace, r.Volume, r.Snapshot)
		if err != nil {
			return nil, err
		}
		return agentprotocol.KubernetesVolumeSnapshotResult{SizeBytes: size}, nil
	case agentprotocol.OpKubernetesVolumeSnapshotDelete:
		return nil, h.Kubernetes.DeleteVolumeSnapshot(ctx, h.KubernetesNamespace, r.Snapshot)
	default:
		return nil, h.Kubernetes.RestoreVolumeSnapshot(ctx, h.KubernetesNamespace, r.Volume, r.Snapshot)
	}
}
