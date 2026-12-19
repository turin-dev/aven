package kubernetes

import (
	"context"
	"testing"

	"github.com/turin-dev/aven/internal/node"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func claim(name, mode string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": map[string]any{"name": name, "namespace": "aven"},
		"spec":     map[string]any{"accessModes": []any{mode}},
	}}
}

func TestMountsSinglePodClaim(t *testing.T) {
	c := &Client{api: dynamicfake.NewSimpleDynamicClient(k8sruntime.NewScheme(), claim("shared", "ReadWriteOnce"), claim("exclusive", "ReadWriteOncePod"))}
	ctx := context.Background()

	mounts := []node.Mount{{Volume: "shared", Path: "/a"}, {Volume: "not-created-yet", Path: "/c"}}
	if single, err := c.mountsSinglePodClaim(ctx, "aven", mounts); err != nil || single {
		t.Fatalf("ReadWriteOnce claim: single=%v err=%v", single, err)
	}
	mounts = append(mounts, node.Mount{Volume: "exclusive", Path: "/b"})
	if single, err := c.mountsSinglePodClaim(ctx, "aven", mounts); err != nil || !single {
		t.Fatalf("ReadWriteOncePod claim: single=%v err=%v", single, err)
	}
}

// Restarts patch the Pod template, so the Deployment strategy decides whether the old Pod
// releases a ReadWriteOncePod claim before the replacement starts.
func TestSetDeploymentStrategy(t *testing.T) {
	deployment := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "web", "namespace": "aven", "labels": map[string]any{ManagedByLabel: managedByAven, OwnerIDLabel: "owner"}},
		"spec": map[string]any{"strategy": map[string]any{
			"type": "RollingUpdate", "rollingUpdate": map[string]any{"maxSurge": "25%", "maxUnavailable": "25%"},
		}},
	}}
	api := dynamicfake.NewSimpleDynamicClient(k8sruntime.NewScheme(), deployment)
	c := &Client{api: api}
	ctx := context.Background()
	strategy := func() map[string]any {
		got, err := api.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}).Namespace("aven").Get(ctx, "web", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		value, _, _ := unstructured.NestedMap(got.Object, "spec", "strategy")
		return value
	}

	if err := c.setDeploymentStrategy(ctx, "aven", "owner", "web", true); err != nil {
		t.Fatal(err)
	}
	if got := strategy(); got["type"] != "Recreate" || got["rollingUpdate"] != nil {
		t.Fatalf("Recreate strategy = %v, want type Recreate without rollingUpdate", got)
	}
	if err := c.setDeploymentStrategy(ctx, "aven", "owner", "web", false); err != nil {
		t.Fatal(err)
	}
	if got := strategy(); got["type"] != "RollingUpdate" {
		t.Fatalf("strategy after the claim is gone = %v, want RollingUpdate", got)
	}
	if err := c.setDeploymentStrategy(ctx, "aven", "someone-else", "web", true); err == nil {
		t.Fatal("changed the strategy of a Deployment owned by another workload")
	}
	if err := c.setDeploymentStrategy(ctx, "aven", "owner", "missing", true); err != nil {
		t.Fatalf("missing Deployment: %v", err)
	}
}
