package kubernetes

import (
	"context"
	"fmt"

	"github.com/turin-dev/aven/internal/node"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// WorkloadEndpoint identifies the Aven workload behind a Pod address.
type WorkloadEndpoint struct {
	EnvironmentID string
	ServiceID     string
	Replica       string
	InstanceID    string
}

// WorkloadEndpoints maps the Pod IPs of Aven workloads in namespace to the workload they belong to,
// so DNS queries from those Pods can be attributed to a service.
func (c *Client) WorkloadEndpoints(ctx context.Context, namespace string) (map[string]WorkloadEndpoint, error) {
	if len(validation.IsDNS1123Label(namespace)) > 0 {
		return nil, fmt.Errorf("invalid workload namespace %q", namespace)
	}
	pods, err := c.core.CoreV1().Pods(c.listScope(namespace)).List(ctx, metav1.ListOptions{LabelSelector: workloadLabel})
	if err != nil {
		return nil, fmt.Errorf("list Aven workload Pods: %w", err)
	}
	out := make(map[string]WorkloadEndpoint, len(pods.Items))
	for i := range pods.Items {
		pod := &pods.Items[i]
		endpoint := WorkloadEndpoint{EnvironmentID: pod.Labels[node.LabelEnv], ServiceID: pod.Labels[node.LabelService],
			Replica: pod.Annotations[workloadNameAnnotation], InstanceID: pod.Labels[node.LabelInstance]}
		if endpoint.EnvironmentID == "" || endpoint.ServiceID == "" {
			continue
		}
		for _, ip := range pod.Status.PodIPs {
			out[ip.IP] = endpoint
		}
	}
	return out, nil
}

// ServiceAddresses maps the ClusterIPs of Aven Services to the service they lead to, given the
// workload Pods from WorkloadEndpoints. Pods reach other services through these addresses.
func (c *Client) ServiceAddresses(ctx context.Context, namespace string, pods map[string]WorkloadEndpoint) (map[string]WorkloadEndpoint, error) {
	byInstance := map[string]WorkloadEndpoint{}
	for _, endpoint := range pods {
		byInstance[endpoint.InstanceID] = WorkloadEndpoint{EnvironmentID: endpoint.EnvironmentID, ServiceID: endpoint.ServiceID, InstanceID: endpoint.InstanceID}
	}
	services, err := c.core.CoreV1().Services(c.listScope(namespace)).List(ctx, metav1.ListOptions{LabelSelector: node.LabelManaged + "=true"})
	if err != nil {
		return nil, fmt.Errorf("list Aven Services: %w", err)
	}
	out := map[string]WorkloadEndpoint{}
	for i := range services.Items {
		service := &services.Items[i]
		endpoint, ok := byInstance[service.Labels[node.LabelInstance]]
		if !ok {
			continue
		}
		for _, ip := range service.Spec.ClusterIPs {
			out[ip] = endpoint
		}
	}
	return out, nil
}
