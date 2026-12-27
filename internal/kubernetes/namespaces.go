package kubernetes

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/node"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
)

// ProjectNamespaceLabel marks the namespaces Aven creates for projects.
const ProjectNamespaceLabel = "aven.dev/project-namespace"

// ProjectNamespaces puts each project's workloads, volumes and network policies in a namespace
// of its own, created on first use. Operations that name an object find its namespace, and list
// operations read all namespaces.
type ProjectNamespaces struct {
	// Prefix starts every project namespace name: <prefix>-<project id>.
	Prefix string
	// PodSecurity is the Pod Security admission level enforced in project namespaces
	// (privileged, baseline or restricted); empty sets no level.
	PodSecurity string
	// Quota is the hard limit of a ResourceQuota in each project namespace; empty creates none.
	Quota corev1.ResourceList
	// DefaultLimits and DefaultRequests set a LimitRange for containers without their own.
	DefaultLimits   corev1.ResourceList
	DefaultRequests corev1.ResourceList
	// WorkloadRole is the ClusterRole bound to Subjects in each project namespace.
	WorkloadRole string
	Subjects     []rbacv1.Subject
}

// namespaceIndex remembers where named objects live and which project namespaces exist.
type namespaceIndex struct {
	mu       sync.Mutex
	located  map[string]string
	missing  map[string]time.Time // objects not found recently, not searched again for a while
	ensured  map[string]bool
	listed   []string
	listedAt time.Time
}

// SetProjectNamespaces turns on project namespaces. release is the namespace the agent chart is
// installed in, where the data-plane Pods and shared objects stay.
func (c *Client) SetProjectNamespaces(release string, p ProjectNamespaces) error {
	if len(validation.IsDNS1123Label(release)) > 0 {
		return fmt.Errorf("invalid release namespace %q", release)
	}
	if len(validation.IsDNS1123Label(p.Prefix)) > 0 || len(p.Prefix) > 30 {
		return fmt.Errorf("invalid project namespace prefix %q (a DNS label of at most 30 characters)", p.Prefix)
	}
	if p.PodSecurity != "" && !slices.Contains([]string{"privileged", "baseline", "restricted"}, p.PodSecurity) {
		return fmt.Errorf("invalid Pod Security level %q", p.PodSecurity)
	}
	c.releaseNamespace = release
	c.projects = &p
	c.namespaces = &namespaceIndex{located: map[string]string{}, missing: map[string]time.Time{}, ensured: map[string]bool{}}
	return nil
}

// SetReleaseNamespace records the agent chart's namespace, where the private DNS Service and the
// data-plane Pods run.
func (c *Client) SetReleaseNamespace(release string) { c.releaseNamespace = release }

// ProjectNamespace returns the namespace of a project.
func ProjectNamespace(prefix, projectID string) string {
	return strings.ToLower(prefix + "-" + strings.ReplaceAll(projectID, "_", "-"))
}

// listScope returns the namespace list operations read: all namespaces with project namespaces.
func (c *Client) listScope(namespace string) string {
	if c.projects != nil {
		return metav1.NamespaceAll
	}
	return namespace
}

// dnsNamespace is where the private DNS Service runs.
func (c *Client) dnsNamespace(namespace string) string {
	if c.releaseNamespace != "" {
		return c.releaseNamespace
	}
	return namespace
}

// placeNamespace returns the namespace for a new object with labels: its project's namespace,
// created if needed, or namespace without project namespaces.
func (c *Client) placeNamespace(ctx context.Context, namespace, name string, labels map[string]string) (string, error) {
	projectID := labels[node.LabelProject]
	if c.projects == nil || projectID == "" {
		return namespace, nil
	}
	target := ProjectNamespace(c.projects.Prefix, projectID)
	if errs := validation.IsDNS1123Label(target); len(errs) > 0 {
		return "", fmt.Errorf("project %q has no valid namespace name: %s", projectID, strings.Join(errs, ", "))
	}
	c.namespaces.mu.Lock()
	ensured := c.namespaces.ensured[target]
	c.namespaces.mu.Unlock()
	if !ensured {
		if err := c.ensureProjectNamespace(ctx, projectID, target); err != nil {
			return "", err
		}
	}
	c.namespaces.mu.Lock()
	c.namespaces.ensured[target] = true
	c.namespaces.located[name] = target
	delete(c.namespaces.missing, name)
	if !slices.Contains(c.namespaces.listed, target) {
		c.namespaces.listed = append(c.namespaces.listed, target)
	}
	c.namespaces.mu.Unlock()
	return target, nil
}

// ensureProjectNamespace creates a project's namespace with its Pod Security level, binds the
// workload role to the controller there, and applies the quota and default limits.
func (c *Client) ensureProjectNamespace(ctx context.Context, projectID, name string) error {
	p := c.projects
	labels := map[string]string{ProjectNamespaceLabel: "true", node.LabelProject: projectID}
	if p.PodSecurity != "" {
		labels["pod-security.kubernetes.io/enforce"] = p.PodSecurity
		labels["pod-security.kubernetes.io/warn"] = p.PodSecurity
	}
	owner := projectNamespaceOwnerID(projectID)
	if err := c.applyObject(ctx, &corev1.Namespace{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Namespace"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
	}, ApplyOptions{OwnerID: owner, FieldManager: "aven-namespaces", AllowClusterScoped: true}); err != nil {
		return fmt.Errorf("create the namespace of project %s: %w", projectID, err)
	}
	if p.WorkloadRole != "" {
		if err := c.applyObject(ctx, &rbacv1.RoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding"},
			ObjectMeta: metav1.ObjectMeta{Name: "aven-workloads", Namespace: name},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: p.WorkloadRole},
			Subjects:   p.Subjects,
		}, ApplyOptions{Namespace: name, OwnerID: owner, FieldManager: "aven-namespaces"}); err != nil {
			return fmt.Errorf("grant Aven access to namespace %s: %w", name, err)
		}
		if err := c.waitNamespaceAccess(ctx, name); err != nil {
			return err
		}
	}
	if len(p.Quota) > 0 {
		if err := c.applyObject(ctx, &corev1.ResourceQuota{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ResourceQuota"},
			ObjectMeta: metav1.ObjectMeta{Name: "aven-project", Namespace: name},
			Spec:       corev1.ResourceQuotaSpec{Hard: p.Quota},
		}, ApplyOptions{Namespace: name, OwnerID: owner, FieldManager: "aven-namespaces"}); err != nil {
			return fmt.Errorf("apply the quota of namespace %s: %w", name, err)
		}
	}
	if len(p.DefaultLimits) > 0 || len(p.DefaultRequests) > 0 {
		if err := c.applyObject(ctx, &corev1.LimitRange{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "LimitRange"},
			ObjectMeta: metav1.ObjectMeta{Name: "aven-project", Namespace: name},
			Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
				Type: corev1.LimitTypeContainer, Default: p.DefaultLimits, DefaultRequest: p.DefaultRequests,
			}}},
		}, ApplyOptions{Namespace: name, OwnerID: owner, FieldManager: "aven-namespaces"}); err != nil {
			return fmt.Errorf("apply the default limits of namespace %s: %w", name, err)
		}
	}
	return nil
}

func projectNamespaceOwnerID(projectID string) string {
	return WorkloadOwnerID("project-namespace:" + projectID)
}

func (c *Client) applyObject(ctx context.Context, object k8sruntime.Object, options ApplyOptions) error {
	converted, err := toUnstructured(object)
	if err != nil {
		return err
	}
	_, err = c.Apply(ctx, converted, options)
	return err
}

// projectNamespaceNames lists the project namespaces, read again after 30 seconds.
func (c *Client) projectNamespaceNames(ctx context.Context) []string {
	c.namespaces.mu.Lock()
	if time.Since(c.namespaces.listedAt) < 30*time.Second {
		names := slices.Clone(c.namespaces.listed)
		c.namespaces.mu.Unlock()
		return names
	}
	c.namespaces.mu.Unlock()
	list, err := c.core.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: ProjectNamespaceLabel + "=true," + ManagedByLabel + "=" + managedByAven})
	if err != nil {
		c.namespaces.mu.Lock()
		defer c.namespaces.mu.Unlock()
		return slices.Clone(c.namespaces.listed)
	}
	names := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		names = append(names, item.Name)
	}
	c.namespaces.mu.Lock()
	c.namespaces.listed, c.namespaces.listedAt = names, time.Now()
	c.namespaces.mu.Unlock()
	return slices.Clone(names)
}

// locate returns the namespace of the object called key: where it was created or last found,
// otherwise the first project namespace where exists finds it, otherwise namespace.
func (c *Client) locate(ctx context.Context, namespace, key string, exists func(namespace string) bool) string {
	if c.projects == nil {
		return namespace
	}
	c.namespaces.mu.Lock()
	found, ok := c.namespaces.located[key]
	recentlyMissing := time.Since(c.namespaces.missing[key]) < 15*time.Second
	c.namespaces.mu.Unlock()
	if ok {
		return found
	}
	if recentlyMissing {
		return namespace
	}
	for _, candidate := range append(c.projectNamespaceNames(ctx), namespace) {
		if exists(candidate) {
			c.namespaces.mu.Lock()
			c.namespaces.located[key] = candidate
			delete(c.namespaces.missing, key)
			c.namespaces.mu.Unlock()
			return candidate
		}
	}
	c.namespaces.mu.Lock()
	c.namespaces.missing[key] = time.Now()
	c.namespaces.mu.Unlock()
	return namespace
}

// forget drops the remembered namespace of a deleted object.
func (c *Client) forget(key string) {
	if c.projects == nil {
		return
	}
	c.namespaces.mu.Lock()
	delete(c.namespaces.located, key)
	c.namespaces.mu.Unlock()
}

// WorkloadNamespace returns the namespace of an Aven workload.
func (c *Client) WorkloadNamespace(ctx context.Context, namespace, name string) string {
	return c.locate(ctx, namespace, name, func(candidate string) bool {
		resource := WorkloadServiceName(name)
		if _, err := c.core.AppsV1().Deployments(candidate).Get(ctx, resource, metav1.GetOptions{}); err == nil {
			return true
		}
		if _, err := c.core.BatchV1().Jobs(candidate).Get(ctx, resource, metav1.GetOptions{}); err == nil {
			return true
		}
		pods, err := c.core.CoreV1().Pods(candidate).List(ctx, metav1.ListOptions{LabelSelector: workloadLabel + "=" + workloadIdentity(name), Limit: 1})
		return err == nil && len(pods.Items) > 0
	})
}

// volumeNamespace returns the namespace of an Aven volume's PVC.
func (c *Client) volumeNamespace(ctx context.Context, namespace, name string) string {
	return c.locate(ctx, namespace, name, func(candidate string) bool {
		_, err := c.core.CoreV1().PersistentVolumeClaims(candidate).Get(ctx, name, metav1.GetOptions{})
		return err == nil
	})
}

// environmentNetworkNamespace returns the namespace of an environment's NetworkPolicy.
func (c *Client) environmentNetworkNamespace(ctx context.Context, namespace, name string) string {
	return c.locate(ctx, namespace, name, func(candidate string) bool {
		_, err := c.core.NetworkingV1().NetworkPolicies(candidate).Get(ctx, hashedName("aven-env-", name), metav1.GetOptions{})
		return err == nil
	})
}

// snapshotNamespace returns the namespace of an Aven VolumeSnapshot.
func (c *Client) snapshotNamespace(ctx context.Context, namespace, name string) string {
	return c.locate(ctx, namespace, name, func(candidate string) bool {
		_, err := c.api.Resource(volumeSnapshotResource).Namespace(candidate).Get(ctx, name, metav1.GetOptions{})
		return err == nil
	})
}

// PrivateServiceNamespace returns the namespace of an instance's private Service.
func (c *Client) PrivateServiceNamespace(ctx context.Context, namespace, instanceID string) string {
	name := PrivateServiceName(instanceID)
	return c.locate(ctx, namespace, name, func(candidate string) bool {
		_, err := c.core.CoreV1().Services(candidate).Get(ctx, name, metav1.GetOptions{})
		return err == nil
	})
}

// copyImagePullSecret copies the image pull Secret for image from the release namespace into a
// project namespace, where the workload's Pods look for it.
func (c *Client) copyImagePullSecret(ctx context.Context, from, to, image string) error {
	if from == to || image == "" {
		return nil
	}
	name := imagePullSecretName(node.ImageHost(image))
	source, err := c.core.CoreV1().Secrets(from).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil // No credentials for this registry: the image is public.
	}
	return c.applyObject(ctx, &corev1.Secret{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: to},
		Type:       source.Type,
		Data:       source.Data,
	}, ApplyOptions{Namespace: to, OwnerID: source.Labels[OwnerIDLabel], FieldManager: "aven-namespaces", ForceConflicts: true})
}

// placeWorkload returns the namespace for a workload and copies its image pull Secret there.
func (c *Client) placeWorkload(ctx context.Context, namespace string, spec node.RunSpec) (string, error) {
	target, err := c.placeNamespace(ctx, namespace, spec.Name, spec.Labels)
	if err != nil {
		return "", err
	}
	if err := c.copyImagePullSecret(ctx, namespace, target, spec.Image); err != nil {
		return "", fmt.Errorf("copy the image pull Secret to namespace %s: %w", target, err)
	}
	return target, nil
}

// waitNamespaceAccess waits until the API server authorizes the controller in a namespace whose
// RoleBinding it just created.
func (c *Client) waitNamespaceAccess(ctx context.Context, namespace string) error {
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, err := c.core.CoreV1().ConfigMaps(namespace).List(ctx, metav1.ListOptions{Limit: 1})
		if err == nil || !apierrors.IsForbidden(err) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no access to namespace %s after binding the workload role: %w", namespace, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// DefaultGPUResource is the extended resource Pods request GPUs with unless the chart names another.
const DefaultGPUResource = "nvidia.com/gpu"

// SetGPUResource names the extended resource GPUs are requested with, such as amd.com/gpu.
func (c *Client) SetGPUResource(name string) { c.gpuResource = name }
