package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/turin-dev/aven/internal/node"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	ipv6EgressPolicyName  = "aven-egress6"
	ipv6EgressPolicyLabel = "aven.dev/ipv6-egress-policy"
)

// SetNetworkPolicyEgressEnforced records the operator's confirmation that the
// cluster CNI enforces NetworkPolicy and no broader policy overrides this allowlist.
func (c *Client) SetNetworkPolicyEgressEnforced(enabled bool) {
	c.networkPolicyEgress = enabled
}

// EgressStatus reports whether Aven can install IPv6 egress policies. Kubernetes
// does not expose a reliable API for probing Pod IPv6 reachability, so IPv6 stays unknown.
func (c *Client) EgressStatus(namespace, envID string) *node.EgressStatus {
	status := &node.EgressStatus{
		Enforce: c.networkPolicyEgress && c.privateDNSService != "",
		IPv6:    nil,
		Reason:  "Kubernetes does not expose Pod IPv6 reachability through its API",
	}
	if !status.Enforce {
		status.EnforceReason = "enable networkPolicy.confirmEgressEnforcement after verifying CNI policy enforcement"
		if c.networkPolicyEgress && c.privateDNSService == "" {
			status.EnforceReason = "configure the Aven private DNS Service before enabling IPv6 egress enforcement"
		}
	}
	if len(validation.IsDNS1123Label(namespace)) > 0 {
		status.Enforce = false
		status.EnforceReason = fmt.Sprintf("invalid Kubernetes namespace %q", namespace)
	}
	if !node.ValidEgressEnvID(envID) {
		status.IPv6 = nil
		status.Reason = fmt.Sprintf("environment %q is not allowed", envID)
	}
	return status
}

// EgressEnsure reconciles one namespace-scoped NetworkPolicy for all instances
// whose outbound_ipv6 setting is disabled.
func (c *Client) EgressEnsure(ctx context.Context, namespace string, blocked []string) (*node.EgressEnsureResult, error) {
	if c.projects == nil {
		return c.egressEnsureIn(ctx, namespace, blocked)
	}
	// Each project namespace gets the policy; it selects the blocked instances' Pods by label.
	var result *node.EgressEnsureResult
	for _, target := range append(c.projectNamespaceNames(ctx), namespace) {
		var err error
		if result, err = c.egressEnsureIn(ctx, target, blocked); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (c *Client) egressEnsureIn(ctx context.Context, namespace string, blocked []string) (*node.EgressEnsureResult, error) {
	if len(validation.IsDNS1123Label(namespace)) > 0 {
		return nil, fmt.Errorf("invalid workload namespace %q", namespace)
	}
	if len(blocked) > node.MaxEgressBlocked {
		return nil, fmt.Errorf("too many IPv6 egress blocked instances: %d", len(blocked))
	}
	for _, instanceID := range blocked {
		if strings.TrimSpace(instanceID) == "" {
			return nil, errors.New("IPv6 egress blocked instance ID is empty")
		}
	}
	blocked = uniqueInstanceIDs(blocked)
	for _, instanceID := range blocked {
		if !node.ValidEgressInstanceID(instanceID) {
			return nil, fmt.Errorf("instance %q is not allowed in IPv6 egress policy", instanceID)
		}
	}

	ownerID := WorkloadOwnerID("network-policy-ipv6-egress")
	ref := ObjectRef{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy", Namespace: namespace, Name: ipv6EgressPolicyName}
	if !c.networkPolicyEgress || len(blocked) == 0 {
		if err := c.Delete(ctx, ref, ownerID, namespace, false); err != nil {
			return nil, err
		}
		if !c.networkPolicyEgress && len(blocked) > 0 {
			return nil, node.ErrEgressUnsupported
		}
		result := &node.EgressEnsureResult{Supported: c.networkPolicyEgress && c.privateDNSService != ""}
		if !c.networkPolicyEgress {
			result.Reason = "network policy enforcement was not confirmed by the cluster operator"
		} else if c.privateDNSService == "" {
			result.Reason = "Aven private DNS Service is not configured"
		}
		return result, nil
	}

	dnsPeers, err := c.privateDNSPeers(ctx, c.dnsNamespace(namespace))
	if err != nil {
		return nil, err
	}
	servicePeers, err := c.avenServicePeers(ctx, c.listScope(namespace))
	if err != nil {
		return nil, err
	}
	instances := append([]string(nil), blocked...)
	sort.Strings(instances)
	udp, tcp := corev1.ProtocolUDP, corev1.ProtocolTCP
	dnsPort := intstr.FromInt(53)
	egressRules := []networkingv1.NetworkPolicyEgressRule{
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}},
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: node.EgressAllowedDst}}}},
	}
	if len(servicePeers) > 0 {
		egressRules = append(egressRules, networkingv1.NetworkPolicyEgressRule{To: servicePeers})
	}
	egressRules = append(egressRules, networkingv1.NetworkPolicyEgressRule{To: dnsPeers, Ports: []networkingv1.NetworkPolicyPort{
		{Protocol: &udp, Port: &dnsPort},
		{Protocol: &tcp, Port: &dnsPort},
	}})
	policy := &networkingv1.NetworkPolicy{
		TypeMeta: metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy"},
		ObjectMeta: metav1.ObjectMeta{
			Name: ipv6EgressPolicyName, Namespace: namespace,
			Labels: map[string]string{node.LabelManaged: "true", ipv6EgressPolicyLabel: "true"},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{
				MatchLabels: map[string]string{node.LabelManaged: "true"},
				MatchExpressions: []metav1.LabelSelectorRequirement{{
					Key: node.LabelInstance, Operator: metav1.LabelSelectorOpIn, Values: instances,
				}},
			},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress:      egressRules,
		},
	}
	object, err := toUnstructured(policy)
	if err != nil {
		return nil, err
	}
	if _, err := c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: ownerID, FieldManager: "aven-egress"}); err != nil {
		return nil, fmt.Errorf("apply Kubernetes IPv6 egress policy: %w", err)
	}
	return &node.EgressEnsureResult{Supported: true, Rules: 1}, nil
}

func (c *Client) avenServicePeers(ctx context.Context, namespace string) ([]networkingv1.NetworkPolicyPeer, error) {
	list, err := c.core.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{LabelSelector: node.LabelManaged + "=true"})
	if err != nil {
		return nil, fmt.Errorf("list Aven Services for IPv6 egress policy: %w", err)
	}
	var peers []networkingv1.NetworkPolicyPeer
	for i := range list.Items {
		service := &list.Items[i]
		if service.Spec.Type != corev1.ServiceTypeClusterIP || !node.ValidEgressInstanceID(service.Labels[node.LabelInstance]) {
			continue
		}
		clusterIPs := service.Spec.ClusterIPs
		if len(clusterIPs) == 0 && service.Spec.ClusterIP != "" {
			clusterIPs = []string{service.Spec.ClusterIP}
		}
		peers = append(peers, serviceClusterIPPeers(clusterIPs)...)
	}
	return uniqueNetworkPolicyPeers(peers), nil
}

func (c *Client) privateDNSPeers(ctx context.Context, namespace string) ([]networkingv1.NetworkPolicyPeer, error) {
	if c.privateDNSService == "" {
		return nil, errors.New("IPv6 egress enforcement requires the Aven private DNS Service")
	}
	service, err := c.core.CoreV1().Services(namespace).Get(ctx, c.privateDNSService, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read Aven private DNS Service for IPv6 egress policy: %w", err)
	}
	if service.Spec.Type != corev1.ServiceTypeClusterIP {
		return nil, errors.New("Aven private DNS Service must use ClusterIP for IPv6 egress enforcement")
	}
	clusterIPs := service.Spec.ClusterIPs
	if len(clusterIPs) == 0 && service.Spec.ClusterIP != "" {
		clusterIPs = []string{service.Spec.ClusterIP}
	}
	peers := serviceClusterIPPeers(clusterIPs)
	if len(peers) == 0 {
		return nil, errors.New("Aven private DNS Service has no usable ClusterIP")
	}
	return peers, nil
}

func serviceClusterIPPeers(clusterIPs []string) []networkingv1.NetworkPolicyPeer {
	peers := make([]networkingv1.NetworkPolicyPeer, 0, len(clusterIPs))
	for _, value := range clusterIPs {
		if value == corev1.ClusterIPNone {
			continue
		}
		ip := net.ParseIP(value)
		if ip == nil {
			continue
		}
		bits := 128
		if ip.To4() != nil {
			bits = 32
		}
		peers = append(peers, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: fmt.Sprintf("%s/%d", ip.String(), bits)}})
	}
	return uniqueNetworkPolicyPeers(peers)
}

func uniqueNetworkPolicyPeers(peers []networkingv1.NetworkPolicyPeer) []networkingv1.NetworkPolicyPeer {
	seen := make(map[string]bool, len(peers))
	out := make([]networkingv1.NetworkPolicyPeer, 0, len(peers))
	for _, peer := range peers {
		if peer.IPBlock == nil || peer.IPBlock.CIDR == "" || seen[peer.IPBlock.CIDR] {
			continue
		}
		seen[peer.IPBlock.CIDR] = true
		out = append(out, peer)
	}
	return out
}

func uniqueInstanceIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
