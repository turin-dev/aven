package kubernetes

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/turin-dev/aven/internal/compat"
	"github.com/turin-dev/aven/internal/node"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

// PrivateDNSRecord maps an Aven private name to the ClusterIP of its stable Service.
type PrivateDNSRecord struct {
	Aliases   []string
	Addresses []net.IP
}

// PrivateServiceName returns the stable per-instance Service name used by the Aven DNS resolver.
func PrivateServiceName(instanceID string) string { return hashedName("aven-priv-", instanceID) }

// SetPrivateDNSServiceName enables the cluster-local resolver for Aven-managed Pods.
func (c *Client) SetPrivateDNSServiceName(name string) error {
	name = strings.TrimSpace(name)
	if name != "" && len(validation.IsDNS1123Label(name)) > 0 {
		return fmt.Errorf("invalid Aven DNS Service name %q", name)
	}
	c.privateDNSService = name
	return nil
}

// ResolverSettings reads nameservers and search domains from a resolv.conf file.
func ResolverSettings(path string) (nameservers, searches []string) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	seenNameservers, seenSearches := map[string]bool{}, map[string]bool{}
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		switch fields[0] {
		case "nameserver":
			ip := net.ParseIP(fields[1])
			if ip != nil && !seenNameservers[ip.String()] {
				seenNameservers[ip.String()] = true
				nameservers = append(nameservers, ip.String())
			}
		case "search", "domain":
			for _, suffix := range fields[1:] {
				suffix = strings.ToLower(strings.TrimSuffix(suffix, "."))
				if len(validation.IsDNS1123Subdomain(suffix)) == 0 && !seenSearches[suffix] {
					seenSearches[suffix] = true
					searches = append(searches, suffix)
				}
			}
		}
	}
	return nameservers, searches
}

func (c *Client) workloadDNSConfig(ctx context.Context, namespace string, aliases []string) (*corev1.PodDNSConfig, error) {
	if c.privateDNSService == "" {
		return nil, nil
	}
	service, err := c.core.CoreV1().Services(namespace).Get(ctx, c.privateDNSService, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read Aven DNS Service %q: %w", c.privateDNSService, err)
	}
	if service.Spec.Type != corev1.ServiceTypeClusterIP {
		return nil, fmt.Errorf("Aven DNS Service %q must use ClusterIP", c.privateDNSService)
	}
	clusterIPs := service.Spec.ClusterIPs
	if len(clusterIPs) == 0 && service.Spec.ClusterIP != "" {
		clusterIPs = []string{service.Spec.ClusterIP}
	}
	var nameservers []string
	for _, value := range clusterIPs {
		if ip := net.ParseIP(value); ip != nil {
			nameservers = append(nameservers, ip.String())
		}
	}
	if len(nameservers) == 0 {
		return nil, fmt.Errorf("Aven DNS Service %q has no ClusterIP", c.privateDNSService)
	}
	if len(nameservers) > 3 {
		nameservers = nameservers[:3]
	}
	_, clusterSearches := ResolverSettings("/etc/resolv.conf")
	searches := uniqueSearchDomains(append(privateDNSSearchDomains(aliases), clusterSearches...))
	if len(searches) > 32 {
		searches = searches[:32]
	}
	ndots := strconv.Itoa(5)
	return &corev1.PodDNSConfig{
		Nameservers: nameservers,
		Searches:    searches,
		Options:     []corev1.PodDNSConfigOption{{Name: "ndots", Value: &ndots}},
	}, nil
}

func privateDNSSearchDomains(aliases []string) []string {
	if len(aliases) < 2 {
		return nil
	}
	service := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(aliases[0]), "."))
	if len(validation.IsDNS1123Subdomain(service)) > 0 {
		return nil
	}
	seen := map[string]bool{}
	var searches []string
	for _, raw := range aliases[1:] {
		alias := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if !strings.HasPrefix(alias, service+".") {
			continue
		}
		suffix := strings.TrimPrefix(alias, service+".")
		for _, dnsSuffix := range []string{compat.LegacyDNSSuffix, compat.DNSSuffix} {
			marker := "." + dnsSuffix
			if !strings.HasSuffix(suffix, marker) {
				continue
			}
			search := strings.TrimSuffix(suffix, marker) + marker
			if len(validation.IsDNS1123Subdomain(search)) == 0 && !seen[search] {
				seen[search] = true
				searches = append(searches, search)
			}
		}
	}
	return searches
}

func uniqueSearchDomains(searches []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(searches))
	for _, search := range searches {
		search = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(search), "."))
		if len(validation.IsDNS1123Subdomain(search)) == 0 && !seen[search] {
			seen[search] = true
			out = append(out, search)
		}
	}
	return out
}

func privateServiceOwnerID(instanceID string) string {
	return WorkloadOwnerID("private-service:" + instanceID)
}

func privateAliases(raw string) ([]string, error) {
	var aliases []string
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &aliases); err != nil {
			return nil, fmt.Errorf("decode Aven private DNS aliases: %w", err)
		}
	}
	seen := make(map[string]bool, len(aliases))
	out := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		alias = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(alias), "."))
		if len(validation.IsDNS1123Subdomain(alias)) > 0 {
			return nil, fmt.Errorf("invalid Aven private DNS alias %q", alias)
		}
		if !seen[alias] {
			seen[alias] = true
			out = append(out, alias)
		}
	}
	sort.Strings(out)
	return out, nil
}

func mergeAliases(groups ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, group := range groups {
		for _, alias := range group {
			if alias != "" && !seen[alias] {
				seen[alias] = true
				out = append(out, alias)
			}
		}
	}
	sort.Strings(out)
	return out
}

func privateDNSAliases(aliases []string) []string {
	var out []string
	for _, alias := range aliases {
		for _, suffix := range []string{compat.LegacyDNSSuffix, compat.DNSSuffix} {
			marker := "." + suffix
			if !strings.HasSuffix(alias, marker) {
				continue
			}
			host := strings.TrimSuffix(alias, marker)
			if strings.Contains(host, ".") {
				out = append(out, alias)
			}
		}
	}
	return mergeAliases(out)
}

func privateServicePorts(ports []int) []corev1.ServicePort {
	ports = uniqueSortedPorts(ports)
	out := make([]corev1.ServicePort, 0, len(ports))
	for _, port := range ports {
		out = append(out, corev1.ServicePort{Name: fmt.Sprintf("p-%d", port), Port: int32(port), TargetPort: intstr.FromInt(port), Protocol: corev1.ProtocolTCP})
	}
	return out
}

func servicePortNumbers(ports []corev1.ServicePort) []int {
	out := make([]int, 0, len(ports))
	for _, port := range ports {
		out = append(out, int(port.Port))
	}
	return uniqueSortedPorts(out)
}

func (c *Client) applyPrivateService(ctx context.Context, namespace, instanceID, envID string, aliases []string, ports []int) error {
	if len(aliases) == 0 || len(ports) == 0 {
		return nil
	}
	name := PrivateServiceName(instanceID)
	ownerID := privateServiceOwnerID(instanceID)
	aliasJSON, err := json.Marshal(mergeAliases(aliases))
	if err != nil {
		return err
	}
	service := &corev1.Service{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: namespace,
			Labels: map[string]string{
				node.LabelManaged: "true", node.LabelEnv: envID, node.LabelInstance: instanceID,
				node.LabelRole: "private-service", privateServiceLabel: "true",
			},
			Annotations: map[string]string{privateAliasesAnnotation: string(aliasJSON)},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP,
			Selector: map[string]string{
				node.LabelManaged: "true", node.LabelEnv: envID, node.LabelInstance: instanceID, node.LabelRole: node.RoleApp,
			},
			Ports: privateServicePorts(ports),
		},
	}
	object, err := toUnstructured(service)
	if err != nil {
		return err
	}
	_, err = c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: ownerID, FieldManager: "aven-workloads"})
	return err
}

// ReconcilePrivateService removes stale aliases after an old Aven deployment is deleted.
func (c *Client) reconcilePrivateService(ctx context.Context, namespace, instanceID, envID string) error {
	selector := labels.Set{
		ManagedByLabel: managedByAven, node.LabelEnv: envID,
		node.LabelInstance: instanceID, node.LabelRole: node.RoleApp,
	}.AsSelector().String()
	deployments, err := c.core.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return fmt.Errorf("list Aven deployments for private DNS: %w", err)
	}
	var aliases []string
	portNumbers := []int{}
	for i := range deployments.Items {
		deployment := &deployments.Items[i]
		if deployment.DeletionTimestamp != nil || deployment.Labels[OwnerIDLabel] == "" ||
			deployment.Labels[node.LabelEnv] != envID || deployment.Labels[node.LabelInstance] != instanceID ||
			deployment.Labels[node.LabelRole] != node.RoleApp {
			continue
		}
		if deployment.Annotations[workloadNameAnnotation] == "" ||
			deployment.Labels[OwnerIDLabel] != WorkloadOwnerID(deployment.Annotations[workloadNameAnnotation]) {
			continue
		}
		entries, err := privateAliases(deployment.Annotations[privateAliasesAnnotation])
		if err != nil {
			return err
		}
		aliases = append(aliases, entries...)
		for _, container := range deployment.Spec.Template.Spec.Containers {
			for _, port := range container.Ports {
				portNumbers = append(portNumbers, int(port.ContainerPort))
			}
		}
	}
	if len(aliases) == 0 || len(portNumbers) == 0 {
		return c.Delete(ctx, ObjectRef{APIVersion: "v1", Kind: "Service", Namespace: namespace, Name: PrivateServiceName(instanceID)}, privateServiceOwnerID(instanceID), namespace, false)
	}
	return c.applyPrivateService(ctx, namespace, instanceID, envID, mergeAliases(aliases), portNumbers)
}

// ListPrivateDNSRecords returns names owned by Aven workload Services in one namespace.
func (c *Client) ListPrivateDNSRecords(ctx context.Context, namespace string) ([]PrivateDNSRecord, error) {
	if len(validation.IsDNS1123Label(namespace)) > 0 {
		return nil, fmt.Errorf("invalid workload namespace %q", namespace)
	}
	list, err := c.core.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{LabelSelector: privateServiceLabel + "=true"})
	if err != nil {
		return nil, fmt.Errorf("list Aven private DNS Services: %w", err)
	}
	out := make([]PrivateDNSRecord, 0, len(list.Items))
	for i := range list.Items {
		service := &list.Items[i]
		instanceID, envID := service.Labels[node.LabelInstance], service.Labels[node.LabelEnv]
		if service.Labels[ManagedByLabel] != managedByAven ||
			instanceID == "" || envID == "" ||
			service.Name != PrivateServiceName(instanceID) ||
			service.Labels[OwnerIDLabel] != privateServiceOwnerID(instanceID) ||
			service.Labels[node.LabelManaged] != "true" ||
			service.Labels[node.LabelRole] != "private-service" ||
			service.Spec.Type != corev1.ServiceTypeClusterIP {
			continue
		}
		selector := service.Spec.Selector
		if selector[node.LabelManaged] != "true" || selector[node.LabelEnv] != envID ||
			selector[node.LabelInstance] != instanceID || selector[node.LabelRole] != node.RoleApp {
			continue
		}
		allAliases, err := privateAliases(service.Annotations[privateAliasesAnnotation])
		if err != nil {
			continue
		}
		aliases := privateDNSAliases(allAliases)
		if len(aliases) == 0 {
			continue
		}
		var addresses []net.IP
		clusterIPs := service.Spec.ClusterIPs
		if len(clusterIPs) == 0 && service.Spec.ClusterIP != "" {
			clusterIPs = []string{service.Spec.ClusterIP}
		}
		for _, value := range clusterIPs {
			if value == corev1.ClusterIPNone {
				continue
			}
			if ip := net.ParseIP(value); ip != nil {
				addresses = append(addresses, ip)
			}
		}
		if len(addresses) > 0 {
			out = append(out, PrivateDNSRecord{Aliases: aliases, Addresses: addresses})
		}
	}
	return out, nil
}

// deploymentPrivateIdentity returns labels only for the owned Deployment named by this workload.
func (c *Client) deploymentPrivateIdentity(ctx context.Context, namespace, workloadName, ownerID string) (instanceID, envID string, isApp bool) {
	deployment, err := c.core.AppsV1().Deployments(namespace).Get(ctx, WorkloadServiceName(workloadName), metav1.GetOptions{})
	if err != nil || deployment.Labels[ManagedByLabel] != managedByAven || deployment.Labels[OwnerIDLabel] != ownerID ||
		deployment.Annotations[workloadNameAnnotation] != workloadName {
		return "", "", false
	}
	return deployment.Labels[node.LabelInstance], deployment.Labels[node.LabelEnv], deployment.Labels[node.LabelRole] == node.RoleApp
}
