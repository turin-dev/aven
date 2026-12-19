package kubernetes

import (
	"context"
	"fmt"
	"net/netip"

	"github.com/turin-dev/aven/internal/node"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const domainIPv6Role = "domain-ipv6"

func domainIPv6OwnerID(address netip.Addr) string {
	return WorkloadOwnerID("domain-ipv6:" + address.String())
}

// ReconcileDomainIPv6 gives each per-domain IPv6 address its own LoadBalancer Service that requests
// the address and forwards to the Caddy sidecar with the ingress Service's selector and ports. It
// deletes the Services of addresses no longer wanted and reports how many Services the load
// balancer has given their requested address. The load balancer must honor loadBalancerIP for IPv6,
// as MetalLB and kube-vip do.
func (c *Client) ReconcileDomainIPv6(ctx context.Context, namespace, ingressService, loadBalancerClass string, addresses []netip.Addr) (node.IPv6EnsureResult, error) {
	result := node.IPv6EnsureResult{Supported: true, Iface: "LoadBalancer", Desired: len(addresses)}
	ingress, err := c.core.CoreV1().Services(namespace).Get(ctx, ingressService, metav1.GetOptions{})
	if err != nil {
		return result, fmt.Errorf("read the ingress Service %q: %w", ingressService, err)
	}
	singleStack := corev1.IPFamilyPolicySingleStack
	want := map[string]bool{}
	for _, address := range addresses {
		name := hashedName("aven-ipv6-", address.String())
		want[name] = true
		service := &corev1.Service{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace,
				Labels: map[string]string{node.LabelManaged: "true", node.LabelRole: domainIPv6Role}},
			Spec: corev1.ServiceSpec{
				Type: corev1.ServiceTypeLoadBalancer, Selector: ingress.Spec.Selector, Ports: ingress.Spec.Ports,
				IPFamilies: []corev1.IPFamily{corev1.IPv6Protocol}, IPFamilyPolicy: &singleStack,
				LoadBalancerIP: address.String(),
			},
		}
		for i := range service.Spec.Ports {
			service.Spec.Ports[i].NodePort = 0
		}
		if loadBalancerClass != "" {
			service.Spec.LoadBalancerClass = &loadBalancerClass
		}
		object, err := toUnstructured(service)
		if err != nil {
			return result, err
		}
		if _, err := c.Apply(ctx, object, ApplyOptions{Namespace: namespace, OwnerID: domainIPv6OwnerID(address), FieldManager: "aven-ingress"}); err != nil {
			return result, fmt.Errorf("apply the LoadBalancer Service for %s: %w", address, err)
		}
	}
	list, err := c.core.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{LabelSelector: node.LabelRole + "=" + domainIPv6Role})
	if err != nil {
		return result, fmt.Errorf("list per-domain IPv6 Services: %w", err)
	}
	for _, service := range list.Items {
		address, err := netip.ParseAddr(service.Spec.LoadBalancerIP)
		if !want[service.Name] && err == nil {
			if err := c.Delete(ctx, ObjectRef{APIVersion: "v1", Kind: "Service", Namespace: namespace, Name: service.Name}, domainIPv6OwnerID(address), namespace, false); err != nil {
				return result, err
			}
			result.Removed++
			continue
		}
		for _, ingress := range service.Status.LoadBalancer.Ingress {
			if ingress.IP == service.Spec.LoadBalancerIP {
				result.Present++
			}
		}
	}
	return result, nil
}
