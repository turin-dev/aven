package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/platform"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// MeshResolver resolves the Pod addresses of an Aven service in the controller's namespace for
// the mesh gateway, which sends connections for exported services to them.
type MeshResolver struct {
	Client    *Client
	Namespace string
}

func (r *MeshResolver) Upstreams(ctx context.Context, envID, serviceID string) ([]netip.Addr, error) {
	endpoints, err := r.Client.WorkloadEndpoints(ctx, r.Namespace)
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for ip, endpoint := range endpoints {
		if endpoint.EnvironmentID != envID || endpoint.ServiceID != serviceID {
			continue
		}
		if addr, err := netip.ParseAddr(ip); err == nil {
			out = append(out, addr)
		}
	}
	return out, nil
}

// EnvPodPrefixes returns single-address prefixes of each environment's workload Pods. The mesh
// gateway accepts connections to an environment's imports only from these addresses.
func (c *Client) EnvPodPrefixes(ctx context.Context, namespace string) (map[string][]netip.Prefix, error) {
	endpoints, err := c.WorkloadEndpoints(ctx, namespace)
	if err != nil {
		return nil, err
	}
	out := map[string][]netip.Prefix{}
	for ip, endpoint := range endpoints {
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			continue
		}
		out[endpoint.EnvironmentID] = append(out[endpoint.EnvironmentID], netip.PrefixFrom(addr, addr.BitLen()))
	}
	return out, nil
}

// PodSelector returns the labels that select the given Pod's Deployment replicas, used to point
// mesh import Services at the controller.
func (c *Client) PodSelector(ctx context.Context, namespace, pod string) (map[string]string, error) {
	current, err := c.core.CoreV1().Pods(namespace).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read controller Pod %q: %w", pod, err)
	}
	selector := map[string]string{}
	for _, key := range []string{"app.kubernetes.io/instance", "app.kubernetes.io/name"} {
		if value := current.Labels[key]; value != "" {
			selector[key] = value
		}
	}
	if len(selector) != 2 {
		return nil, fmt.Errorf("controller Pod %q lacks the chart's instance and name labels", pod)
	}
	return selector, nil
}

// MeshImport is a service on another node that workloads in this cluster reach through the mesh
// gateway: Ports maps each service port to the gateway's local port for it.
type MeshImport struct {
	EnvID   string
	Service string
	Aliases []string // environment-qualified names, for example db.production.aven.internal
	Ports   map[int]int
}

func meshImportName(envID, service string) string {
	return hashedName("aven-mesh-", envID+"/"+service)
}

func meshImportOwnerID(envID, service string) string {
	return WorkloadOwnerID("mesh-import:" + envID + "/" + service)
}

// MeshImportPorts returns the gateway ports existing import Services forward to, keyed like the
// gateway's listeners (env/service/port), so a gateway restart keeps the same ports.
func (c *Client) MeshImportPorts(ctx context.Context, namespace string) (map[string]int, error) {
	list, err := c.core.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{LabelSelector: node.LabelRole + "=" + node.RoleMeshProxy})
	if err != nil {
		return nil, fmt.Errorf("list mesh import Services: %w", err)
	}
	out := map[string]int{}
	for _, service := range list.Items {
		envID, name := service.Labels[node.LabelEnv], service.Annotations[meshServiceAnnotation]
		for _, port := range service.Spec.Ports {
			out[fmt.Sprintf("%s/%s/%d", envID, name, port.Port)] = port.TargetPort.IntValue()
		}
	}
	return out, nil
}

const meshServiceAnnotation = "aven.dev/mesh-service"

// ReconcileMeshImports keeps one ClusterIP Service per import, selecting the controller Pod and
// forwarding the service ports to the gateway's local ports, and deletes the import Services that
// are no longer wanted. The private DNS server answers the import's names with the Service address.
func (c *Client) ReconcileMeshImports(ctx context.Context, namespace string, selector map[string]string, imports []MeshImport) error {
	want := map[string]bool{}
	for _, im := range imports {
		name := meshImportName(im.EnvID, im.Service)
		want[name] = true
		aliases, err := json.Marshal(im.Aliases)
		if err != nil {
			return err
		}
		ports := make([]int, 0, len(im.Ports))
		for port := range im.Ports {
			ports = append(ports, port)
		}
		sort.Ints(ports)
		service := &corev1.Service{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace,
				Labels:      map[string]string{node.LabelManaged: "true", node.LabelRole: node.RoleMeshProxy, node.LabelEnv: im.EnvID},
				Annotations: map[string]string{privateAliasesAnnotation: string(aliases), meshServiceAnnotation: im.Service}},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, Selector: selector},
		}
		for _, port := range ports {
			service.Spec.Ports = append(service.Spec.Ports, corev1.ServicePort{Name: fmt.Sprintf("p-%d", port), Port: int32(port),
				TargetPort: intstr.FromInt(im.Ports[port]), Protocol: corev1.ProtocolTCP})
		}
		object, err := toUnstructured(service)
		if err != nil {
			return err
		}
		if _, err := c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: meshImportOwnerID(im.EnvID, im.Service), FieldManager: "aven-mesh"}); err != nil {
			return fmt.Errorf("apply mesh import Service for %s: %w", im.Service, err)
		}
	}
	list, err := c.core.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{LabelSelector: node.LabelRole + "=" + node.RoleMeshProxy})
	if err != nil {
		return fmt.Errorf("list mesh import Services: %w", err)
	}
	for _, service := range list.Items {
		if want[service.Name] {
			continue
		}
		owner := meshImportOwnerID(service.Labels[node.LabelEnv], service.Annotations[meshServiceAnnotation])
		if err := c.Delete(ctx, ObjectRef{APIVersion: "v1", Kind: "Service", Namespace: namespace, Name: service.Name}, owner, namespace, false); err != nil {
			return fmt.Errorf("delete mesh import Service %s: %w", service.Name, err)
		}
	}
	return nil
}

// ListMeshImportRecords returns the private DNS records of mesh import Services.
func (c *Client) ListMeshImportRecords(ctx context.Context, namespace string) ([]PrivateDNSRecord, error) {
	list, err := c.core.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{LabelSelector: node.LabelRole + "=" + node.RoleMeshProxy})
	if err != nil {
		return nil, fmt.Errorf("list mesh import Services: %w", err)
	}
	var out []PrivateDNSRecord
	for _, service := range list.Items {
		if service.Labels[ManagedByLabel] != managedByAven ||
			service.Labels[OwnerIDLabel] != meshImportOwnerID(service.Labels[node.LabelEnv], service.Annotations[meshServiceAnnotation]) {
			continue
		}
		aliases, err := privateAliases(service.Annotations[privateAliasesAnnotation])
		if err != nil {
			continue
		}
		ip := net.ParseIP(service.Spec.ClusterIP)
		if ip == nil {
			continue
		}
		out = append(out, PrivateDNSRecord{Aliases: aliases, Addresses: []net.IP{ip}})
	}
	return out, nil
}

// QualifiedMeshAliases returns an import's names in the form the private DNS server looks up:
// short names are qualified with the environment's private domain.
func QualifiedMeshAliases(aliases []string, envName string) []string {
	out := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		if !strings.Contains(alias, ".") {
			alias = platform.PrivateHost(alias, envName)
		}
		out = append(out, strings.ToLower(alias))
	}
	return mergeAliases(out)
}
