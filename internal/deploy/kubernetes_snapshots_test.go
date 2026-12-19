package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

// snapshotHub answers a cluster controller's volume and snapshot operations.
type snapshotHub struct{ ops []string }

func (h *snapshotHub) Online(string) bool { return true }
func (h *snapshotHub) Reply(context.Context, string, agentprotocol.Message) error {
	return nil
}
func (h *snapshotHub) CallStream(_ context.Context, _, op string, req, res any, _ func(json.RawMessage)) error {
	switch op {
	case agentprotocol.OpVolumeEnsure:
		return nil
	case agentprotocol.OpKubernetesVolumeSnapshotCreate, agentprotocol.OpKubernetesVolumeSnapshotDelete, agentprotocol.OpKubernetesVolumeSnapshotRestore:
		r := req.(agentprotocol.KubernetesVolumeSnapshotRequest)
		h.ops = append(h.ops, op+" "+r.Volume+" "+r.Snapshot)
		if op == agentprotocol.OpKubernetesVolumeSnapshotCreate {
			return setResult(res, agentprotocol.KubernetesVolumeSnapshotResult{SizeBytes: 4096})
		}
		return nil
	}
	return fmt.Errorf("unexpected agent operation %s", op)
}

func TestSnapshotBackupLifecycle(t *testing.T) {
	f := newScaleFixture(t)
	ctx := context.Background()
	info := store.NodeInfo{Runtime: node.RuntimeKubernetes, RuntimeNamespace: "aven", RuntimeCapabilities: []string{node.RuntimeCapabilityAvenWorkloads}}
	if err := f.st.SetNodeInfo(ctx, f.rid, store.NodeAddress{}, info); err != nil {
		t.Fatal(err)
	}
	in := f.in
	in.NodeID, in.Placement = f.rid, nil
	if err := f.st.UpdateInstanceConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	v := &store.Volume{ProjectID: f.svc.ProjectID, EnvironmentID: f.env.ID, InstanceID: &in.ID, Name: "data", MountPath: "/data", BackupMethod: store.BackupMethodSnapshot}
	if err := f.st.CreateVolume(ctx, v); err != nil {
		t.Fatal(err)
	}
	hub := &snapshotHub{}
	f.m.Agents = hub

	b, err := f.m.CreateBackupSync(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := f.st.GetBackup(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := "aven-bak-" + strings.TrimPrefix(b.ID, "bak_")
	if saved.Kind != store.BackupMethodSnapshot || saved.Path != store.SnapshotBackupPrefix+snapshot || saved.SizeBytes != 4096 || saved.Status != "done" {
		t.Fatalf("snapshot backup = %+v", saved)
	}
	if err := f.m.RestoreBackupSync(ctx, saved); err != nil {
		t.Fatal(err)
	}
	if err := f.m.DeleteBackup(ctx, saved); err != nil {
		t.Fatal(err)
	}
	want := []string{
		agentprotocol.OpKubernetesVolumeSnapshotCreate + " " + v.DockerName + " " + snapshot,
		agentprotocol.OpKubernetesVolumeSnapshotRestore + " " + v.DockerName + " " + snapshot,
		agentprotocol.OpKubernetesVolumeSnapshotDelete + " " + v.DockerName + " " + snapshot,
	}
	if strings.Join(hub.ops, "\n") != strings.Join(want, "\n") {
		t.Fatalf("agent operations:\n%s\nwant:\n%s", strings.Join(hub.ops, "\n"), strings.Join(want, "\n"))
	}
}
