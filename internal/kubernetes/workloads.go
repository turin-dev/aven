package kubernetes

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/node"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	workloadLabel            = "aven.dev/workload-id"
	workloadNameAnnotation   = "aven.dev/workload-name"
	privateAliasesAnnotation = "aven.dev/private-aliases"
	privateServiceLabel      = "aven.dev/private-service"
	workloadNetworkLabel     = "aven.dev/network"
	volumeSizeLimitLabel     = "aven.volume_size_limit_mb"
)

var workloadNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,119}$`)

// ApplyWorkload reconciles one Aven long-running workload as a Deployment, an
// environment Secret, and a ClusterIP Service. Every object has the same Aven
// owner ID and must pass the normal ownership check before it can be changed.
func (c *Client) ApplyWorkload(ctx context.Context, namespace, ownerID string, spec node.RunSpec) error {
	if err := validateWorkload(namespace, ownerID, spec); err != nil {
		return err
	}
	namespace, err := c.placeWorkload(ctx, namespace, spec)
	if err != nil {
		return err
	}
	labels := copyLabels(spec.Labels)
	resourceName := WorkloadServiceName(spec.Name)
	identity := workloadIdentity(spec.Name)
	labels[workloadLabel] = identity
	if spec.Network != "" {
		labels[workloadNetworkLabel] = spec.Network
	}
	selector := map[string]string{workloadLabel: identity}

	var created []ObjectRef
	apply := func(object k8sruntime.Object) error {
		unstructuredObject, err := toUnstructured(object)
		if err != nil {
			return err
		}
		result, err := c.Apply(ctx, unstructuredObject, ApplyOptions{Namespace: namespace, OwnerID: ownerID, FieldManager: "aven-workloads"})
		if err != nil {
			return err
		}
		if result.Created {
			created = append(created, result.Ref)
		}
		return nil
	}
	rollback := func(cause error) error {
		var cleanup []error
		for i := len(created) - 1; i >= 0; i-- {
			if err := c.Delete(context.WithoutCancel(ctx), created[i], ownerID, namespace, false); err != nil {
				cleanup = append(cleanup, err)
			}
		}
		return errors.Join(cause, errors.Join(cleanup...))
	}

	secretName := workloadSecretName(spec.Name)
	if len(spec.Env) > 0 {
		secret := &corev1.Secret{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
			ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: namespace, Labels: labels},
			Type:       corev1.SecretTypeOpaque,
			Data:       make(map[string][]byte, len(spec.Env)),
		}
		for key, value := range spec.Env {
			secret.Data[key] = []byte(value)
		}
		if err := apply(secret); err != nil {
			return rollback(fmt.Errorf("apply workload environment Secret: %w", err))
		}
	} else if err := c.Delete(ctx, ObjectRef{APIVersion: "v1", Kind: "Secret", Namespace: namespace, Name: secretName}, ownerID, namespace, false); err != nil {
		return rollback(fmt.Errorf("remove stale workload environment Secret: %w", err))
	}

	dnsConfig, err := c.workloadDNSConfig(ctx, namespace, spec.Aliases)
	if err != nil {
		return rollback(fmt.Errorf("configure Aven private DNS: %w", err))
	}
	singlePodClaim, err := c.mountsSinglePodClaim(ctx, namespace, spec.Mounts)
	if err != nil {
		return rollback(err)
	}
	workload, staleKind, err := workloadObject(namespace, labels, selector, secretName, spec, dnsConfig, c.gpuResource)
	if err != nil {
		return rollback(err)
	}
	// Set the strategy before apply so the rollout this apply starts already uses it, and again
	// after apply for a Deployment that apply just created.
	_, isDeployment := workload.(*appsv1.Deployment)
	if isDeployment {
		if err := c.setDeploymentStrategy(ctx, namespace, ownerID, resourceName, singlePodClaim); err != nil {
			return rollback(err)
		}
	}
	if err := apply(workload); err != nil {
		return rollback(fmt.Errorf("apply workload: %w", err))
	}
	if isDeployment {
		if err := c.setDeploymentStrategy(ctx, namespace, ownerID, resourceName, singlePodClaim); err != nil {
			return rollback(err)
		}
	}

	if len(spec.Ports) > 0 {
		service := workloadService(namespace, labels, selector, spec)
		if err := apply(service); err != nil {
			return rollback(fmt.Errorf("apply workload Service: %w", err))
		}
	} else {
		ref := ObjectRef{APIVersion: "v1", Kind: "Service", Namespace: namespace, Name: resourceName}
		if err := c.Delete(ctx, ref, ownerID, namespace, false); err != nil {
			return rollback(fmt.Errorf("remove stale workload Service: %w", err))
		}
	}
	if staleKind != "" {
		kind, apiVersion := staleKind, "apps/v1"
		if kind == "Job" {
			apiVersion = "batch/v1"
		}
		if err := c.Delete(ctx, ObjectRef{APIVersion: apiVersion, Kind: kind, Namespace: namespace, Name: resourceName}, ownerID, namespace, false); err != nil {
			return fmt.Errorf("remove stale workload %s: %w", kind, err)
		}
	}
	if _, ok := workload.(*appsv1.Deployment); ok && spec.Labels[node.LabelRole] == node.RoleApp {
		instanceID, envID := spec.Labels[node.LabelInstance], spec.Labels[node.LabelEnv]
		if instanceID == "" || envID == "" {
			return errors.New("Aven app workload is missing its instance or environment label")
		}
		if err := c.reconcilePrivateService(ctx, namespace, instanceID, envID); err != nil {
			return fmt.Errorf("apply Kubernetes private service: %w", err)
		}
	}
	return nil
}

// RunWorkloadToCompletion runs an Aven pre-deploy or cron command as a Job,
// forwards its logs while it runs, and removes the Job after it exits.
func (c *Client) RunWorkloadToCompletion(ctx context.Context, namespace, ownerID string, spec node.RunSpec, out func(stream, line string)) (int, error) {
	if ownerID != WorkloadOwnerID(spec.Name) {
		return -1, errors.New("Kubernetes run owner ID does not match the workload name")
	}
	spec.Restart = "no"
	if err := validateWorkload(namespace, ownerID, spec); err != nil {
		return -1, err
	}
	namespace, placeErr := c.placeWorkload(ctx, namespace, spec)
	if placeErr != nil {
		return -1, placeErr
	}
	dnsConfig, err := c.workloadDNSConfig(ctx, namespace, spec.Aliases)
	if err != nil {
		return -1, fmt.Errorf("configure Aven private DNS: %w", err)
	}
	labels := copyLabels(spec.Labels)
	labels[workloadLabel] = workloadIdentity(spec.Name)
	if spec.Network != "" {
		labels[workloadNetworkLabel] = spec.Network
	}
	selector := map[string]string{workloadLabel: workloadIdentity(spec.Name)}
	object, staleKind, err := workloadObject(namespace, labels, selector, workloadSecretName(spec.Name), spec, dnsConfig, c.gpuResource)
	if err != nil {
		return -1, err
	}
	job, ok := object.(*batchv1.Job)
	if !ok {
		return -1, errors.New("Kubernetes one-shot workload did not produce a Job")
	}
	resourceName := WorkloadServiceName(spec.Name)
	jobRef := ObjectRef{APIVersion: "batch/v1", Kind: "Job", Namespace: namespace, Name: resourceName}
	if err := c.Delete(ctx, jobRef, ownerID, namespace, false); err != nil {
		return -1, err
	}
	if staleKind != "" {
		staleAPI := "apps/v1"
		if staleKind == "Job" {
			staleAPI = "batch/v1"
		}
		if err := c.Delete(ctx, ObjectRef{APIVersion: staleAPI, Kind: staleKind, Namespace: namespace, Name: resourceName}, ownerID, namespace, false); err != nil {
			return -1, err
		}
	}
	secretName := workloadSecretName(spec.Name)
	secretRef := ObjectRef{APIVersion: "v1", Kind: "Secret", Namespace: namespace, Name: secretName}
	if len(spec.Env) > 0 {
		secret := &corev1.Secret{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
			ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: namespace, Labels: labels},
			Type:       corev1.SecretTypeOpaque,
			Data:       make(map[string][]byte, len(spec.Env)),
		}
		for key, value := range spec.Env {
			secret.Data[key] = []byte(value)
		}
		unstructuredSecret, err := toUnstructured(secret)
		if err != nil {
			return -1, err
		}
		if _, err := c.Apply(ctx, unstructuredSecret, ApplyOptions{Namespace: namespace, OwnerID: ownerID, FieldManager: "aven-workloads"}); err != nil {
			return -1, fmt.Errorf("apply one-shot workload environment Secret: %w", err)
		}
	} else if err := c.Delete(ctx, secretRef, ownerID, namespace, false); err != nil {
		return -1, fmt.Errorf("remove stale one-shot workload environment Secret: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_ = c.Delete(cleanupCtx, secretRef, ownerID, namespace, false)
	}()
	unstructuredJob, err := toUnstructured(job)
	if err != nil {
		return -1, err
	}
	if _, err := c.Apply(ctx, unstructuredJob, ApplyOptions{Namespace: namespace, OwnerID: ownerID, FieldManager: "aven-workloads"}); err != nil {
		return -1, fmt.Errorf("create Kubernetes run Job: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_ = c.Delete(cleanupCtx, jobRef, ownerID, namespace, false)
	}()

	logCtx, cancelLogs := context.WithCancel(ctx)
	logDone := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			pods, err := c.workloadPods(logCtx, namespace, spec.Name)
			if err != nil {
				logDone <- err
				return
			}
			// Logs can be opened only after the app container has started; before that the
			// API answers "waiting to start: ContainerCreating".
			if len(pods) > 0 && appContainerStarted(pods[0]) {
				logDone <- c.WorkloadLogs(logCtx, namespace, spec.Name, "all", "", true, func(line node.LogLine) {
					if out != nil {
						out(line.Stream, line.Msg)
					}
				})
				return
			}
			select {
			case <-logCtx.Done():
				logDone <- logCtx.Err()
				return
			case <-ticker.C:
			}
		}
	}()
	defer cancelLogs()

	jobResource := c.api.Resource(schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}).Namespace(namespace)
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		current, err := jobResource.Get(ctx, resourceName, metav1.GetOptions{})
		if err != nil {
			return -1, fmt.Errorf("inspect Kubernetes run Job: %w", err)
		}
		if done, exitCode := jobRunResult(current); done {
			if exitCode != 0 {
				if pods, err := c.workloadPods(ctx, namespace, spec.Name); err == nil {
					for _, pod := range pods {
						if code := workloadState(spec.Name, pod).ExitCode; code != 0 {
							exitCode = code
							break
						}
					}
				}
			}
			cancelLogs()
			select {
			case logErr := <-logDone:
				if logErr != nil && !errors.Is(logErr, context.Canceled) {
					return exitCode, fmt.Errorf("read Kubernetes run logs: %w", logErr)
				}
			case <-time.After(3 * time.Second):
			}
			return exitCode, nil
		}
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-ticker.C:
		}
	}
}

// appContainerStarted reports whether the Pod's "app" container is running or has terminated.
func appContainerStarted(pod *unstructured.Unstructured) bool {
	statuses, _, _ := unstructured.NestedSlice(pod.Object, "status", "containerStatuses")
	for _, raw := range statuses {
		status, ok := raw.(map[string]interface{})
		if !ok || status["name"] != "app" {
			continue
		}
		if _, running, _ := unstructured.NestedMap(status, "state", "running"); running {
			return true
		}
		if _, terminated, _ := unstructured.NestedMap(status, "state", "terminated"); terminated {
			return true
		}
	}
	return false
}

func jobRunResult(job *unstructured.Unstructured) (bool, int) {
	conditions, found, _ := unstructured.NestedSlice(job.Object, "status", "conditions")
	if !found {
		return false, -1
	}
	for _, raw := range conditions {
		condition, ok := raw.(map[string]interface{})
		if !ok || condition["status"] != "True" {
			continue
		}
		switch condition["type"] {
		case "Complete":
			return true, 0
		case "Failed":
			return true, 1
		}
	}
	return false, -1
}

// EnsureEnvironmentNetwork isolates Aven Pods from other environments with a NetworkPolicy.
func (c *Client) EnsureEnvironmentNetwork(ctx context.Context, namespace, name string, labels map[string]string) error {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	envID := labels[node.LabelEnv]
	if envID == "" || len(validation.IsValidLabelValue(envID)) > 0 {
		return errors.New("environment network requires a valid Aven environment ID")
	}
	namespace, err := c.placeNamespace(ctx, namespace, name, labels)
	if err != nil {
		return err
	}
	if sandboxID := labels[node.LabelSandbox]; sandboxID != "" {
		return c.ensureSandboxNetwork(ctx, namespace, name, sandboxID, labels)
	}
	ownerID := WorkloadOwnerID(name)
	policyName := hashedName("aven-env-", name)
	policy := &networkingv1.NetworkPolicy{
		TypeMeta:   metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy"},
		ObjectMeta: metav1.ObjectMeta{Name: policyName, Namespace: namespace, Labels: copyLabels(labels)},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{node.LabelEnv: envID}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{
				{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{node.LabelEnv: envID}}},
				// The ingress, TCP and mesh Pods and the controller run in the agent chart's namespace.
				{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{node.LabelRole: "proxy"}},
					NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: c.dnsNamespace(namespace)}}},
			}},
			},
		},
	}
	object, err := toUnstructured(policy)
	if err != nil {
		return err
	}
	_, err = c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: ownerID, FieldManager: "aven-workloads"})
	return err
}

// ensureSandboxNetwork gives an isolated sandbox's Pods a NetworkPolicy that allows egress only to
// public addresses and to the Aven private DNS Pods, so code in a sandbox cannot reach
// the cluster's other Pods or private networks. Like environment isolation, it needs a CNI that
// enforces NetworkPolicy.
func (c *Client) ensureSandboxNetwork(ctx context.Context, namespace, name, sandboxID string, labels map[string]string) error {
	if len(validation.IsValidLabelValue(sandboxID)) > 0 {
		return errors.New("sandbox network requires a valid Aven sandbox ID")
	}
	dnsPort := intstr.FromInt(5353)
	udp, tcp := corev1.ProtocolUDP, corev1.ProtocolTCP
	policy := &networkingv1.NetworkPolicy{
		TypeMeta:   metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy"},
		ObjectMeta: metav1.ObjectMeta{Name: hashedName("aven-env-", name), Namespace: namespace, Labels: copyLabels(labels)},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{node.LabelSandbox: sandboxID}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Egress: []networkingv1.NetworkPolicyEgressRule{
				{To: []networkingv1.NetworkPolicyPeer{
					{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16"}}},
					{IPBlock: &networkingv1.IPBlock{CIDR: "::/0", Except: []string{"fc00::/7", "fe80::/10"}}},
				}},
				{To: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}, NamespaceSelector: &metav1.LabelSelector{}}},
					Ports: []networkingv1.NetworkPolicyPort{{Protocol: &udp, Port: &dnsPort}, {Protocol: &tcp, Port: &dnsPort}}},
			},
		},
	}
	object, err := toUnstructured(policy)
	if err != nil {
		return err
	}
	_, err = c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: WorkloadOwnerID(name), FieldManager: "aven-workloads"})
	return err
}

// SandboxImage returns the image of a running Aven sandbox workload.
func (c *Client) SandboxImage(ctx context.Context, namespace, name string) (string, error) {
	namespace = c.WorkloadNamespace(ctx, namespace, name)
	podName, err := c.runningWorkloadPod(ctx, namespace, name)
	if err != nil {
		return "", err
	}
	pod, err := c.core.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("read sandbox Pod: %w", err)
	}
	if pod.Labels[node.LabelRole] != node.RoleSandbox {
		return "", errors.New("workload is not an Aven sandbox")
	}
	for _, container := range pod.Spec.Containers {
		if container.Name == "app" {
			return container.Image, nil
		}
	}
	return "", errors.New("sandbox Pod has no app container")
}

// DeleteEnvironmentNetwork removes only the policy created for this Aven environment network.
func (c *Client) DeleteEnvironmentNetwork(ctx context.Context, namespace, name string) error {
	namespace = c.environmentNetworkNamespace(ctx, namespace, name)
	defer c.forget(name)
	return c.Delete(ctx, ObjectRef{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy", Namespace: namespace, Name: hashedName("aven-env-", name)}, WorkloadOwnerID(name), namespace, false)
}

// EnsureVolume creates an Aven-owned PVC. The configured Aven size limit is
// used as the requested capacity; otherwise the cluster gets a 1 GiB default.
func (c *Client) EnsureVolume(ctx context.Context, namespace, name string, labels map[string]string) error {
	return c.EnsureVolumeWithOptions(ctx, namespace, name, labels, "", "")
}

// EnsureVolumeWithOptions creates an Aven PVC using the selected storage class and access mode.
func (c *Client) EnsureVolumeWithOptions(ctx context.Context, namespace, name string, labels map[string]string, storageClass, accessMode string) error {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("invalid volume name %q: %s", name, strings.Join(errs, ", "))
	}
	namespace, err := c.placeNamespace(ctx, namespace, name, labels)
	if err != nil {
		return err
	}
	if storageClass != "" && len(validation.IsDNS1123Subdomain(storageClass)) > 0 {
		return fmt.Errorf("invalid Kubernetes StorageClass name %q", storageClass)
	}
	if accessMode == "" {
		accessMode = string(corev1.ReadWriteOnce)
	}
	mode := corev1.PersistentVolumeAccessMode(accessMode)
	switch mode {
	case corev1.ReadWriteOnce, corev1.ReadOnlyMany, corev1.ReadWriteMany, corev1.ReadWriteOncePod:
	default:
		return fmt.Errorf("unsupported Kubernetes PVC access mode %q", accessMode)
	}
	ownerID := WorkloadOwnerID(name)
	size := resource.MustParse("1Gi")
	if raw := labels[volumeSizeLimitLabel]; raw != "" {
		megabytes, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || megabytes < 1 || megabytes > 16*1024*1024 {
			return fmt.Errorf("invalid volume size limit %q MiB", raw)
		}
		size = resource.MustParse(fmt.Sprintf("%dMi", megabytes))
	}
	pvcResource := c.api.Resource(schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumeclaims"}).Namespace(namespace)
	existing, err := pvcResource.Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		if !ownedBy(existing, ownerID) {
			return fmt.Errorf("%w: PersistentVolumeClaim %q", ErrOwnershipConflict, name)
		}
		currentClass, hasClass, err := unstructured.NestedString(existing.Object, "spec", "storageClassName")
		if err != nil {
			return fmt.Errorf("read PVC %q StorageClass: %w", name, err)
		}
		if storageClass != "" && (!hasClass || currentClass != storageClass) {
			return fmt.Errorf("PVC %q already uses StorageClass %q; create a new volume to use %q", name, currentClass, storageClass)
		}
		currentModes, hasModes, err := unstructured.NestedStringSlice(existing.Object, "spec", "accessModes")
		if err != nil {
			return fmt.Errorf("read PVC %q access modes: %w", name, err)
		}
		if hasModes && (len(currentModes) != 1 || currentModes[0] != accessMode) {
			return fmt.Errorf("PVC %q already uses access modes %v; create a new volume to use %q", name, currentModes, accessMode)
		}
		currentRequest, found, err := unstructured.NestedString(existing.Object, "spec", "resources", "requests", "storage")
		if err != nil {
			return fmt.Errorf("read PVC %q storage request: %w", name, err)
		}
		if found {
			currentSize, err := resource.ParseQuantity(currentRequest)
			if err != nil {
				return fmt.Errorf("parse PVC %q storage request %q: %w", name, currentRequest, err)
			}
			switch currentSize.Cmp(size) {
			case 1:
				size = currentSize
			case -1:
				if err := c.checkVolumeExpansion(ctx, name, currentClass); err != nil {
					return err
				}
			}
		}
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("read PVC %q before reconciling: %w", name, err)
	}
	claim := &corev1.PersistentVolumeClaim{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: copyLabels(labels)},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{mode},
			Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: size}},
		},
	}
	if storageClass != "" {
		claim.Spec.StorageClassName = &storageClass
	}
	object, err := toUnstructured(claim)
	if err != nil {
		return err
	}
	_, err = c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: ownerID, FieldManager: "aven-workloads"})
	return err
}

// RemoveVolume deletes an Aven-owned PVC. Kubernetes finalizers keep the claim until its storage is detached.
func (c *Client) RemoveVolume(ctx context.Context, namespace, name string) error {
	namespace = c.volumeNamespace(ctx, namespace, name)
	defer c.forget(name)
	return c.Delete(ctx, ObjectRef{APIVersion: "v1", Kind: "PersistentVolumeClaim", Namespace: namespace, Name: name}, WorkloadOwnerID(name), namespace, false)
}

// EnsureImagePullSecret stores registry credentials as a namespaced Kubernetes dockerconfigjson Secret.
func (c *Client) EnsureImagePullSecret(ctx context.Context, namespace, image string, auth *node.RegistryAuth) error {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	host := node.ImageHost(image)
	entry := map[string]string{}
	if auth != nil {
		if auth.Host != "" && node.MatchAuth(image, []node.RegistryAuth{*auth}) == nil {
			return fmt.Errorf("registry credentials for %q do not match image registry %q", auth.Host, host)
		}
		if auth.Username != "" {
			entry["username"], entry["password"] = auth.Username, auth.Password
			entry["auth"] = base64.StdEncoding.EncodeToString([]byte(auth.Username + ":" + auth.Password))
		}
	}
	registryKey := host
	if host == "docker.io" {
		registryKey = "https://index.docker.io/v1/"
	}
	config, err := json.Marshal(map[string]any{"auths": map[string]any{registryKey: entry}})
	if err != nil {
		return err
	}
	name := imagePullSecretName(host)
	labels := map[string]string{node.LabelManaged: "true", workloadLabel: workloadIdentity("registry:" + host)}
	secret := &corev1.Secret{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		Type:       corev1.SecretTypeDockerConfigJson,
		Data:       map[string][]byte{corev1.DockerConfigJsonKey: config},
	}
	object, err := toUnstructured(secret)
	if err != nil {
		return err
	}
	_, err = c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: WorkloadOwnerID("registry:" + host), FieldManager: "aven-workloads"})
	return err
}

func imagePullSecretName(host string) string { return hashedName("aven-pull-", host) }

// DeleteWorkload removes only the resources owned by this Aven deployment.
func (c *Client) DeleteWorkload(ctx context.Context, namespace, ownerID, name string) error {
	namespace = c.WorkloadNamespace(ctx, namespace, name)
	defer c.forget(name)
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	if strings.TrimSpace(ownerID) == "" {
		return errors.New("Aven workload owner ID is required")
	}
	if errs := validation.IsValidLabelValue(ownerID); len(errs) > 0 {
		return fmt.Errorf("invalid Aven workload owner ID: %s", strings.Join(errs, ", "))
	}
	if !workloadNameRe.MatchString(name) {
		return fmt.Errorf("invalid workload name %q", name)
	}
	instanceID, envID, isApp := c.deploymentPrivateIdentity(ctx, namespace, name, ownerID)
	secretName := workloadSecretName(name)
	name = WorkloadServiceName(name)
	refs := []ObjectRef{
		{APIVersion: "v1", Kind: "Service", Namespace: namespace, Name: name},
		{APIVersion: "apps/v1", Kind: "Deployment", Namespace: namespace, Name: name},
		{APIVersion: "batch/v1", Kind: "Job", Namespace: namespace, Name: name},
		{APIVersion: "v1", Kind: "Secret", Namespace: namespace, Name: secretName},
	}
	var errs []error
	for _, ref := range refs {
		if err := c.Delete(ctx, ref, ownerID, namespace, false); err != nil {
			errs = append(errs, err)
		}
	}
	if isApp && instanceID != "" && envID != "" {
		if err := c.reconcilePrivateService(ctx, namespace, instanceID, envID); err != nil {
			errs = append(errs, fmt.Errorf("reconcile Aven private DNS Service: %w", err))
		}
	}
	return errors.Join(errs...)
}

func validateWorkload(namespace, ownerID string, spec node.RunSpec) error {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	if strings.TrimSpace(ownerID) == "" {
		return errors.New("Aven workload owner ID is required")
	}
	if !workloadNameRe.MatchString(spec.Name) {
		return fmt.Errorf("invalid workload name %q", spec.Name)
	}
	if strings.TrimSpace(spec.Image) == "" {
		return errors.New("workload image is required")
	}
	if spec.GPUs < 0 || spec.GPUs > node.MaxGPUs {
		return fmt.Errorf("gpu_count must be 1..%d on Kubernetes", node.MaxGPUs)
	}
	if spec.GPUMemoryMB != 0 || spec.GPUPercent != 0 {
		return errors.New("gpu_memory_mb and gpu_percent are not supported on Kubernetes")
	}
	if err := spec.Scheduling.Validate(); err != nil {
		return err
	}
	if spec.Network != "" && !strings.HasPrefix(spec.Network, "aven-") {
		return errors.New("workload network is not Aven managed")
	}
	if len(spec.Publish) > 0 {
		return errors.New("host port publishing is not supported for Kubernetes workloads")
	}
	for _, mount := range spec.Mounts {
		if mount.Bind != "" {
			return errors.New("host bind mounts are not supported for Kubernetes workloads")
		}
		if mount.Volume == "" || !strings.HasPrefix(mount.Volume, "aven-vol-") {
			return fmt.Errorf("mount at %s does not reference an Aven volume", mount.Path)
		}
		if !strings.HasPrefix(mount.Path, "/") {
			return fmt.Errorf("mount path %q must be absolute", mount.Path)
		}
	}
	for _, port := range spec.Ports {
		if port < 1 || port > 65535 {
			return fmt.Errorf("invalid workload port %d", port)
		}
	}
	for key := range spec.Env {
		if errs := validation.IsEnvVarName(key); len(errs) > 0 {
			return fmt.Errorf("invalid environment variable name %q: %s", key, strings.Join(errs, ", "))
		}
	}
	if spec.CPUs != "" {
		quantity, err := resource.ParseQuantity(spec.CPUs)
		if err != nil {
			return fmt.Errorf("invalid CPU limit %q: %w", spec.CPUs, err)
		}
		if quantity.Sign() <= 0 {
			return fmt.Errorf("CPU limit must be positive: %q", spec.CPUs)
		}
	}
	if spec.User != "" {
		parts := strings.Split(spec.User, ":")
		if len(parts) > 2 {
			return fmt.Errorf("Kubernetes workload user %q must be a numeric UID[:GID]", spec.User)
		}
		for _, part := range parts {
			if _, err := strconv.ParseInt(part, 10, 64); err != nil {
				return fmt.Errorf("Kubernetes workload user %q must be a numeric UID[:GID]", spec.User)
			}
		}
	}
	for _, host := range spec.ExtraHosts {
		name, ip, err := net.SplitHostPort(host)
		if err != nil || name == "" || net.ParseIP(ip) == nil {
			return fmt.Errorf("extra host %q must contain a hostname and IP address", host)
		}
	}
	return nil
}

// mountsSinglePodClaim reports whether any mounted PVC uses ReadWriteOncePod. A replacement Pod
// cannot mount such a claim while the old Pod holds it, and a rolling update keeps the old Pod
// until the replacement is ready, so the rollout would never finish.
func (c *Client) mountsSinglePodClaim(ctx context.Context, namespace string, mounts []node.Mount) (bool, error) {
	claims := c.api.Resource(schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumeclaims"}).Namespace(namespace)
	for _, mount := range mounts {
		claim, err := claims.Get(ctx, mount.Volume, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("read PVC %q access modes: %w", mount.Volume, err)
		}
		modes, _, err := unstructured.NestedStringSlice(claim.Object, "spec", "accessModes")
		if err != nil {
			return false, fmt.Errorf("read PVC %q access modes: %w", mount.Volume, err)
		}
		if slices.Contains(modes, string(corev1.ReadWriteOncePod)) {
			return true, nil
		}
	}
	return false, nil
}

// setDeploymentStrategy switches an existing workload Deployment to Recreate when it mounts a
// ReadWriteOncePod claim, so the old Pod releases the claim before its replacement starts during
// deploys and restarts, and back to RollingUpdate otherwise. It uses a merge patch because the
// API server fills in rollingUpdate defaults that server-side apply cannot remove, and Recreate
// rejects them. The strategy is therefore left out of the applied Deployment.
func (c *Client) setDeploymentStrategy(ctx context.Context, namespace, ownerID, name string, recreate bool) error {
	deployments := c.api.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}).Namespace(namespace)
	deployment, err := deployments.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read workload Deployment strategy: %w", err)
	}
	if !ownedBy(deployment, ownerID) {
		return fmt.Errorf("%w: Deployment %q", ErrOwnershipConflict, name)
	}
	current, _, _ := unstructured.NestedString(deployment.Object, "spec", "strategy", "type")
	patch := []byte(`{"spec":{"strategy":{"type":"RollingUpdate"}}}`)
	desired := string(appsv1.RollingUpdateDeploymentStrategyType)
	if recreate {
		patch = []byte(`{"spec":{"strategy":{"type":"Recreate","rollingUpdate":null}}}`)
		desired = string(appsv1.RecreateDeploymentStrategyType)
	}
	if current == desired {
		return nil
	}
	if _, err := deployments.Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{FieldManager: "aven-workloads"}); err != nil {
		return fmt.Errorf("set workload Deployment strategy to %s: %w", desired, err)
	}
	return nil
}

func workloadObject(namespace string, labels, selector map[string]string, secretName string, spec node.RunSpec, dnsConfig *corev1.PodDNSConfig, gpuResource string) (k8sruntime.Object, string, error) {
	container := corev1.Container{Name: "app", Image: spec.Image, ImagePullPolicy: corev1.PullAlways}
	if spec.Entrypoint != nil {
		container.Command = []string{*spec.Entrypoint}
	}
	container.Args = append([]string(nil), spec.Cmd...)
	container.WorkingDir = spec.WorkDir
	container.Ports = make([]corev1.ContainerPort, 0, len(spec.Ports))
	for _, port := range uniqueSortedPorts(spec.Ports) {
		container.Ports = append(container.Ports, corev1.ContainerPort{Name: fmt.Sprintf("p-%d", port), ContainerPort: int32(port), Protocol: corev1.ProtocolTCP})
	}
	if len(spec.Env) > 0 {
		for _, key := range sortedEnvKeys(spec.Env) {
			container.Env = append(container.Env, corev1.EnvVar{Name: key, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: secretName}, Key: key,
			}}})
		}
	}
	container.VolumeMounts = make([]corev1.VolumeMount, 0, len(spec.Mounts))
	volumes := make([]corev1.Volume, 0, len(spec.Mounts))
	for i, mount := range spec.Mounts {
		volumeName := fmt.Sprintf("data-%d", i)
		container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: volumeName, MountPath: mount.Path, ReadOnly: mount.ReadOnly})
		volumes = append(volumes, corev1.Volume{Name: volumeName, VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: mount.Volume}}})
	}
	if spec.MemoryMB > 0 || spec.CPUs != "" {
		limits, requests := corev1.ResourceList{}, corev1.ResourceList{}
		if spec.MemoryMB > 0 {
			q := resource.MustParse(fmt.Sprintf("%dMi", spec.MemoryMB))
			limits[corev1.ResourceMemory], requests[corev1.ResourceMemory] = q, q
		}
		if spec.CPUs != "" {
			q := resource.MustParse(spec.CPUs)
			limits[corev1.ResourceCPU], requests[corev1.ResourceCPU] = q, q
		}
		container.Resources = corev1.ResourceRequirements{Limits: limits, Requests: requests}
	}
	if spec.GPUs > 0 {
		if gpuResource == "" {
			gpuResource = DefaultGPUResource
		}
		if container.Resources.Limits == nil {
			container.Resources.Limits = corev1.ResourceList{}
		}
		container.Resources.Limits[corev1.ResourceName(gpuResource)] = *resource.NewQuantity(int64(spec.GPUs), resource.DecimalSI)
	}
	if spec.User != "" {
		parts := strings.Split(spec.User, ":")
		uid, _ := strconv.ParseInt(parts[0], 10, 64)
		security := &corev1.SecurityContext{RunAsUser: &uid}
		if len(parts) == 2 {
			gid, _ := strconv.ParseInt(parts[1], 10, 64)
			security.RunAsGroup = &gid
		}
		container.SecurityContext = security
	}
	podLabels := copyLabels(labels)
	privateAliases, _ := json.Marshal(spec.Aliases)
	podAnnotations := map[string]string{
		workloadNameAnnotation:   spec.Name,
		privateAliasesAnnotation: string(privateAliases),
	}
	pod := corev1.PodSpec{Containers: []corev1.Container{container}, Volumes: volumes, DNSConfig: dnsConfig,
		AutomountServiceAccountToken: boolPtr(false), NodeName: spec.NodeName}
	if dnsConfig != nil {
		pod.DNSPolicy = corev1.DNSNone
	}
	if spec.Scheduling != nil {
		pod.NodeSelector = spec.Scheduling.NodeSelector
		for _, t := range spec.Scheduling.Tolerations {
			pod.Tolerations = append(pod.Tolerations, corev1.Toleration{Key: t.Key, Operator: corev1.TolerationOperator(t.Operator),
				Value: t.Value, Effect: corev1.TaintEffect(t.Effect)})
		}
	}
	if instance := labels[node.LabelInstance]; instance != "" && spec.NodeName == "" {
		// Each replica is its own Deployment; spreading by instance keeps replicas on different nodes when it can.
		pod.TopologySpreadConstraints = []corev1.TopologySpreadConstraint{{
			MaxSkew: 1, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: corev1.ScheduleAnyway,
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{node.LabelInstance: instance}},
		}}
	}
	pod.ImagePullSecrets = []corev1.LocalObjectReference{{Name: imagePullSecretName(node.ImageHost(spec.Image))}}
	if spec.Hostname != "" {
		pod.Hostname = spec.Hostname
	}
	if len(spec.ExtraHosts) > 0 {
		pod.HostAliases = make([]corev1.HostAlias, 0, len(spec.ExtraHosts))
		for _, host := range spec.ExtraHosts {
			name, ip, _ := net.SplitHostPort(host)
			pod.HostAliases = append(pod.HostAliases, corev1.HostAlias{IP: ip, Hostnames: []string{name}})
		}
	}
	// Kubernetes Jobs preserve Docker's no-restart/on-failure semantics. Always-restarting
	// workloads use Deployments so Kubernetes replaces Pods after node failure.
	if spec.Restart == "no" || spec.Restart == "" || strings.HasPrefix(spec.Restart, "on-failure") {
		policy := corev1.RestartPolicyNever
		backoff := int32(0)
		if strings.HasPrefix(spec.Restart, "on-failure") {
			policy = corev1.RestartPolicyOnFailure
			if i := strings.IndexByte(spec.Restart, ':'); i >= 0 {
				n, err := strconv.ParseInt(spec.Restart[i+1:], 10, 32)
				if err != nil || n < 0 {
					return nil, "", fmt.Errorf("invalid on-failure restart policy %q", spec.Restart)
				}
				backoff = int32(n)
			}
		}
		pod.RestartPolicy = policy
		job := &batchv1.Job{
			TypeMeta:   metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
			ObjectMeta: metav1.ObjectMeta{Name: WorkloadServiceName(spec.Name), Namespace: namespace, Labels: labels, Annotations: map[string]string{workloadNameAnnotation: spec.Name, privateAliasesAnnotation: string(privateAliases)}},
			Spec: batchv1.JobSpec{
				BackoffLimit: &backoff, ManualSelector: boolPtr(true), Selector: &metav1.LabelSelector{MatchLabels: selector},
				Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: podLabels, Annotations: podAnnotations}, Spec: pod},
			},
		}
		if spec.ActiveDeadlineSeconds > 0 {
			job.Spec.ActiveDeadlineSeconds = &spec.ActiveDeadlineSeconds
		}
		return job, "Deployment", nil
	}
	if spec.Restart != "always" && spec.Restart != "unless-stopped" {
		return nil, "", fmt.Errorf("unsupported Kubernetes workload restart policy %q", spec.Restart)
	}
	pod.RestartPolicy = corev1.RestartPolicyAlways
	return &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: WorkloadServiceName(spec.Name), Namespace: namespace, Labels: labels, Annotations: map[string]string{workloadNameAnnotation: spec.Name, privateAliasesAnnotation: string(privateAliases)}},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32Ptr(1), Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: podLabels, Annotations: podAnnotations}, Spec: pod},
		},
	}, "Job", nil
}

func workloadService(namespace string, labels, selector map[string]string, spec node.RunSpec) *corev1.Service {
	ports := make([]corev1.ServicePort, 0, len(spec.Ports))
	for _, port := range uniqueSortedPorts(spec.Ports) {
		ports = append(ports, corev1.ServicePort{Name: fmt.Sprintf("p-%d", port), Port: int32(port), TargetPort: intstr.FromInt(port), Protocol: corev1.ProtocolTCP})
	}
	return &corev1.Service{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
		ObjectMeta: metav1.ObjectMeta{Name: WorkloadServiceName(spec.Name), Namespace: namespace, Labels: labels, Annotations: map[string]string{workloadNameAnnotation: spec.Name}},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, Selector: selector, Ports: ports},
	}
}

func toUnstructured(object k8sruntime.Object) (*unstructured.Unstructured, error) {
	data, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(object)
	if err != nil {
		return nil, fmt.Errorf("convert Kubernetes workload object: %w", err)
	}
	return &unstructured.Unstructured{Object: data}, nil
}

func workloadSecretName(name string) string { return hashedName("aven-env-", name) }

// WorkloadOwnerID derives a stable, Kubernetes-label-safe owner ID from an Aven workload name.
func WorkloadOwnerID(name string) string { return workloadIdentity(name) }

// WorkloadServiceName returns the Kubernetes DNS label used for a workload and its Service.
// Long Docker-compatible names are shortened deterministically and retain a unique suffix.
func WorkloadServiceName(name string) string {
	if len(name) <= 63 {
		return name
	}
	digest := sha256.Sum256([]byte(name))
	return strings.TrimRight(name[:54], "-") + "-" + hex.EncodeToString(digest[:4])
}

func workloadIdentity(name string) string {
	digest := sha256.Sum256([]byte(name))
	return hex.EncodeToString(digest[:12])
}

func hashedName(prefix, value string) string {
	digest := sha256.Sum256([]byte(value))
	return prefix + hex.EncodeToString(digest[:6])
}

func copyLabels(labels map[string]string) map[string]string {
	out := make(map[string]string, len(labels)+1)
	for key, value := range labels {
		out[key] = value
	}
	return out
}

func sortedEnvKeys(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func uniqueSortedPorts(ports []int) []int {
	out := append([]int(nil), ports...)
	sort.Ints(out)
	if len(out) < 2 {
		return out
	}
	unique := out[:1]
	for _, port := range out[1:] {
		if port != unique[len(unique)-1] {
			unique = append(unique, port)
		}
	}
	return unique
}

func int32Ptr(value int32) *int32 { return &value }

func boolPtr(value bool) *bool { return &value }

// InspectWorkloads returns the newest Pod state for each requested Aven workload.
func (c *Client) InspectWorkloads(ctx context.Context, namespace string, names []string) (map[string]*node.ContainerState, error) {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return nil, fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	out := make(map[string]*node.ContainerState, len(names))
	for _, name := range names {
		if !workloadNameRe.MatchString(name) {
			return nil, fmt.Errorf("invalid workload name %q", name)
		}
		workloadNamespace := c.WorkloadNamespace(ctx, namespace, name)
		pods, err := c.workloadPods(ctx, workloadNamespace, name)
		if err != nil {
			return nil, err
		}
		if len(pods) > 0 {
			out[name] = workloadState(name, pods[0])
			continue
		}
		state, err := c.workloadWithoutPod(ctx, workloadNamespace, name)
		if err != nil {
			return nil, err
		}
		if state != nil {
			out[name] = state
		}
	}
	return out, nil
}

// ListWorkloads lists Aven-owned app Deployments and Jobs in the managed namespace.
func (c *Client) ListWorkloads(ctx context.Context, namespace string) (map[string]map[string]string, error) {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return nil, fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	out := map[string]map[string]string{}
	selector := ManagedByLabel + "=" + managedByAven + "," + node.LabelRole + "=" + node.RoleApp
	for _, gvr := range []schema.GroupVersionResource{
		{Group: "apps", Version: "v1", Resource: "deployments"},
		{Group: "batch", Version: "v1", Resource: "jobs"},
	} {
		list, err := c.api.Resource(gvr).Namespace(c.listScope(namespace)).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err != nil {
			return nil, fmt.Errorf("list Kubernetes workloads: %w", err)
		}
		for i := range list.Items {
			item := &list.Items[i]
			ownerID := item.GetLabels()[OwnerIDLabel]
			if ownerID == "" || !ownedBy(item, ownerID) {
				continue
			}
			name := item.GetAnnotations()[workloadNameAnnotation]
			if name == "" {
				continue
			}
			out[name] = avenLabels(item.GetLabels())
		}
	}
	return out, nil
}

func (c *Client) workloadPods(ctx context.Context, namespace, name string) ([]*unstructured.Unstructured, error) {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return nil, fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	if !workloadNameRe.MatchString(name) {
		return nil, fmt.Errorf("invalid workload name %q", name)
	}
	gvr := schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	selector := workloadLabel + "=" + workloadIdentity(name)
	list, err := c.api.Resource(gvr).Namespace(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, fmt.Errorf("list workload Pods: %w", err)
	}
	pods := make([]*unstructured.Unstructured, 0, len(list.Items))
	for i := range list.Items {
		pod := &list.Items[i]
		if c.ownedWorkloadPod(ctx, namespace, name, pod) {
			pods = append(pods, pod)
		}
	}
	sort.SliceStable(pods, func(i, j int) bool { return pods[i].GetCreationTimestamp().After(pods[j].GetCreationTimestamp().Time) })
	return pods, nil
}

func (c *Client) ownedWorkloadPod(ctx context.Context, namespace, name string, pod *unstructured.Unstructured) bool {
	refs := pod.GetOwnerReferences()
	resourceName := WorkloadServiceName(name)
	ownerID := WorkloadOwnerID(name)
	for _, ref := range refs {
		var gvr schema.GroupVersionResource
		switch {
		case ref.Kind == "ReplicaSet" && ref.APIVersion == "apps/v1":
			// Deployment Pods are owned by a ReplicaSet; follow it to its Deployment.
			rs, err := c.api.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "replicasets"}).
				Namespace(namespace).Get(ctx, ref.Name, metav1.GetOptions{})
			if err != nil {
				return false
			}
			deployment, ok := controllerRef(rs.GetOwnerReferences(), "apps/v1", "Deployment")
			if !ok || deployment != resourceName {
				continue
			}
			ref.Name = deployment
			gvr = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
		case ref.Kind == "Deployment" && ref.APIVersion == "apps/v1":
			gvr = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
		case ref.Kind == "Job" && ref.APIVersion == "batch/v1":
			gvr = schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}
		default:
			continue
		}
		if ref.Name != resourceName {
			continue
		}
		owner, err := c.api.Resource(gvr).Namespace(namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		return err == nil && ownedBy(owner, ownerID) && owner.GetLabels()[workloadLabel] == workloadIdentity(name)
	}
	return false
}

// controllerRef returns the name of the controlling owner of the given kind.
func controllerRef(refs []metav1.OwnerReference, apiVersion, kind string) (string, bool) {
	for _, ref := range refs {
		if ref.APIVersion == apiVersion && ref.Kind == kind && ref.Controller != nil && *ref.Controller {
			return ref.Name, true
		}
	}
	return "", false
}

// fatalWaitingReasons are container waiting reasons that do not resolve without a new
// image, credentials, or configuration. Other waiting reasons (ContainerCreating,
// PodInitializing) are normal start-up and keep the workload "starting".
var fatalWaitingReasons = map[string]bool{
	"ErrImagePull": true, "ImagePullBackOff": true, "InvalidImageName": true, "ErrImageNeverPull": true,
	"CreateContainerConfigError": true, "CreateContainerError": true, "RunContainerError": true,
}

func workloadState(name string, pod *unstructured.Unstructured) *node.ContainerState {
	state := &node.ContainerState{Name: name, Status: "created", Labels: avenLabels(pod.GetLabels()), IPs: map[string][]string{}}
	if phase, _, _ := unstructured.NestedString(pod.Object, "status", "phase"); phase != "" {
		switch phase {
		case string(corev1.PodPending):
			state.Status = "starting"
		case string(corev1.PodRunning):
			state.Status, state.Running = "running", true
		case string(corev1.PodSucceeded), string(corev1.PodFailed):
			state.Status = "exited"
		case string(corev1.PodUnknown):
			state.Status = "dead"
		}
	}
	if ip, _, _ := unstructured.NestedString(pod.Object, "status", "podIP"); ip != "" {
		if network := pod.GetLabels()[workloadNetworkLabel]; network != "" {
			state.IPs[network] = []string{ip}
		}
	}
	if statuses, found, _ := unstructured.NestedSlice(pod.Object, "status", "containerStatuses"); found {
		for _, raw := range statuses {
			status, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			if restart, ok := status["restartCount"].(int64); ok {
				state.RestartCount += int(restart)
			}
			if running, ok, _ := unstructured.NestedMap(status, "state", "running"); ok {
				if started, ok, _ := unstructured.NestedString(running, "startedAt"); ok {
					state.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
				}
			}
			if terminated, ok, _ := unstructured.NestedMap(status, "state", "terminated"); ok {
				if code, ok := terminated["exitCode"].(int64); ok {
					state.ExitCode = int(code)
				}
			}
			if waiting, ok, _ := unstructured.NestedMap(status, "state", "waiting"); ok {
				reason, _ := waiting["reason"].(string)
				switch {
				case reason == "CrashLoopBackOff":
					state.Status = "restarting"
				case fatalWaitingReasons[reason]:
					// Kubernetes keeps retrying these, but they need a new image or configuration.
					state.Status, state.Running = "dead", false
					state.Reason = reason
					if message, _ := waiting["message"].(string); message != "" {
						state.Reason += ": " + message
					}
				}
			}
		}
	}
	if volumes, found, _ := unstructured.NestedSlice(pod.Object, "spec", "volumes"); found {
		for _, raw := range volumes {
			volume, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			claim, _, _ := unstructured.NestedString(volume, "persistentVolumeClaim", "claimName")
			if claim != "" {
				state.Volumes = append(state.Volumes, claim)
			}
		}
	}
	return state
}

func avenLabels(labels map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range labels {
		if strings.HasPrefix(key, "aven.") {
			out[key] = value
		}
	}
	if labels[ManagedByLabel] == managedByAven {
		out[node.LabelManaged] = "true"
	}
	return out
}

// ownerWithoutPodStatus reports a Deployment or Job whose Pod does not exist. A Deployment
// scaled to zero is stopped ("created", like a stopped Docker container); otherwise the
// controller has not created the Pod yet, so the workload is still "starting". A finished
// Job is "exited".
func ownerWithoutPodStatus(resource string, obj *unstructured.Unstructured) string {
	switch resource {
	case "deployments":
		replicas, found, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
		if found && replicas == 0 {
			return "created"
		}
		return "starting"
	case "jobs":
		for _, field := range []string{"succeeded", "failed"} {
			if n, _, _ := unstructured.NestedInt64(obj.Object, "status", field); n > 0 {
				return "exited"
			}
		}
		return "starting"
	}
	return "created"
}

func (c *Client) workloadWithoutPod(ctx context.Context, namespace, name string) (*node.ContainerState, error) {
	resourceName := WorkloadServiceName(name)
	ownerID := WorkloadOwnerID(name)
	for _, gvr := range []schema.GroupVersionResource{
		{Group: "apps", Version: "v1", Resource: "deployments"},
		{Group: "batch", Version: "v1", Resource: "jobs"},
	} {
		obj, err := c.api.Resource(gvr).Namespace(namespace).Get(ctx, resourceName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !ownedBy(obj, ownerID) || obj.GetLabels()[workloadLabel] != workloadIdentity(name) {
			return nil, nil
		}
		state := &node.ContainerState{Name: name, Status: ownerWithoutPodStatus(gvr.Resource, obj), Labels: avenLabels(obj.GetLabels())}
		if volumes, found, _ := unstructured.NestedSlice(obj.Object, "spec", "template", "spec", "volumes"); found {
			for _, raw := range volumes {
				volume, ok := raw.(map[string]interface{})
				if !ok {
					continue
				}
				claim, _, _ := unstructured.NestedString(volume, "persistentVolumeClaim", "claimName")
				if claim != "" {
					state.Volumes = append(state.Volumes, claim)
				}
			}
		}
		return state, nil
	}
	return nil, nil
}

// WorkloadAction applies start, stop, or restart to an owned Deployment or Job.
func (c *Client) WorkloadAction(ctx context.Context, namespace, name, action string) error {
	namespace = c.WorkloadNamespace(ctx, namespace, name)
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	if !workloadNameRe.MatchString(name) {
		return fmt.Errorf("invalid workload name %q", name)
	}
	if action != "start" && action != "stop" && action != "restart" {
		return fmt.Errorf("unsupported workload action %q", action)
	}
	logicalName := name
	resourceName := WorkloadServiceName(logicalName)
	ownerID := WorkloadOwnerID(logicalName)
	deploymentGVR := schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	deployment, err := c.api.Resource(deploymentGVR).Namespace(namespace).Get(ctx, resourceName, metav1.GetOptions{})
	if err == nil {
		if !ownedBy(deployment, ownerID) || deployment.GetLabels()[workloadLabel] != workloadIdentity(logicalName) {
			return fmt.Errorf("%w: Deployment %q", ErrOwnershipConflict, resourceName)
		}
		var patch []byte
		switch action {
		case "start":
			patch = []byte(`{"spec":{"replicas":1}}`)
		case "stop":
			patch = []byte(`{"spec":{"replicas":0}}`)
		case "restart":
			stamp := time.Now().UTC().Format(time.RFC3339Nano)
			patch, _ = json.Marshal(map[string]any{"spec": map[string]any{"template": map[string]any{"metadata": map[string]any{"annotations": map[string]string{"kubectl.kubernetes.io/restartedAt": stamp}}}}})
		}
		_, err = c.api.Resource(deploymentGVR).Namespace(namespace).Patch(ctx, resourceName, types.MergePatchType, patch, metav1.PatchOptions{})
		if err != nil {
			return err
		}
		if action == "stop" {
			return c.waitWorkloadStopped(ctx, namespace, logicalName)
		}
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("read workload Deployment: %w", err)
	}
	jobGVR := schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}
	job, err := c.api.Resource(jobGVR).Namespace(namespace).Get(ctx, resourceName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return node.ErrNoContainer
	}
	if err != nil {
		return fmt.Errorf("read workload Job: %w", err)
	}
	if !ownedBy(job, ownerID) || job.GetLabels()[workloadLabel] != workloadIdentity(logicalName) {
		return fmt.Errorf("%w: Job %q", ErrOwnershipConflict, resourceName)
	}
	if action == "restart" || action == "start" && jobCompleted(job) {
		return c.recreateJob(ctx, namespace, job)
	}
	suspend := action == "stop"
	patch, _ := json.Marshal(map[string]any{"spec": map[string]any{"suspend": suspend}})
	_, err = c.api.Resource(jobGVR).Namespace(namespace).Patch(ctx, resourceName, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return err
	}
	if action == "stop" {
		return c.waitWorkloadStopped(ctx, namespace, logicalName)
	}
	return nil
}

func (c *Client) waitWorkloadStopped(ctx context.Context, namespace, name string) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		pods, err := c.workloadPods(ctx, namespace, name)
		if err != nil {
			return err
		}
		active := false
		for _, pod := range pods {
			phase, _, _ := unstructured.NestedString(pod.Object, "status", "phase")
			if phase != string(corev1.PodSucceeded) && phase != string(corev1.PodFailed) {
				active = true
				break
			}
		}
		if !active {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for Kubernetes workload %q to stop: %w", name, ctx.Err())
		case <-ticker.C:
		}
	}
}

func jobCompleted(job *unstructured.Unstructured) bool {
	conditions, found, _ := unstructured.NestedSlice(job.Object, "status", "conditions")
	if !found {
		return false
	}
	for _, raw := range conditions {
		condition, ok := raw.(map[string]interface{})
		if ok && (condition["type"] == "Complete" || condition["type"] == "Failed") {
			return true
		}
	}
	return false
}

func (c *Client) recreateJob(ctx context.Context, namespace string, job *unstructured.Unstructured) error {
	name := job.GetName()
	ownerID := job.GetLabels()[OwnerIDLabel]
	ref := ObjectRef{APIVersion: "batch/v1", Kind: "Job", Namespace: namespace, Name: name}
	if err := c.Delete(ctx, ref, ownerID, namespace, false); err != nil {
		return err
	}
	resource := c.api.Resource(schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}).Namespace(namespace)
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	for {
		if _, err := resource.Get(ctx, name, metav1.GetOptions{}); apierrors.IsNotFound(err) {
			job.SetResourceVersion("")
			job.SetUID("")
			job.SetGeneration(0)
			unstructured.RemoveNestedField(job.Object, "status")
			_, err = c.Apply(ctx, job, ApplyOptions{Namespace: namespace, OwnerID: ownerID, FieldManager: "aven-workloads"})
			return err
		} else if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("timed out waiting for workload Job %q to be deleted", name)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// ProbeWorkload probes the newest running Pod from inside the cluster controller.
func (c *Client) ProbeWorkload(ctx context.Context, namespace, name, network, kind string, port int, path string) (bool, string) {
	states, err := c.InspectWorkloads(ctx, namespace, []string{name})
	if err != nil {
		return false, err.Error()
	}
	state := states[name]
	if state == nil || !state.Running {
		return false, "workload has no running Pod"
	}
	return node.ProbeState(ctx, state, network, kind, port, path)
}

// WorkloadLogs streams the application container's Kubernetes logs.
func (c *Client) WorkloadLogs(ctx context.Context, namespace, name, tail, since string, follow bool, out func(node.LogLine)) error {
	namespace = c.WorkloadNamespace(ctx, namespace, name)
	pods, err := c.workloadPods(ctx, namespace, name)
	if err != nil {
		return err
	}
	if len(pods) == 0 {
		return node.ErrNoContainer
	}
	options := &corev1.PodLogOptions{Container: "app", Follow: follow, Timestamps: true}
	if tail != "" && tail != "all" {
		n, err := strconv.ParseInt(tail, 10, 64)
		if err != nil || n < 0 || n > 100000 {
			return errors.New("invalid log tail")
		}
		options.TailLines = &n
	}
	if since != "" {
		parsed, err := time.Parse(time.RFC3339Nano, since)
		if err != nil {
			return errors.New("invalid log since timestamp")
		}
		stamp := metav1.NewTime(parsed)
		options.SinceTime = &stamp
	}
	stream, err := c.core.CoreV1().Pods(namespace).GetLogs(pods[0].GetName(), options).Stream(ctx)
	if err != nil {
		return fmt.Errorf("open Kubernetes workload logs: %w", err)
	}
	defer stream.Close()
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 32*1024), 2<<20)
	for scanner.Scan() {
		line := scanner.Text()
		stamp, msg, ok := strings.Cut(line, " ")
		if !ok {
			if out != nil {
				out(node.LogLine{T: time.Now().UTC(), Stream: "stdout", Msg: line})
			}
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			at = time.Now().UTC()
		}
		if out != nil {
			out(node.LogLine{T: at, Stream: "stdout", Msg: msg})
		}
	}
	return scanner.Err()
}
