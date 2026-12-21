package kubernetes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Data-plane Pods carry traffic for the cluster: ingress, private DNS, TCP proxies and the mesh
// gateway. They run apart from the controller and serve from the settings the controller last saved
// in a Secret or ConfigMap, so they keep working while the controller or the Aven server is down.
const (
	DataPlaneIngress = "ingress"
	DataPlaneDNS     = "dns"
	DataPlaneTCP     = "tcp"
	DataPlaneMesh    = "mesh"
	DataPlaneFlows   = "flows"

	// DataPlaneLabel holds the role on every data-plane Pod.
	DataPlaneLabel = "aven.dev/data-plane"
	// DataPlaneStatusPort serves GET /status on each data-plane Pod for the controller.
	DataPlaneStatusPort = 9095
	// DataPlanePollInterval is how often data-plane Pods read their saved settings.
	DataPlanePollInterval = 2 * time.Second
)

// DataPlaneStatus is what a data-plane Pod reports at /status.
type DataPlaneStatus struct {
	Role string `json:"role"`
	// Applied identifies the saved settings the Pod serves, empty until it applied any.
	Applied string `json:"applied,omitempty"`
	// Rejected and Error name saved settings the Pod could not apply and why.
	Rejected string `json:"rejected,omitempty"`
	Error    string `json:"error,omitempty"`
	// Mesh is the mesh gateway's status (mesh.Status) on mesh Pods.
	Mesh json.RawMessage `json:"mesh,omitempty"`
}

// DataPlanePod is a running data-plane Pod.
type DataPlanePod struct {
	Name  string
	IP    string
	Ready bool
}

// DataPlanePods lists the release's running Pods of one data-plane role, sorted by name.
func (c *Client) DataPlanePods(ctx context.Context, namespace, release, role string) ([]DataPlanePod, error) {
	if len(validation.IsDNS1123Label(namespace)) > 0 {
		return nil, fmt.Errorf("invalid Kubernetes namespace %q", namespace)
	}
	if len(validation.IsValidLabelValue(release)) > 0 || release == "" {
		return nil, fmt.Errorf("invalid Helm release name %q", release)
	}
	selector := "app.kubernetes.io/instance=" + release + "," + DataPlaneLabel + "=" + role
	list, err := c.core.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, fmt.Errorf("list %s Pods: %w", role, err)
	}
	var out []DataPlanePod
	for i := range list.Items {
		pod := &list.Items[i]
		if pod.DeletionTimestamp != nil || pod.Status.Phase != corev1.PodRunning || pod.Status.PodIP == "" {
			continue
		}
		ready := false
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
				ready = true
			}
		}
		out = append(out, DataPlanePod{Name: pod.Name, IP: pod.Status.PodIP, Ready: ready})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// FetchDataPlaneStatus reads a data-plane Pod's /status.
func FetchDataPlaneStatus(ctx context.Context, pod DataPlanePod) (DataPlaneStatus, error) {
	var status DataPlaneStatus
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	url := "http://" + net.JoinHostPort(pod.IP, strconv.Itoa(DataPlaneStatusPort)) + "/status"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return status, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return status, fmt.Errorf("read the status of %s: %w", pod.Name, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return status, fmt.Errorf("read the status of %s: HTTP %d", pod.Name, response.StatusCode)
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, response.Body, 1<<20)).Decode(&status); err != nil {
		return status, fmt.Errorf("decode the status of %s: %w", pod.Name, err)
	}
	return status, nil
}

// FollowDataPlaneLogs follows one container's log in every Pod of a data-plane role, starting and
// stopping followers as Pods come and go.
func (c *Client) FollowDataPlaneLogs(ctx context.Context, namespace, release, role, container string, out func(string)) {
	followers := map[string]context.CancelFunc{}
	defer func() {
		for _, stop := range followers {
			stop()
		}
	}()
	for ctx.Err() == nil {
		pods, err := c.DataPlanePods(ctx, namespace, release, role)
		if err == nil {
			running := map[string]bool{}
			for _, pod := range pods {
				running[pod.Name] = true
				if followers[pod.Name] == nil {
					podCtx, stop := context.WithCancel(ctx)
					followers[pod.Name] = stop
					go c.FollowPodLogs(podCtx, namespace, pod.Name, container, out)
				}
			}
			for name, stop := range followers {
				if !running[name] {
					stop()
					delete(followers, name)
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
	}
}

// SaveOwnedSecret creates or replaces an Aven-owned Secret, such as the settings of a data-plane role.
func (c *Client) SaveOwnedSecret(ctx context.Context, namespace, name string, data map[string][]byte) error {
	secret := &corev1.Secret{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Type:       corev1.SecretTypeOpaque,
		Data:       data,
	}
	object, err := toUnstructured(secret)
	if err != nil {
		return err
	}
	if _, err := c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: ownedSecretOwnerID(name), FieldManager: "aven-secrets", ForceConflicts: true}); err != nil {
		return fmt.Errorf("save Secret %s: %w", name, err)
	}
	return nil
}

// OwnedSecret reads a Secret saved by SaveOwnedSecret; it returns nil data when the Secret
// does not exist.
func (c *Client) OwnedSecret(ctx context.Context, namespace, name string) (map[string][]byte, error) {
	secret, err := c.core.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Secret %s: %w", name, err)
	}
	if secret.Labels[ManagedByLabel] != managedByAven || secret.Labels[OwnerIDLabel] != ownedSecretOwnerID(name) {
		return nil, fmt.Errorf("Secret %s is not owned by Aven", name)
	}
	return secret.Data, nil
}

func ownedSecretOwnerID(name string) string { return WorkloadOwnerID("secret:" + name) }

// SettingsHash identifies saved data-plane settings in DataPlaneStatus.
func SettingsHash(settings []byte) string {
	digest := sha256.Sum256(settings)
	return hex.EncodeToString(digest[:12])
}

// NodePodAddresses returns the addresses of the Pods on a node that have their own network, in
// all namespaces.
func (c *Client) NodePodAddresses(ctx context.Context, nodeName string) (map[netip.Addr]bool, error) {
	list, err := c.core.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{FieldSelector: "spec.nodeName=" + nodeName})
	if err != nil {
		return nil, fmt.Errorf("list the Pods of node %s: %w", nodeName, err)
	}
	out := map[netip.Addr]bool{}
	for i := range list.Items {
		pod := &list.Items[i]
		if pod.Spec.HostNetwork {
			continue
		}
		for _, ip := range pod.Status.PodIPs {
			if addr, err := netip.ParseAddr(ip.IP); err == nil {
				out[addr] = true
			}
		}
	}
	return out, nil
}
