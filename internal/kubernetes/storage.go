package kubernetes

import (
	"context"
	"fmt"
	"sort"

	"github.com/turin-dev/aven/internal/node"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const defaultStorageClassAnnotation = "storageclass.kubernetes.io/is-default-class"

var (
	storageClassResource        = schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"}
	volumeSnapshotClassResource = schema.GroupVersionResource{Group: "snapshot.storage.k8s.io", Version: "v1", Resource: "volumesnapshotclasses"}
)

// StorageClasses reports the cluster's StorageClasses with their expansion and snapshot support.
// A cluster without the VolumeSnapshot CRDs reports no snapshot support for any class.
func (c *Client) StorageClasses(ctx context.Context) ([]node.StorageClass, error) {
	classes, err := c.api.Resource(storageClassResource).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list Kubernetes StorageClasses: %w", err)
	}
	var snapshotClasses []unstructured.Unstructured
	snapshots, err := c.api.Resource(volumeSnapshotClassResource).List(ctx, metav1.ListOptions{})
	switch {
	case err == nil:
		snapshotClasses = snapshots.Items
	case apierrors.IsNotFound(err) || meta.IsNoMatchError(err):
		// The snapshot CRDs are not installed.
	default:
		return nil, fmt.Errorf("list Kubernetes VolumeSnapshotClasses: %w", err)
	}
	return storageClassesFrom(classes.Items, snapshotClasses), nil
}

func storageClassesFrom(classes, snapshotClasses []unstructured.Unstructured) []node.StorageClass {
	snapshotDrivers := map[string]bool{}
	for _, item := range snapshotClasses {
		driver, _, _ := unstructured.NestedString(item.Object, "driver")
		snapshotDrivers[driver] = true
	}
	out := make([]node.StorageClass, 0, len(classes))
	for _, item := range classes {
		provisioner, _, _ := unstructured.NestedString(item.Object, "provisioner")
		expansion, _, _ := unstructured.NestedBool(item.Object, "allowVolumeExpansion")
		out = append(out, node.StorageClass{
			Name:                 item.GetName(),
			Provisioner:          provisioner,
			Default:              item.GetAnnotations()[defaultStorageClassAnnotation] == "true",
			AllowVolumeExpansion: expansion,
			Snapshots:            snapshotDrivers[provisioner],
			ReadWriteMany:        node.ReadWriteManySupport(provisioner),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// checkVolumeExpansion refuses to grow a PVC whose StorageClass does not allow expansion.
// Kubernetes would reject the update too, but with an error that does not name the class.
// When the class cannot be read (for example, an older chart without StorageClass RBAC),
// the request is left to the API server.
func (c *Client) checkVolumeExpansion(ctx context.Context, claim, className string) error {
	if className == "" {
		return fmt.Errorf("PVC %q has no StorageClass and cannot be expanded; keep the current size limit or create a new volume", claim)
	}
	class, err := c.api.Resource(storageClassResource).Get(ctx, className, metav1.GetOptions{})
	if err != nil {
		return nil
	}
	if expansion, _, _ := unstructured.NestedBool(class.Object, "allowVolumeExpansion"); !expansion {
		return fmt.Errorf("StorageClass %q does not allow volume expansion, so PVC %q cannot grow; keep the current size limit or create a new volume", className, claim)
	}
	return nil
}
