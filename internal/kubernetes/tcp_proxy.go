package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"sort"
	"strings"

	"github.com/turin-dev/aven/internal/node"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	tcpProxyOwnerResource = "tcp-proxy-service"
	tcpProxyConfigName    = "aven-tcp-proxy-routes"
	tcpProxyConfigOwner   = "tcp-proxy-config"
	tcpProxyLabel         = "aven.dev/tcp-proxy"
	tcpProxyConfigKey     = "routes.json"
)

// TCPProxyRoute is the persistent desired route used by the controller's TCP forwarders.
type TCPProxyRoute struct {
	InstanceID    string   `json:"instance_id"`
	ProjectID     string   `json:"project_id"`
	EnvID         string   `json:"env_id"`
	Network       string   `json:"network"`
	Target        string   `json:"target"`
	PublicPort    int      `json:"public_port"`
	ContainerPort int      `json:"container_port"`
	AllowCIDRs    []string `json:"allow_cidrs,omitempty"`
}

// SetTCPProxyServiceName enables the chart-managed public TCP LoadBalancer Service.
func (c *Client) SetTCPProxyServiceName(name string) error {
	name = strings.TrimSpace(name)
	if name != "" && len(validation.IsDNS1123Label(name)) > 0 {
		return fmt.Errorf("invalid Aven TCP proxy Service name %q", name)
	}
	c.tcpProxyService = name
	return nil
}

func TCPProxyServiceOwnerID() string { return WorkloadOwnerID(tcpProxyOwnerResource) }

// TCPProxyServiceAddress returns the allocated public host for an owned LoadBalancer Service.
func (c *Client) TCPProxyServiceAddress(ctx context.Context, namespace string) (string, bool, error) {
	service, err := c.getTCPProxyService(ctx, namespace)
	if err != nil {
		return "", false, err
	}
	for _, entry := range service.Status.LoadBalancer.Ingress {
		if entry.Hostname != "" {
			host := strings.ToLower(strings.TrimSuffix(entry.Hostname, "."))
			if len(validation.IsDNS1123Subdomain(host)) == 0 {
				return host, true, nil
			}
		}
		if entry.IP != "" {
			if ip := net.ParseIP(entry.IP); ip != nil {
				return ip.String(), true, nil
			}
		}
	}
	return "", false, nil
}

// TCPProxyPortFree checks whether the public port is unused by the LoadBalancer Service.
func (c *Client) TCPProxyPortFree(ctx context.Context, namespace string, port int) (bool, error) {
	if port < 1024 || port > 65535 {
		return false, errors.New("TCP proxy port must be 1024..65535")
	}
	service, err := c.getTCPProxyService(ctx, namespace)
	if err != nil {
		return false, err
	}
	for _, servicePort := range service.Spec.Ports {
		if int(servicePort.Port) == port {
			return false, nil
		}
	}
	return true, nil
}

func (c *Client) TCPProxyBootstrapPort(ctx context.Context, namespace string) (int, error) {
	service, err := c.getTCPProxyService(ctx, namespace)
	if err != nil {
		return 0, err
	}
	for _, port := range service.Spec.Ports {
		if port.Name == "tcp-bootstrap" && port.Protocol == corev1.ProtocolTCP && port.TargetPort.Type == intstr.Int && port.TargetPort.IntVal == port.Port {
			return int(port.Port), nil
		}
	}
	return 0, errors.New("Kubernetes TCP proxy Service must expose tcp-bootstrap to the same controller port")
}

// ValidateTCPProxyTarget confirms the backend is the stable private Service for this instance.
func (c *Client) ValidateTCPProxyTarget(ctx context.Context, namespace string, route TCPProxyRoute) error {
	return c.checkTCPProxyTarget(ctx, namespace, route, false)
}

func (c *Client) checkTCPProxyTarget(ctx context.Context, namespace string, route TCPProxyRoute, allowMissing bool) error {
	if len(validation.IsDNS1123Label(namespace)) > 0 {
		return fmt.Errorf("invalid Kubernetes namespace %q", namespace)
	}
	service, err := c.core.CoreV1().Services(namespace).Get(ctx, PrivateServiceName(route.InstanceID), metav1.GetOptions{})
	if apierrors.IsNotFound(err) && allowMissing {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read Aven private Service: %w", err)
	}
	if service.Labels[ManagedByLabel] != managedByAven ||
		service.Labels[OwnerIDLabel] != privateServiceOwnerID(route.InstanceID) ||
		service.Labels[node.LabelInstance] != route.InstanceID || service.Labels[node.LabelEnv] != route.EnvID {
		return errors.New("TCP proxy backend is not an Aven-owned Service for this instance and environment")
	}
	aliases, err := privateAliases(service.Annotations[privateAliasesAnnotation])
	if err != nil {
		return err
	}
	target := strings.ToLower(strings.TrimSuffix(route.Target, "."))
	if !containsString(aliases, target) {
		return errors.New("TCP proxy target is not an alias of this Aven instance")
	}
	for _, servicePort := range service.Spec.Ports {
		if int(servicePort.Port) == route.ContainerPort {
			return nil
		}
	}
	return fmt.Errorf("TCP proxy backend Service does not expose container port %d", route.ContainerPort)
}

// TCPProxyRoutes reads the persisted desired routes after an agent restart.
func (c *Client) TCPProxyRoutes(ctx context.Context, namespace string) ([]TCPProxyRoute, error) {
	if len(validation.IsDNS1123Label(namespace)) > 0 {
		return nil, fmt.Errorf("invalid Kubernetes namespace %q", namespace)
	}
	configMap, err := c.core.CoreV1().ConfigMaps(namespace).Get(ctx, tcpProxyConfigName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes TCP proxy routes: %w", err)
	}
	if configMap.Labels[ManagedByLabel] != managedByAven || configMap.Labels[OwnerIDLabel] != WorkloadOwnerID(tcpProxyConfigOwner) {
		return nil, errors.New("Kubernetes TCP proxy route ConfigMap is not owned by Aven")
	}
	var routes []TCPProxyRoute
	if err := json.Unmarshal([]byte(configMap.Data[tcpProxyConfigKey]), &routes); err != nil {
		return nil, fmt.Errorf("decode Kubernetes TCP proxy routes: %w", err)
	}
	sort.Slice(routes, func(i, j int) bool { return routes[i].PublicPort < routes[j].PublicPort })
	return routes, nil
}

// ReconcileTCPProxy persists routes and publishes their ports through the chart-managed Service.
func (c *Client) ReconcileTCPProxy(ctx context.Context, namespace string, routes []TCPProxyRoute) error {
	if len(routes) > 60000 {
		return errors.New("too many Kubernetes TCP proxy routes")
	}
	routes = append([]TCPProxyRoute(nil), routes...)
	sort.Slice(routes, func(i, j int) bool { return routes[i].PublicPort < routes[j].PublicPort })
	service, err := c.getTCPProxyService(ctx, namespace)
	if err != nil {
		return err
	}
	oldRoutes, err := c.TCPProxyRoutes(ctx, namespace)
	if err != nil {
		return err
	}
	ports, err := tcpServicePorts(service.Spec.Ports, routes)
	if err != nil {
		return err
	}
	if reflect.DeepEqual(oldRoutes, routes) && reflect.DeepEqual(service.Spec.Ports, ports) {
		return nil
	}
	encoded, err := json.Marshal(routes)
	if err != nil {
		return fmt.Errorf("encode Kubernetes TCP proxy routes: %w", err)
	}
	if err := c.writeTCPProxyRoutes(ctx, namespace, routes, encoded); err != nil {
		return err
	}
	patch, err := json.Marshal(map[string]any{"spec": map[string]any{"ports": ports}})
	if err != nil {
		return err
	}
	_, err = c.core.CoreV1().Services(namespace).Patch(ctx, c.tcpProxyService, types.MergePatchType, patch, metav1.PatchOptions{FieldManager: "aven-tcp-proxy"})
	if err == nil {
		return nil
	}
	rollbackEncoded, _ := json.Marshal(oldRoutes)
	rollbackErr := c.writeTCPProxyRoutes(ctx, namespace, oldRoutes, rollbackEncoded)
	return errors.Join(fmt.Errorf("update Kubernetes TCP LoadBalancer ports: %w", err), rollbackErr)
}

func (c *Client) getTCPProxyService(ctx context.Context, namespace string) (*corev1.Service, error) {
	if c.tcpProxyService == "" {
		return nil, errors.New("Kubernetes TCP proxy Service is not configured")
	}
	if len(validation.IsDNS1123Label(namespace)) > 0 {
		return nil, fmt.Errorf("invalid Kubernetes namespace %q", namespace)
	}
	service, err := c.core.CoreV1().Services(namespace).Get(ctx, c.tcpProxyService, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes TCP proxy Service: %w", err)
	}
	if service.Labels[ManagedByLabel] != managedByAven || service.Labels[OwnerIDLabel] != TCPProxyServiceOwnerID() ||
		service.Labels[tcpProxyLabel] != "true" || service.Spec.Type != corev1.ServiceTypeLoadBalancer {
		return nil, errors.New("Kubernetes TCP proxy Service is not an Aven-owned LoadBalancer")
	}
	if service.Spec.ExternalTrafficPolicy != corev1.ServiceExternalTrafficPolicyLocal {
		return nil, errors.New("Kubernetes TCP proxy Service must use externalTrafficPolicy: Local to preserve client IPs")
	}
	return service, nil
}

func (c *Client) writeTCPProxyRoutes(ctx context.Context, namespace string, routes []TCPProxyRoute, encoded []byte) error {
	if len(routes) == 0 {
		ref := ObjectRef{APIVersion: "v1", Kind: "ConfigMap", Namespace: namespace, Name: tcpProxyConfigName}
		if err := c.Delete(ctx, ref, WorkloadOwnerID(tcpProxyConfigOwner), namespace, false); err != nil {
			return err
		}
		return nil
	}
	configMap := &corev1.ConfigMap{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{Name: tcpProxyConfigName, Namespace: namespace, Labels: map[string]string{tcpProxyLabel: "true"}},
		Data:       map[string]string{tcpProxyConfigKey: string(encoded)},
	}
	object, err := toUnstructured(configMap)
	if err != nil {
		return err
	}
	if _, err := c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: WorkloadOwnerID(tcpProxyConfigOwner), FieldManager: "aven-tcp-proxy"}); err != nil {
		return fmt.Errorf("save Kubernetes TCP proxy routes: %w", err)
	}
	return nil
}

func tcpServicePorts(existing []corev1.ServicePort, routes []TCPProxyRoute) ([]corev1.ServicePort, error) {
	var bootstrap *corev1.ServicePort
	byName := make(map[string]corev1.ServicePort, len(existing))
	for i := range existing {
		byName[existing[i].Name] = existing[i]
		if existing[i].Name == "tcp-bootstrap" {
			entry := existing[i].DeepCopy()
			bootstrap = entry
		}
	}
	if bootstrap == nil || bootstrap.Port < 1024 || bootstrap.Protocol != corev1.ProtocolTCP {
		return nil, errors.New("Kubernetes TCP proxy Service must retain its tcp-bootstrap TCP port")
	}
	ports := make([]corev1.ServicePort, 0, len(routes)+1)
	ports = append(ports, *bootstrap)
	seenPorts := map[int]bool{int(bootstrap.Port): true}
	seenInstances := make(map[string]bool, len(routes))
	for _, route := range routes {
		if route.InstanceID == "" || route.EnvID == "" || route.ProjectID == "" || route.Target == "" || route.PublicPort < 1024 || route.PublicPort > 65535 || route.ContainerPort < 1 || route.ContainerPort > 65535 {
			return nil, errors.New("invalid Kubernetes TCP proxy route")
		}
		if seenInstances[route.InstanceID] || seenPorts[route.PublicPort] {
			return nil, errors.New("duplicate Kubernetes TCP proxy instance or public port")
		}
		seenInstances[route.InstanceID] = true
		seenPorts[route.PublicPort] = true
		servicePort := corev1.ServicePort{
			Name: fmt.Sprintf("tcp-%d", route.PublicPort), Port: int32(route.PublicPort),
			TargetPort: intstr.FromInt(route.PublicPort), Protocol: corev1.ProtocolTCP,
		}
		if old, ok := byName[servicePort.Name]; ok && old.Port == servicePort.Port {
			servicePort.NodePort = old.NodePort
			servicePort.AppProtocol = old.AppProtocol
		}
		ports = append(ports, servicePort)
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
	return ports, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
