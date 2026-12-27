package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/node"
)

// kubernetesDriver maps Aven's runtime contract to Kubernetes workload resources.
// It deliberately does not embed remoteDriver: promoted Docker operations could
// otherwise be sent to an agent that has no Docker daemon.
type kubernetesDriver struct {
	hub       AgentCaller
	nodeID    string
	namespace string
}

var _ Driver = (*kubernetesDriver)(nil)
var _ sourceBuildAgent = (*kubernetesDriver)(nil)
var _ volumeSnapshotter = (*kubernetesDriver)(nil)

func (d *kubernetesDriver) createVolumeSnapshot(ctx context.Context, volume, snapshot string) (int64, error) {
	ctx, cancel := withLongDeadline(ctx, 6*time.Hour)
	defer cancel()
	var result agentprotocol.KubernetesVolumeSnapshotResult
	err := d.call(ctx, agentprotocol.OpKubernetesVolumeSnapshotCreate, agentprotocol.KubernetesVolumeSnapshotRequest{Volume: volume, Snapshot: snapshot}, &result)
	return result.SizeBytes, err
}

func (d *kubernetesDriver) deleteVolumeSnapshot(ctx context.Context, volume, snapshot string) error {
	return d.call(ctx, agentprotocol.OpKubernetesVolumeSnapshotDelete, agentprotocol.KubernetesVolumeSnapshotRequest{Volume: volume, Snapshot: snapshot}, nil)
}

func (d *kubernetesDriver) restoreVolumeSnapshot(ctx context.Context, volume, snapshot string) error {
	ctx, cancel := withLongDeadline(ctx, 6*time.Hour)
	defer cancel()
	return d.call(ctx, agentprotocol.OpKubernetesVolumeSnapshotRestore, agentprotocol.KubernetesVolumeSnapshotRequest{Volume: volume, Snapshot: snapshot}, nil)
}

// The source and build operations are runtime-neutral agent operations. A cluster controller
// serves them when it was installed with builds enabled, building with its BuildKit.
func (d *kubernetesDriver) agentOps() *remoteDriver { return &remoteDriver{hub: d.hub, node: d.nodeID} }

func (d *kubernetesDriver) fetchSource(ctx context.Context, req agentprotocol.FetchRequest, out func(string)) (*agentprotocol.FetchResult, error) {
	return d.agentOps().fetchSource(ctx, req, out)
}

func (d *kubernetesDriver) uploadSource(ctx context.Context, src io.Reader, rootDir string) (*agentprotocol.FetchResult, error) {
	return d.agentOps().uploadSource(ctx, src, rootDir)
}

func (d *kubernetesDriver) buildImage(ctx context.Context, req agentprotocol.BuildRequest, out func(string)) (string, error) {
	return d.agentOps().buildImage(ctx, req, out)
}

func (d *kubernetesDriver) cleanupSource(ctx context.Context, workspace string) {
	d.agentOps().cleanupSource(ctx, workspace)
}

func (d *kubernetesDriver) EgressStatus(ctx context.Context, envID string) (*node.EgressStatus, error) {
	var status node.EgressStatus
	err := d.call(ctx, agentprotocol.OpEgressStatus, agentprotocol.EgressStatusRequest{
		Namespace: d.namespace, EnvID: envID,
	}, &status)
	if err != nil {
		return nil, err
	}
	return &status, nil
}

func (d *kubernetesDriver) EgressEnsure(ctx context.Context, blocked []string) (*node.EgressEnsureResult, error) {
	var result node.EgressEnsureResult
	err := d.call(ctx, agentprotocol.OpEgressEnsure, agentprotocol.EgressEnsureRequest{
		Namespace: d.namespace, Blocked: blocked,
	}, &result)
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (d *kubernetesDriver) call(ctx context.Context, op string, request, result any) error {
	return d.stream(ctx, op, request, result, nil)
}

func (d *kubernetesDriver) stream(ctx context.Context, op string, request, result any, onChunk func(json.RawMessage)) error {
	if d.hub == nil {
		return agentprotocol.ErrOffline
	}
	if d.namespace == "" {
		return errors.New("Kubernetes workload namespace is not configured for this node")
	}
	err := d.hub.CallStream(ctx, d.nodeID, op, request, result, onChunk)
	if errors.Is(err, agentprotocol.ErrOffline) {
		return fmt.Errorf("node %s: %w", d.nodeID, err)
	}
	var remoteErr *agentprotocol.RemoteError
	if errors.As(err, &remoteErr) && remoteErr.Msg == node.ErrNoContainer.Error() {
		return node.ErrNoContainer
	}
	return err
}

func (d *kubernetesDriver) Pull(ctx context.Context, image string, auth *node.RegistryAuth, out func(string)) error {
	err := d.call(ctx, agentprotocol.OpKubernetesImagePull, agentprotocol.KubernetesImagePullRequest{
		Namespace: d.namespace, Image: image, Auth: auth,
	}, nil)
	if err == nil && out != nil {
		out("Kubernetes registry credentials are ready; the cluster will pull the image when the workload starts")
	}
	return err
}

// Kubernetes does not keep a node-local image cache that Aven can inspect.
// Returning false makes the normal deploy path refresh registry credentials.
func (d *kubernetesDriver) ImageExists(context.Context, string) bool { return false }

func (d *kubernetesDriver) ImageDigest(_ context.Context, image string) (string, error) {
	if _, digest, ok := strings.Cut(image, "@"); ok {
		return digest, nil
	}
	return "", nil
}

func (d *kubernetesDriver) ExposedPorts(context.Context, string) []int    { return nil }
func (d *kubernetesDriver) ImagesByRepo(context.Context, string) []string { return nil }
func (d *kubernetesDriver) RemoveImage(context.Context, string)           {}

func (d *kubernetesDriver) EnsureNamedNetwork(ctx context.Context, name string, labels map[string]string) error {
	return d.call(ctx, agentprotocol.OpNetworkEnsure, agentprotocol.NetworkRequest{Name: name, Labels: labels}, nil)
}

func (d *kubernetesDriver) RemoveNetwork(ctx context.Context, name string, _ ...string) error {
	return d.call(ctx, agentprotocol.OpNetworkRemove, agentprotocol.NetworkRequest{Name: name}, nil)
}

func (d *kubernetesDriver) EnsureVolume(ctx context.Context, name string, labels map[string]string) error {
	return d.call(ctx, agentprotocol.OpVolumeEnsure, agentprotocol.VolumeRequest{Name: name, Labels: labels}, nil)
}

func (d *kubernetesDriver) EnsureVolumeWithOptions(ctx context.Context, name string, labels map[string]string, storageClass, accessMode string) error {
	return d.call(ctx, agentprotocol.OpVolumeEnsure, agentprotocol.VolumeRequest{
		Name: name, Labels: labels, StorageClass: storageClass, AccessMode: accessMode,
	}, nil)
}

func (d *kubernetesDriver) RemoveVolume(ctx context.Context, name string) error {
	return d.call(ctx, agentprotocol.OpVolumeRemove, agentprotocol.VolumeRequest{Name: name}, nil)
}

func (d *kubernetesDriver) Run(ctx context.Context, spec node.RunSpec) error {
	return d.call(ctx, agentprotocol.OpKubernetesWorkloadApply, agentprotocol.KubernetesWorkloadRequest{
		Namespace: d.namespace, OwnerID: kubernetes.WorkloadOwnerID(spec.Name), Spec: spec,
	}, nil)
}

func (d *kubernetesDriver) RunToCompletion(ctx context.Context, spec node.RunSpec, out func(stream, line string)) (int, error) {
	ctx, cancel := withLongDeadline(ctx, 24*time.Hour)
	defer cancel()
	var result agentprotocol.RunResult
	err := d.stream(ctx, agentprotocol.OpKubernetesWorkloadRun, agentprotocol.KubernetesWorkloadRunRequest{
		Namespace: d.namespace, OwnerID: kubernetes.WorkloadOwnerID(spec.Name), Spec: spec,
	}, &result, func(data json.RawMessage) {
		var chunk agentprotocol.RunChunk
		if out != nil && json.Unmarshal(data, &chunk) == nil {
			out(chunk.Stream, chunk.Line)
		}
	})
	if err != nil {
		return -1, err
	}
	return result.ExitCode, nil
}

func (d *kubernetesDriver) action(ctx context.Context, name, action string, grace int) error {
	_ = grace // Kubernetes termination grace is configured on the Pod template.
	return d.call(ctx, agentprotocol.OpKubernetesWorkloadAction, agentprotocol.KubernetesWorkloadActionRequest{
		Namespace: d.namespace, Name: name, Action: action,
	}, nil)
}

func (d *kubernetesDriver) Start(ctx context.Context, name string) error {
	return d.action(ctx, name, "start", 0)
}

func (d *kubernetesDriver) Stop(ctx context.Context, name string, grace int) error {
	return d.action(ctx, name, "stop", grace)
}

func (d *kubernetesDriver) Restart(ctx context.Context, name string, grace int) error {
	return d.action(ctx, name, "restart", grace)
}

func (d *kubernetesDriver) Remove(ctx context.Context, name string, _ int) error {
	return d.call(ctx, agentprotocol.OpKubernetesWorkloadDelete, agentprotocol.KubernetesWorkloadDeleteRequest{
		Namespace: d.namespace, OwnerID: kubernetes.WorkloadOwnerID(name), Name: name,
	}, nil)
}

func (d *kubernetesDriver) Inspect(ctx context.Context, name string) (*node.ContainerState, error) {
	states, err := d.InspectMany(ctx, []string{name})
	if err != nil {
		return nil, err
	}
	if state := states[name]; state != nil {
		return state, nil
	}
	return nil, node.ErrNoContainer
}

func (d *kubernetesDriver) InspectMany(ctx context.Context, names []string) (map[string]*node.ContainerState, error) {
	states := map[string]*node.ContainerState{}
	if len(names) == 0 {
		return states, nil
	}
	err := d.call(ctx, agentprotocol.OpKubernetesWorkloadInspect, agentprotocol.KubernetesWorkloadNamesRequest{
		Namespace: d.namespace, Names: names,
	}, &states)
	return states, err
}

func (d *kubernetesDriver) ListManaged(ctx context.Context) (map[string]map[string]string, error) {
	var workloads map[string]map[string]string
	err := d.call(ctx, agentprotocol.OpKubernetesWorkloadList, agentprotocol.KubernetesHelmListRequest{Namespace: d.namespace}, &workloads)
	if workloads == nil {
		workloads = map[string]map[string]string{}
	}
	return workloads, err
}

func (d *kubernetesDriver) TailLogs(ctx context.Context, name string, count int) []string {
	var lines []string
	_ = d.LogsSince(ctx, name, fmt.Sprint(count), "", false, func(line node.LogLine) {
		lines = append(lines, line.Msg)
	})
	return lines
}

func (d *kubernetesDriver) FollowLogs(ctx context.Context, name, tail string, follow bool, out func(node.LogLine)) error {
	return d.LogsSince(ctx, name, tail, "", follow, out)
}

func (d *kubernetesDriver) LogsSince(ctx context.Context, name, tail, since string, follow bool, out func(node.LogLine)) error {
	ctx, cancel := withLongDeadline(ctx, 24*time.Hour)
	defer cancel()
	return d.stream(ctx, agentprotocol.OpKubernetesWorkloadLogs, agentprotocol.KubernetesWorkloadLogsRequest{
		Namespace: d.namespace, Name: name, Tail: tail, Since: since, Follow: follow,
	}, nil, func(data json.RawMessage) {
		var line node.LogLine
		if out != nil && json.Unmarshal(data, &line) == nil {
			out(line)
		}
	})
}

func (d *kubernetesDriver) Stats(ctx context.Context, names []string) ([]node.Stats, error) {
	var stats []node.Stats
	err := d.call(ctx, agentprotocol.OpKubernetesWorkloadStats, agentprotocol.KubernetesWorkloadNamesRequest{
		Namespace: d.namespace, Names: names,
	}, &stats)
	return stats, err
}

func (d *kubernetesDriver) Probe(ctx context.Context, name, network, kind string, port int, path string) (bool, string) {
	ok, detail, err := d.CheckProbe(ctx, name, network, kind, port, path)
	if err != nil {
		return false, err.Error()
	}
	return ok, detail
}

// CheckProbe는 Probe와 같지만 controller가 검사하지 못한 경우를 err로 구분한다.
func (d *kubernetesDriver) CheckProbe(ctx context.Context, name, network, kind string, port int, path string) (bool, string, error) {
	var result agentprotocol.ProbeResult
	err := d.call(ctx, agentprotocol.OpKubernetesWorkloadProbe, agentprotocol.KubernetesWorkloadProbeRequest{
		Namespace: d.namespace, Name: name, Network: network, Kind: kind, Port: port, Path: path,
	}, &result)
	return result.OK, result.Detail, err
}

func (d *kubernetesDriver) ExportVolume(ctx context.Context, volume, name string, dst io.Writer) error {
	remote := &remoteDriver{hub: d.hub, node: d.nodeID}
	return remote.ExportVolume(ctx, volume, name, dst)
}

func (d *kubernetesDriver) ImportVolume(ctx context.Context, volume, name string, src io.Reader) error {
	remote := &remoteDriver{hub: d.hub, node: d.nodeID}
	return remote.ImportVolume(ctx, volume, name, src)
}

func (d *kubernetesDriver) VolumeSizes(ctx context.Context) (map[string]int64, error) {
	remote := &remoteDriver{hub: d.hub, node: d.nodeID}
	return remote.VolumeSizes(ctx)
}

func (d *kubernetesDriver) dbBackup(ctx context.Context, request agentprotocol.DBToolRequest, dst io.Writer) error {
	remote := &remoteDriver{hub: d.hub, node: d.nodeID}
	return remote.dbBackup(ctx, request, dst)
}

func (d *kubernetesDriver) dbRestore(ctx context.Context, request agentprotocol.DBToolRequest, src io.Reader) error {
	remote := &remoteDriver{hub: d.hub, node: d.nodeID}
	return remote.dbRestore(ctx, request, src)
}
