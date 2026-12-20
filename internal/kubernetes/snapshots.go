package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/turin-dev/aven/internal/node"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const defaultSnapshotClassAnnotation = "snapshot.storage.kubernetes.io/is-default-class"

var volumeSnapshotResource = schema.GroupVersionResource{Group: "snapshot.storage.k8s.io", Version: "v1", Resource: "volumesnapshots"}

// snapshotWait bounds how long Aven waits for a VolumeSnapshot to become ready to use.
const snapshotWait = 30 * time.Minute

func volumeSnapshotOwnerID(name string) string { return WorkloadOwnerID("volume-snapshot:" + name) }

// CreateVolumeSnapshot takes a VolumeSnapshot of an Aven PVC with a VolumeSnapshotClass for the
// PVC's provisioner, waits until it is ready to use, and returns its restore size in bytes.
func (c *Client) CreateVolumeSnapshot(ctx context.Context, namespace, volume, name string) (int64, error) {
	namespace = c.volumeNamespace(ctx, namespace, volume)
	if err := validateVolumeIdentity(namespace, volume); err != nil {
		return 0, err
	}
	pvc, err := c.ownedVolume(ctx, namespace, volume)
	if err != nil {
		return 0, err
	}
	className, _, _ := unstructured.NestedString(pvc.Object, "spec", "storageClassName")
	snapshotClass, err := c.snapshotClassFor(ctx, className)
	if err != nil {
		return 0, err
	}
	snapshot := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshot",
		"metadata": map[string]any{"name": name, "namespace": namespace, "labels": map[string]any{node.LabelManaged: "true", node.LabelVolumeID: volume}},
		"spec": map[string]any{
			"volumeSnapshotClassName": snapshotClass,
			"source":                  map[string]any{"persistentVolumeClaimName": volume},
		},
	}}
	if _, err := c.Apply(ctx, snapshot, ApplyOptions{Namespace: namespace, OwnerID: volumeSnapshotOwnerID(name), FieldManager: "aven-volume"}); err != nil {
		return 0, fmt.Errorf("create VolumeSnapshot %q: %w", name, err)
	}
	return c.waitVolumeSnapshot(ctx, namespace, name)
}

// snapshotClassFor picks the VolumeSnapshotClass whose driver provisions className, preferring the
// one marked as the default.
func (c *Client) snapshotClassFor(ctx context.Context, className string) (string, error) {
	if className == "" {
		return "", errors.New("the PVC has no StorageClass, so Aven cannot pick a VolumeSnapshotClass for it")
	}
	class, err := c.api.Resource(storageClassResource).Get(ctx, className, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("read StorageClass %q: %w", className, err)
	}
	provisioner, _, _ := unstructured.NestedString(class.Object, "provisioner")
	list, err := c.api.Resource(volumeSnapshotClassResource).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", fmt.Errorf("list VolumeSnapshotClasses (are the snapshot CRDs installed?): %w", err)
	}
	chosen := ""
	for _, item := range list.Items {
		driver, _, _ := unstructured.NestedString(item.Object, "driver")
		if driver != provisioner {
			continue
		}
		if chosen == "" || item.GetAnnotations()[defaultSnapshotClassAnnotation] == "true" {
			chosen = item.GetName()
		}
	}
	if chosen == "" {
		return "", fmt.Errorf("no VolumeSnapshotClass uses driver %q of StorageClass %q", provisioner, className)
	}
	return chosen, nil
}

func (c *Client) waitVolumeSnapshot(ctx context.Context, namespace, name string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, snapshotWait)
	defer cancel()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		snapshot, err := c.api.Resource(volumeSnapshotResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return 0, fmt.Errorf("read VolumeSnapshot %q: %w", name, err)
		}
		if message, found, _ := unstructured.NestedString(snapshot.Object, "status", "error", "message"); found && message != "" {
			return 0, fmt.Errorf("VolumeSnapshot %q failed: %s", name, message)
		}
		if ready, _, _ := unstructured.NestedBool(snapshot.Object, "status", "readyToUse"); ready {
			size, _, _ := unstructured.NestedString(snapshot.Object, "status", "restoreSize")
			quantity, err := resource.ParseQuantity(size)
			if err != nil {
				return 0, nil
			}
			return quantity.Value(), nil
		}
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("VolumeSnapshot %q was not ready to use within %s", name, snapshotWait)
		case <-ticker.C:
		}
	}
}

// DeleteVolumeSnapshot deletes a VolumeSnapshot that Aven created. A missing snapshot is not an error.
func (c *Client) DeleteVolumeSnapshot(ctx context.Context, namespace, name string) error {
	namespace = c.snapshotNamespace(ctx, namespace, name)
	defer c.forget(name)
	ref := ObjectRef{APIVersion: "snapshot.storage.k8s.io/v1", Kind: "VolumeSnapshot", Namespace: namespace, Name: name}
	return c.Delete(ctx, ref, volumeSnapshotOwnerID(name), namespace, false)
}

// RestoreVolumeSnapshot replaces an idle PVC's contents with a VolumeSnapshot of it. Kubernetes
// cannot roll an existing PVC back to a snapshot, so Aven provisions a temporary PVC from the
// snapshot and copies it over with the same staged restore archive restores use.
func (c *Client) RestoreVolumeSnapshot(ctx context.Context, namespace, volume, name string) error {
	namespace = c.volumeNamespace(ctx, namespace, volume)
	if err := c.VolumeIdle(ctx, namespace, volume); err != nil {
		return err
	}
	snapshot, err := c.api.Resource(volumeSnapshotResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read VolumeSnapshot %q: %w", name, err)
	}
	if !ownedBy(snapshot, volumeSnapshotOwnerID(name)) {
		return fmt.Errorf("%w: VolumeSnapshot %q", ErrOwnershipConflict, name)
	}
	if ready, _, _ := unstructured.NestedBool(snapshot.Object, "status", "readyToUse"); !ready {
		return fmt.Errorf("VolumeSnapshot %q is not ready to use", name)
	}
	pvc, err := c.ownedVolume(ctx, namespace, volume)
	if err != nil {
		return err
	}
	className, _, _ := unstructured.NestedString(pvc.Object, "spec", "storageClassName")
	size := resource.MustParse("1Gi")
	if raw, _, _ := unstructured.NestedString(snapshot.Object, "status", "restoreSize"); raw != "" {
		if parsed, err := resource.ParseQuantity(raw); err == nil && parsed.Sign() > 0 {
			size = parsed
		}
	}
	tempName := hashedName("aven-snaprestore-", name)
	apiGroup := "snapshot.storage.k8s.io"
	claim := &corev1.PersistentVolumeClaim{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"},
		ObjectMeta: metav1.ObjectMeta{Name: tempName, Namespace: namespace, Labels: map[string]string{node.LabelManaged: "true", node.LabelRole: node.RoleHelper}},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			StorageClassName: &className,
			DataSource:       &corev1.TypedLocalObjectReference{APIGroup: &apiGroup, Kind: "VolumeSnapshot", Name: name},
			Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: size}},
		},
	}
	object, err := toUnstructured(claim)
	if err != nil {
		return err
	}
	tempOwner := WorkloadOwnerID(tempName)
	if _, err := c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: tempOwner, FieldManager: "aven-volume"}); err != nil {
		return fmt.Errorf("create a PVC from VolumeSnapshot %q: %w", name, err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		// A claim left behind keeps its owner labels, and the next restore of this snapshot reuses it.
		_ = c.Delete(cleanupCtx, ObjectRef{APIVersion: "v1", Kind: "PersistentVolumeClaim", Namespace: namespace, Name: tempName}, tempOwner, namespace, false)
	}()
	return c.withVolumeHelper(ctx, namespace, volume, false, tempName, func(pod string) error {
		command := []string{"sh", "-c", `tar -C /snapshot -cf - . | sh -c "$0"`, node.RestoreVolumeScript}
		return c.execVolumeHelper(ctx, namespace, pod, command, nil, nil)
	})
}
