package kubernetes

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// IngressAddress is the externally published address of the chart's proxy Service.
type IngressAddress struct {
	IPv4     string
	IPv6     string
	Hostname string
}

// ServiceIngressAddress reads the LoadBalancer address without assuming a provider-specific format.
func (c *Client) ServiceIngressAddress(ctx context.Context, namespace, name string) (IngressAddress, error) {
	if len(validation.IsDNS1123Label(namespace)) > 0 || len(validation.IsDNS1123Label(name)) > 0 {
		return IngressAddress{}, errors.New("invalid Kubernetes proxy Service reference")
	}
	service, err := c.core.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return IngressAddress{}, err
	}
	var address IngressAddress
	for _, entry := range service.Status.LoadBalancer.Ingress {
		if entry.IP != "" {
			ip := net.ParseIP(entry.IP)
			if ip == nil {
				continue
			}
			if v4 := ip.To4(); v4 != nil && address.IPv4 == "" {
				address.IPv4 = v4.String()
			} else if v4 == nil && address.IPv6 == "" {
				address.IPv6 = ip.String()
			}
		}
		if entry.Hostname != "" && address.Hostname == "" {
			hostname := strings.ToLower(strings.TrimSuffix(entry.Hostname, "."))
			if len(validation.IsDNS1123Subdomain(hostname)) == 0 {
				address.Hostname = hostname
			}
		}
	}
	return address, nil
}

// FollowPodLogs follows one container's stdout and reconnects after the stream ends.
func (c *Client) FollowPodLogs(ctx context.Context, namespace, pod, container string, out func(string)) {
	if len(validation.IsDNS1123Label(namespace)) > 0 || len(validation.IsDNS1123Subdomain(pod)) > 0 || len(validation.IsDNS1123Label(container)) > 0 || out == nil {
		return
	}
	for ctx.Err() == nil {
		since := int64(2)
		stream, err := c.core.CoreV1().Pods(namespace).GetLogs(pod, &corev1.PodLogOptions{
			Container: container, Follow: true, SinceSeconds: &since,
		}).Stream(ctx)
		if err == nil {
			scanner := bufio.NewScanner(stream)
			scanner.Buffer(make([]byte, 64*1024), 1<<20)
			for scanner.Scan() {
				out(scanner.Text())
			}
			stream.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}
