// Package kubernetes contains the Kubernetes API boundary used by Aven's cluster controller.
package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	kubeclient "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
)

const (
	ManagedByLabel = "aven.dev/managed-by"
	OwnerIDLabel   = "aven.dev/owner-id"
	managedByAven  = "aven"
)

var ErrOwnershipConflict = errors.New("Kubernetes object is not owned by this Aven resource")

// Client performs ownership-checked, server-side apply against a Kubernetes API server.
// It uses discovery and the dynamic client so CRDs do not need to be compiled into Aven.
type Client struct {
	api                 dynamic.Interface
	core                kubeclient.Interface
	discovery           discovery.CachedDiscoveryInterface
	mapper              *restmapper.DeferredDiscoveryRESTMapper
	fieldManager        string
	restConfig          *rest.Config
	volumeHelperImage   string
	privateDNSService   string
	tcpProxyService     string
	networkPolicyEgress bool
	gpuResource         string
	// releaseNamespace is the agent chart's namespace. projects and namespaces are set when each
	// project gets a namespace of its own (SetProjectNamespaces).
	releaseNamespace string
	projects         *ProjectNamespaces
	namespaces       *namespaceIndex
}

type ApplyOptions struct {
	Namespace          string
	OwnerID            string
	FieldManager       string
	DryRun             bool
	ForceConflicts     bool
	AllowClusterScoped bool
}

type ObjectRef struct {
	APIVersion string `json:"api_version"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
}

type ApplyResult struct {
	Ref        ObjectRef `json:"ref"`
	UID        string    `json:"uid,omitempty"`
	Generation int64     `json:"generation,omitempty"`
	Created    bool      `json:"created"`
	DryRun     bool      `json:"dry_run,omitempty"`
}

type ClusterCapacity struct {
	CPUCores       int
	MemoryBytes    uint64
	EphemeralBytes uint64
}

func New(config *rest.Config) (*Client, error) {
	if config == nil {
		return nil, errors.New("Kubernetes REST config is required")
	}
	cfg := rest.CopyConfig(config)
	if cfg.QPS == 0 {
		cfg.QPS = 20
	}
	if cfg.Burst == 0 {
		cfg.Burst = 40
	}
	api, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes dynamic client: %w", err)
	}
	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes discovery client: %w", err)
	}
	core, err := kubeclient.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes core client: %w", err)
	}
	client := newClient(api, memory.NewMemCacheClient(dc), core)
	client.restConfig = cfg
	return client, nil
}

func NewInCluster() (*Client, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("load in-cluster Kubernetes credentials: %w", err)
	}
	return New(config)
}

func (c *Client) ServerVersion() (string, error) {
	info, err := c.discovery.ServerVersion()
	if err != nil {
		return "", fmt.Errorf("read Kubernetes server version: %w", err)
	}
	return info.GitVersion, nil
}

// Capacity sums allocatable resources on Ready, schedulable cluster nodes.
func (c *Client) Capacity(ctx context.Context) (ClusterCapacity, error) {
	gvr := schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
	list, err := c.api.Resource(gvr).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ClusterCapacity{}, fmt.Errorf("list Kubernetes nodes: %w", err)
	}
	var cpuMilli int64
	var capacity ClusterCapacity
	for _, item := range list.Items {
		if unschedulable, found, _ := unstructured.NestedBool(item.Object, "spec", "unschedulable"); found && unschedulable {
			continue
		}
		ready := false
		conditions, _, _ := unstructured.NestedSlice(item.Object, "status", "conditions")
		for _, raw := range conditions {
			condition, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			kind, _, _ := unstructured.NestedString(condition, "type")
			status, _, _ := unstructured.NestedString(condition, "status")
			if kind == "Ready" && status == "True" {
				ready = true
				break
			}
		}
		if !ready {
			continue
		}
		allocatable, found, err := unstructured.NestedMap(item.Object, "status", "allocatable")
		if err != nil || !found {
			continue
		}
		if raw, ok := allocatable["cpu"]; ok {
			q, err := resource.ParseQuantity(fmt.Sprint(raw))
			if err == nil {
				cpuMilli += q.MilliValue()
			}
		}
		if raw, ok := allocatable["memory"]; ok {
			q, err := resource.ParseQuantity(fmt.Sprint(raw))
			if err == nil && q.Value() > 0 {
				capacity.MemoryBytes += uint64(q.Value())
			}
		}
		if raw, ok := allocatable["ephemeral-storage"]; ok {
			q, err := resource.ParseQuantity(fmt.Sprint(raw))
			if err == nil && q.Value() > 0 {
				capacity.EphemeralBytes += uint64(q.Value())
			}
		}
	}
	capacity.CPUCores = int(cpuMilli / 1000)
	return capacity, nil
}

func newClient(api dynamic.Interface, dc discovery.CachedDiscoveryInterface, core kubeclient.Interface) *Client {
	return &Client{
		api:               api,
		core:              core,
		discovery:         dc,
		mapper:            restmapper.NewDeferredDiscoveryRESTMapper(dc),
		fieldManager:      "aven",
		volumeHelperImage: defaultVolumeHelperImage,
	}
}

func (c *Client) Apply(ctx context.Context, object *unstructured.Unstructured, options ApplyOptions) (ApplyResult, error) {
	if object == nil {
		return ApplyResult{}, errors.New("Kubernetes object is required")
	}
	if strings.TrimSpace(options.OwnerID) == "" {
		return ApplyResult{}, errors.New("Aven owner ID is required")
	}
	if object.GetName() == "" || object.GetKind() == "" || object.GetAPIVersion() == "" {
		return ApplyResult{}, errors.New("Kubernetes object requires apiVersion, kind, and metadata.name")
	}
	object = object.DeepCopy()
	resource, _, namespace, err := c.resource(ctx, object, options.Namespace, options.AllowClusterScoped)
	if err != nil {
		return ApplyResult{}, err
	}
	if namespace != "" {
		object.SetNamespace(namespace)
	}

	existing, err := resource.Get(ctx, object.GetName(), metav1.GetOptions{})
	created := apierrors.IsNotFound(err)
	if err != nil && !created {
		return ApplyResult{}, fmt.Errorf("read current %s %q: %w", object.GetKind(), object.GetName(), err)
	}
	if !created && !ownedBy(existing, options.OwnerID) {
		return ApplyResult{}, fmt.Errorf("%w: %s %q", ErrOwnershipConflict, object.GetKind(), object.GetName())
	}

	labels := object.GetLabels()
	if labels == nil {
		labels = make(map[string]string)
	}
	labels[ManagedByLabel] = managedByAven
	labels[OwnerIDLabel] = options.OwnerID
	object.SetLabels(labels)
	// Kubernetes controllers own status. Aven only applies desired state.
	unstructured.RemoveNestedField(object.Object, "status")
	for _, field := range []string{"uid", "resourceVersion", "generation", "creationTimestamp", "deletionTimestamp", "deletionGracePeriodSeconds", "managedFields"} {
		unstructured.RemoveNestedField(object.Object, "metadata", field)
	}

	body, err := json.Marshal(object.Object)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("encode %s %q: %w", object.GetKind(), object.GetName(), err)
	}
	fieldManager := strings.TrimSpace(options.FieldManager)
	if fieldManager == "" {
		fieldManager = c.fieldManager
	}
	patchOptions := metav1.PatchOptions{FieldManager: fieldManager}
	if options.DryRun {
		patchOptions.DryRun = []string{metav1.DryRunAll}
	}
	if options.ForceConflicts {
		force := true
		patchOptions.Force = &force
	}
	applied, err := resource.Patch(ctx, object.GetName(), types.ApplyPatchType, body, patchOptions)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("apply %s %q: %w", object.GetKind(), object.GetName(), err)
	}
	if object.GetKind() == "CustomResourceDefinition" && !options.DryRun {
		c.invalidateDiscovery()
	}
	ref := ObjectRef{APIVersion: object.GetAPIVersion(), Kind: object.GetKind(), Namespace: namespace, Name: object.GetName()}
	result := ApplyResult{Ref: ref, UID: string(applied.GetUID()), Generation: applied.GetGeneration(), Created: created, DryRun: options.DryRun}
	return result, nil
}

// Delete removes a resource only when its Aven ownership labels match ownerID.
// The UID precondition prevents deleting a replacement created after the ownership check.
func (c *Client) Delete(ctx context.Context, ref ObjectRef, ownerID, defaultNamespace string, allowClusterScoped bool) error {
	if strings.TrimSpace(ownerID) == "" || ref.Name == "" || ref.Kind == "" || ref.APIVersion == "" {
		return errors.New("owner ID and complete Kubernetes object reference are required")
	}
	resource, _, namespace, err := c.resourceRef(ctx, ref, defaultNamespace, allowClusterScoped)
	if err != nil {
		return err
	}
	current, err := resource.Get(ctx, ref.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read current %s %q: %w", ref.Kind, ref.Name, err)
	}
	if !ownedBy(current, ownerID) {
		return fmt.Errorf("%w: %s %q", ErrOwnershipConflict, ref.Kind, ref.Name)
	}
	uid := current.GetUID()
	// Background propagation matches kubectl. Without it the API orphans the Pods of a
	// batch/v1 Job, leaving helper Pods running (and volumes mounted) after Aven deletes the Job.
	propagation := metav1.DeletePropagationBackground
	options := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}, PropagationPolicy: &propagation}
	if err := resource.Delete(ctx, ref.Name, options); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete %s %q in namespace %q: %w", ref.Kind, ref.Name, namespace, err)
	}
	return nil
}

func (c *Client) resource(ctx context.Context, object *unstructured.Unstructured, defaultNamespace string, allowClusterScoped bool) (dynamic.ResourceInterface, meta.RESTScopeName, string, error) {
	ref := ObjectRef{APIVersion: object.GetAPIVersion(), Kind: object.GetKind(), Namespace: object.GetNamespace(), Name: object.GetName()}
	return c.resourceRef(ctx, ref, defaultNamespace, allowClusterScoped)
}

func (c *Client) resourceRef(ctx context.Context, ref ObjectRef, defaultNamespace string, allowClusterScoped bool) (dynamic.ResourceInterface, meta.RESTScopeName, string, error) {
	gv, err := schema.ParseGroupVersion(ref.APIVersion)
	if err != nil {
		return nil, "", "", fmt.Errorf("invalid apiVersion %q: %w", ref.APIVersion, err)
	}
	mapping, err := c.mapper.RESTMapping(schema.GroupKind{Group: gv.Group, Kind: ref.Kind}, gv.Version)
	if err != nil {
		return nil, "", "", fmt.Errorf("discover %s %s: %w", ref.APIVersion, ref.Kind, err)
	}
	if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
		namespace := ref.Namespace
		if namespace == "" {
			namespace = defaultNamespace
		}
		if namespace == "" {
			return nil, "", "", fmt.Errorf("namespace is required for %s %q", ref.Kind, ref.Name)
		}
		if defaultNamespace != "" && namespace != defaultNamespace {
			return nil, "", "", fmt.Errorf("namespace %q is outside Aven's managed namespace %q", namespace, defaultNamespace)
		}
		return c.api.Resource(mapping.Resource).Namespace(namespace), mapping.Scope.Name(), namespace, nil
	}
	if mapping.Scope.Name() != meta.RESTScopeNameRoot {
		return nil, "", "", fmt.Errorf("unsupported scope for %s", ref.Kind)
	}
	if !allowClusterScoped {
		return nil, "", "", fmt.Errorf("cluster-scoped %s requires explicit permission", ref.Kind)
	}
	if ref.Namespace != "" {
		return nil, "", "", fmt.Errorf("cluster-scoped %s cannot set metadata.namespace", ref.Kind)
	}
	return c.api.Resource(mapping.Resource), mapping.Scope.Name(), "", nil
}

func ownedBy(object *unstructured.Unstructured, ownerID string) bool {
	labels := object.GetLabels()
	return labels[ManagedByLabel] == managedByAven && labels[OwnerIDLabel] == ownerID
}

func (c *Client) invalidateDiscovery() {
	c.discovery.Invalidate()
	c.mapper.Reset()
}

// WaitForCustomResource waits until a newly-created CRD is established and appears in discovery.
func (c *Client) WaitForCustomResource(ctx context.Context, apiVersion, kind string) error {
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return fmt.Errorf("invalid apiVersion %q: %w", apiVersion, err)
	}
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		c.invalidateDiscovery()
		_, err := c.mapper.RESTMapping(schema.GroupKind{Group: gv.Group, Kind: kind}, gv.Version)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("Kubernetes API did not discover %s %s: %w", apiVersion, kind, err)
		case <-ticker.C:
		}
	}
}
