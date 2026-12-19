package kubernetes

import (
	"reflect"
	"testing"

	"github.com/turin-dev/aven/internal/node"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestStorageClassesFrom(t *testing.T) {
	object := func(fields map[string]any) unstructured.Unstructured {
		return unstructured.Unstructured{Object: fields}
	}
	classes := []unstructured.Unstructured{
		object(map[string]any{
			"metadata":    map[string]any{"name": "standard", "annotations": map[string]any{defaultStorageClassAnnotation: "true"}},
			"provisioner": "rancher.io/local-path",
		}),
		object(map[string]any{
			"metadata":             map[string]any{"name": "csi-fast"},
			"provisioner":          "ebs.csi.aws.com",
			"allowVolumeExpansion": true,
		}),
	}
	snapshotClasses := []unstructured.Unstructured{object(map[string]any{"metadata": map[string]any{"name": "ebs"}, "driver": "ebs.csi.aws.com"})}
	got := storageClassesFrom(classes, snapshotClasses)
	want := []node.StorageClass{
		{Name: "csi-fast", Provisioner: "ebs.csi.aws.com", AllowVolumeExpansion: true, Snapshots: true, ReadWriteMany: node.ReadWriteManyUnsupported},
		{Name: "standard", Provisioner: "rancher.io/local-path", Default: true, ReadWriteMany: node.ReadWriteManyUnsupported},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("storageClassesFrom() = %+v, want %+v", got, want)
	}
	if class, ok := node.FindStorageClass(got, ""); !ok || class.Name != "standard" {
		t.Fatalf("default class = %+v, %v", class, ok)
	}
}
