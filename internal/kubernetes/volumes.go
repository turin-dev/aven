package kubernetes

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/node"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/validation"
	kubescheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

const (
	volumeHelperLabel        = "aven.dev/volume-helper-id"
	defaultVolumeHelperImage = "busybox:1.36.1"
)

// SetVolumeHelperImage configures the image used by temporary PVC backup Jobs.
func (c *Client) SetVolumeHelperImage(image string) error {
	image = strings.TrimSpace(image)
	if image == "" || len(image) > 512 || strings.IndexFunc(image, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return errors.New("Kubernetes volume helper image must be a non-empty image reference without whitespace")
	}
	c.volumeHelperImage = image
	return nil
}

// VolumeIdle reports whether no non-terminal Pod currently mounts the PVC.
func (c *Client) VolumeIdle(ctx context.Context, namespace, name string) error {
	namespace = c.volumeNamespace(ctx, namespace, name)
	if err := validateVolumeIdentity(namespace, name); err != nil {
		return err
	}
	if _, err := c.ownedVolume(ctx, namespace, name); err != nil {
		return err
	}
	pods, err := c.core.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list Pods using PVC %q: %w", name, err)
	}
	for _, pod := range pods.Items {
		if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
			continue
		}
		for _, volume := range pod.Spec.Volumes {
			if volume.PersistentVolumeClaim != nil && volume.PersistentVolumeClaim.ClaimName == name {
				return fmt.Errorf("PVC %q is still mounted by Pod %s/%s (phase %s)", name, namespace, pod.Name, pod.Status.Phase)
			}
		}
	}
	return nil
}

// CheckOwnedVolume verifies that a PVC exists and belongs to the requested Aven workload.
func (c *Client) CheckOwnedVolume(ctx context.Context, namespace, name string) error {
	namespace = c.volumeNamespace(ctx, namespace, name)
	_, err := c.ownedVolume(ctx, namespace, name)
	return err
}

// VolumeSizes returns used bytes for Aven-owned PVCs, measured inside short-lived helper Jobs.
func (c *Client) VolumeSizes(ctx context.Context, namespace string) (map[string]int64, error) {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return nil, fmt.Errorf("invalid Kubernetes volume namespace %q", namespace)
	}
	pvcs, err := c.core.CoreV1().PersistentVolumeClaims(c.listScope(namespace)).List(ctx, metav1.ListOptions{LabelSelector: ManagedByLabel + "=" + managedByAven})
	if err != nil {
		return nil, fmt.Errorf("list Aven Kubernetes PVCs: %w", err)
	}
	var names []string
	namespaceOf := map[string]string{}
	for i := range pvcs.Items {
		pvc := &pvcs.Items[i]
		name := pvc.Name
		if !strings.HasPrefix(name, "aven-vol-") ||
			pvc.Labels[ManagedByLabel] != managedByAven || pvc.Labels[OwnerIDLabel] != WorkloadOwnerID(name) {
			continue
		}
		if err := validateVolumeIdentity(pvc.Namespace, name); err == nil {
			names = append(names, name)
			namespaceOf[name] = pvc.Namespace
		}
	}
	if len(names) > 10000 {
		return nil, errors.New("too many Aven Kubernetes PVCs to measure")
	}
	if len(names) == 0 {
		return map[string]int64{}, nil
	}
	type measured struct {
		name string
		size int64
		err  error
	}
	jobs := make(chan string)
	results := make(chan measured, len(names))
	workers := min(4, len(names))
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for name := range jobs {
				var output bytes.Buffer
				err := c.withVolumeHelper(ctx, namespaceOf[name], name, true, "", func(pod string) error {
					return c.execVolumeHelper(ctx, namespaceOf[name], pod, []string{"du", "-sk", "/data"}, nil, &output)
				})
				if err != nil {
					results <- measured{name: name, err: err}
					continue
				}
				fields := strings.Fields(output.String())
				if len(fields) == 0 {
					results <- measured{name: name, err: errors.New("du returned no PVC usage")}
					continue
				}
				kib, err := strconv.ParseInt(fields[0], 10, 64)
				if err != nil || kib < 0 || kib > math.MaxInt64/1024 {
					results <- measured{name: name, err: fmt.Errorf("invalid du size %q", fields[0])}
					continue
				}
				results <- measured{name: name, size: kib * 1024}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, name := range names {
			select {
			case jobs <- name:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()
	out := make(map[string]int64, len(names))
	var failures []error
	for result := range results {
		if result.err != nil {
			failures = append(failures, fmt.Errorf("measure PVC %s: %w", result.name, result.err))
			continue
		}
		out[result.name] = result.size
	}
	if ctx.Err() != nil {
		failures = append(failures, ctx.Err())
	}
	return out, errors.Join(failures...)
}

// ExportVolume streams a PVC tar archive from a short-lived, ownership-scoped Job.
func (c *Client) ExportVolume(ctx context.Context, namespace, name string, dst io.Writer) error {
	if dst == nil {
		return errors.New("volume export destination is required")
	}
	namespace = c.volumeNamespace(ctx, namespace, name)
	return c.withVolumeHelper(ctx, namespace, name, true, "", func(pod string) error {
		return c.execVolumeHelper(ctx, namespace, pod, []string{"sh", "-c", "tar -C /data -cf - ."}, nil, dst)
	})
}

// ImportVolume replaces a PVC's contents from a tar stream. Callers must quiesce writers first.
func (c *Client) ImportVolume(ctx context.Context, namespace, name string, src io.Reader) error {
	if src == nil {
		return errors.New("volume import source is required")
	}
	namespace = c.volumeNamespace(ctx, namespace, name)
	if err := c.VolumeIdle(ctx, namespace, name); err != nil {
		return err
	}
	return c.withVolumeHelper(ctx, namespace, name, false, "", func(pod string) error {
		return c.execVolumeHelper(ctx, namespace, pod, []string{"sh", "-c", node.RestoreVolumeScript}, src, io.Discard)
	})
}

// withVolumeHelper runs run against a short-lived helper Pod that mounts volume at /data and, when
// sourceClaim is set, that claim read-only at /snapshot.
func (c *Client) withVolumeHelper(ctx context.Context, namespace, volume string, readOnly bool, sourceClaim string, run func(pod string) error) error {
	if err := validateVolumeIdentity(namespace, volume); err != nil {
		return err
	}
	if _, err := c.ownedVolume(ctx, namespace, volume); err != nil {
		return err
	}
	nodeName, err := c.volumePlacementNode(ctx, namespace, []node.Mount{{Volume: volume}})
	if err != nil {
		return err
	}
	var random [8]byte
	if _, err := cryptorand.Read(random[:]); err != nil {
		return fmt.Errorf("create unique Kubernetes volume Job ID: %w", err)
	}
	suffix := hex.EncodeToString(random[:])
	identity := volume + ":" + suffix
	helperImage := c.volumeHelperImage
	if helperImage == "" {
		helperImage = defaultVolumeHelperImage
	}
	jobName := hashedName("aven-voljob-", identity)
	ownerID := WorkloadOwnerID("volume-helper:" + identity)
	jobLabel := hex.EncodeToString(random[:])
	labels := map[string]string{
		node.LabelManaged:  "true",
		node.LabelRole:     node.RoleHelper,
		node.LabelVolumeID: volume,
		volumeHelperLabel:  jobLabel,
	}
	mounts := []corev1.VolumeMount{{Name: "data", MountPath: "/data", ReadOnly: readOnly}}
	volumes := []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{
		PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: volume, ReadOnly: readOnly},
	}}}
	if sourceClaim != "" {
		mounts = append(mounts, corev1.VolumeMount{Name: "source", MountPath: "/snapshot", ReadOnly: true})
		volumes = append(volumes, corev1.Volume{Name: "source", VolumeSource: corev1.VolumeSource{
			PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: sourceClaim, ReadOnly: true},
		}})
	}
	job := &batchv1.Job{
		TypeMeta:   metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{Name: jobName, Namespace: namespace, Labels: labels},
		Spec: batchv1.JobSpec{
			BackoffLimit:          int32Ptr(0),
			ActiveDeadlineSeconds: int64Ptr(6 * 60 * 60),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: copyLabels(labels)},
				Spec: corev1.PodSpec{
					RestartPolicy:                corev1.RestartPolicyNever,
					AutomountServiceAccountToken: boolPtr(false),
					NodeName:                     nodeName,
					// The helper only sleeps, and sh ignores SIGTERM as PID 1. A short grace period
					// releases its claims right after the Job is deleted.
					TerminationGracePeriodSeconds: int64Ptr(1),
					Containers: []corev1.Container{{
						Name: "volume-helper", Image: helperImage, ImagePullPolicy: corev1.PullIfNotPresent,
						Command:      []string{"sh", "-c", "sleep 21600"},
						VolumeMounts: mounts,
					}},
					Volumes: volumes,
				},
			},
		},
	}
	object, err := toUnstructured(job)
	if err != nil {
		return err
	}
	if _, err := c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: ownerID, FieldManager: "aven-volume"}); err != nil {
		return fmt.Errorf("create Kubernetes PVC helper Job: %w", err)
	}
	jobRef := ObjectRef{APIVersion: "batch/v1", Kind: "Job", Namespace: namespace, Name: jobName}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = c.Delete(cleanupCtx, jobRef, ownerID, namespace, false)
	}()

	pod, err := c.waitVolumeHelperPod(ctx, namespace, jobName, jobLabel)
	if err != nil {
		return err
	}
	return run(pod)
}

func (c *Client) ownedVolume(ctx context.Context, namespace, name string) (*unstructured.Unstructured, error) {
	gvr := schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumeclaims"}
	pvc, err := c.api.Resource(gvr).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("Aven PVC %q does not exist", name)
	}
	if err != nil {
		return nil, fmt.Errorf("read PVC %q: %w", name, err)
	}
	if !ownedBy(pvc, WorkloadOwnerID(name)) {
		return nil, fmt.Errorf("%w: PersistentVolumeClaim %q", ErrOwnershipConflict, name)
	}
	return pvc, nil
}

func (c *Client) waitVolumeHelperPod(ctx context.Context, namespace, jobName, jobLabel string) (string, error) {
	jobGVR := schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}
	job, err := c.api.Resource(jobGVR).Namespace(namespace).Get(ctx, jobName, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("read PVC helper Job: %w", err)
	}
	jobUID := job.GetUID()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		pods, err := c.core.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: volumeHelperLabel + "=" + jobLabel})
		if err != nil {
			return "", fmt.Errorf("wait for PVC helper Pod: %w", err)
		}
		for _, pod := range pods.Items {
			owned := false
			for _, ref := range pod.OwnerReferences {
				if ref.UID == jobUID && ref.Kind == "Job" && ref.APIVersion == "batch/v1" {
					owned = true
					break
				}
			}
			if !owned {
				continue
			}
			if pod.Status.Phase == corev1.PodRunning {
				return pod.Name, nil
			}
			if pod.Status.Phase == corev1.PodFailed {
				return "", fmt.Errorf("PVC helper Pod %s failed: %s", pod.Name, podFailureDetail(&pod))
			}
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("waiting for PVC helper Pod: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func podFailureDetail(pod *corev1.Pod) string {
	for _, status := range pod.Status.ContainerStatuses {
		if status.State.Waiting != nil && status.State.Waiting.Message != "" {
			return status.State.Waiting.Message
		}
		if status.State.Terminated != nil && status.State.Terminated.Message != "" {
			return status.State.Terminated.Message
		}
	}
	if pod.Status.Message != "" {
		return pod.Status.Message
	}
	return string(pod.Status.Phase)
}

func (c *Client) execVolumeHelper(ctx context.Context, namespace, pod string, command []string, stdin io.Reader, stdout io.Writer) error {
	options := &corev1.PodExecOptions{
		Container: "volume-helper", Command: command, Stdin: stdin != nil,
		Stdout: stdout != nil, Stderr: true, TTY: false,
	}
	request := c.core.CoreV1().RESTClient().Post().Namespace(namespace).Resource("pods").Name(pod).SubResource("exec").VersionedParams(options, kubescheme.ParameterCodec)
	ws, err := remotecommand.NewWebSocketExecutorForProtocols(c.restConfig, "POST", request.URL().String(), "v5.channel.k8s.io")
	if err != nil {
		return fmt.Errorf("create Kubernetes exec websocket: %w", err)
	}
	spdy, err := remotecommand.NewSPDYExecutor(c.restConfig, "POST", request.URL())
	if err != nil {
		return fmt.Errorf("create Kubernetes exec stream: %w", err)
	}
	executor, err := remotecommand.NewFallbackExecutor(ws, spdy, httpstream.IsUpgradeFailure)
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	if err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: &stderr}); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return fmt.Errorf("Kubernetes volume helper command failed: %w: %s", err, message)
		}
		return fmt.Errorf("Kubernetes volume helper command failed: %w", err)
	}
	return nil
}

func validateVolumeIdentity(namespace, name string) error {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("invalid PVC name %q: %s", name, strings.Join(errs, ", "))
	}
	return nil
}

func int64Ptr(value int64) *int64 { return &value }
