package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/turin-dev/aven/internal/node"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
)

var (
	nodeMetricsGVR  = schema.GroupVersionResource{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "nodes"}
	podMetricsGVR   = schema.GroupVersionResource{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods"}
	clusterNodesGVR = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
)

// ClusterUsage is aggregate live usage from the Kubernetes Metrics API.
type ClusterUsage struct {
	CPUPercent  float64
	MemoryBytes uint64
}

// NodeUsage requires metrics-server (or another metrics.k8s.io provider).
func (c *Client) NodeUsage(ctx context.Context) (ClusterUsage, error) {
	metrics, err := c.api.Resource(nodeMetricsGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ClusterUsage{}, fmt.Errorf("read Kubernetes node metrics (metrics-server is required): %w", err)
	}
	nodes, err := c.api.Resource(clusterNodesGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ClusterUsage{}, fmt.Errorf("read Kubernetes node capacity: %w", err)
	}
	var allocatableMilli, usedMilli int64
	for i := range nodes.Items {
		item := &nodes.Items[i]
		if !readySchedulableNode(item) {
			continue
		}
		allocatable, found, _ := unstructured.NestedMap(item.Object, "status", "allocatable")
		if !found {
			continue
		}
		if raw, ok := allocatable[string(corev1.ResourceCPU)]; ok {
			quantity, err := resource.ParseQuantity(fmt.Sprint(raw))
			if err == nil {
				allocatableMilli += quantity.MilliValue()
			}
		}
	}
	if allocatableMilli <= 0 {
		return ClusterUsage{}, fmt.Errorf("Kubernetes cluster has no Ready schedulable CPU capacity")
	}
	var usedMemory int64
	for i := range metrics.Items {
		usage, found, _ := unstructured.NestedMap(metrics.Items[i].Object, "usage")
		if !found {
			continue
		}
		if raw, ok := usage[string(corev1.ResourceCPU)]; ok {
			quantity, err := resource.ParseQuantity(fmt.Sprint(raw))
			if err == nil {
				usedMilli += quantity.MilliValue()
			}
		}
		if raw, ok := usage["memory"]; ok {
			quantity, err := resource.ParseQuantity(fmt.Sprint(raw))
			if err == nil {
				usedMemory += quantity.Value()
			}
		}
	}
	return ClusterUsage{CPUPercent: float64(usedMilli) * 100 / float64(allocatableMilli), MemoryBytes: uint64(max(usedMemory, 0))}, nil
}

// WorkloadStats reads Aven-owned Pod usage and aggregates replicas under each logical workload name.
func (c *Client) WorkloadStats(ctx context.Context, namespace string, names []string) ([]node.Stats, error) {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return nil, fmt.Errorf("invalid workload namespace %q", namespace)
	}
	if len(names) == 0 {
		return nil, nil
	}
	metrics, err := c.api.Resource(podMetricsGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes Pod metrics (metrics-server is required): %w", err)
	}
	metricsByPod := make(map[string]*unstructured.Unstructured, len(metrics.Items))
	for i := range metrics.Items {
		item := &metrics.Items[i]
		metricsByPod[item.GetName()] = item
	}
	podsByName := make(map[string][]*unstructured.Unstructured, len(names))
	var podNodes []string
	for _, name := range names {
		pods, err := c.workloadPods(ctx, namespace, name)
		if err != nil {
			return nil, err
		}
		podsByName[name] = pods
		for _, pod := range pods {
			if nodeName, _, _ := unstructured.NestedString(pod.Object, "spec", "nodeName"); nodeName != "" && !slices.Contains(podNodes, nodeName) {
				podNodes = append(podNodes, nodeName)
			}
		}
	}
	network := c.podNetworkCounters(ctx, namespace, podNodes)
	diskReads := c.podDiskReads(ctx, namespace, podNodes)
	var out []node.Stats
	for _, name := range names {
		pods := podsByName[name]
		stat := node.Stats{Name: name}
		found := false
		for _, pod := range pods {
			if counters, ok := network[pod.GetName()]; ok {
				stat.Rx += counters.RxBytes
				stat.Tx += counters.TxBytes
			}
			stat.BlockRead += diskReads[pod.GetName()]
			podMetric := metricsByPod[pod.GetName()]
			if podMetric == nil {
				continue
			}
			containers, hasContainers, _ := unstructured.NestedSlice(podMetric.Object, "containers")
			if !hasContainers {
				continue
			}
			for _, raw := range containers {
				container, ok := raw.(map[string]interface{})
				if !ok || container["name"] != "app" {
					continue
				}
				usage, ok, _ := unstructured.NestedMap(container, "usage")
				if !ok {
					continue
				}
				found = true
				if rawCPU, ok := usage[string(corev1.ResourceCPU)]; ok {
					if quantity, err := resource.ParseQuantity(fmt.Sprint(rawCPU)); err == nil {
						stat.CPU += float64(quantity.MilliValue()) / 10
					}
				}
				if rawMemory, ok := usage["memory"]; ok {
					if quantity, err := resource.ParseQuantity(fmt.Sprint(rawMemory)); err == nil {
						stat.Mem += quantity.Value()
					}
				}
			}
			podContainers, hasPodContainers, _ := unstructured.NestedSlice(pod.Object, "spec", "containers")
			if hasPodContainers {
				for _, raw := range podContainers {
					container, ok := raw.(map[string]interface{})
					if !ok || container["name"] != "app" {
						continue
					}
					limits, found, _ := unstructured.NestedMap(container, "resources", "limits")
					if rawLimit, ok := limits[string(corev1.ResourceMemory)]; found && ok {
						if quantity, err := resource.ParseQuantity(fmt.Sprint(rawLimit)); err == nil {
							stat.MemLimit += quantity.Value()
						}
					}
				}
			}
		}
		if found {
			out = append(out, stat)
		}
	}
	return out, nil
}

// podNetworkCounters are cumulative bytes of a Pod's network interfaces since it started.
type podNetworkCounters struct {
	RxBytes int64 `json:"rxBytes"`
	TxBytes int64 `json:"txBytes"`
}

// kubeletSummary is the part of the kubelet Summary API (/stats/summary) Aven reads.
type kubeletSummary struct {
	Pods []struct {
		PodRef struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"podRef"`
		Network *podNetworkCounters `json:"network"`
	} `json:"pods"`
}

// podNetworkCounters reads Pod network counters in a namespace from the kubelets of the given
// nodes through the API server node proxy. The Metrics API has no network data, and the node proxy
// needs the chart's opt-in rbac.kubeletStats permission. Without it, or for a node whose kubelet
// does not answer, the Pods on that node have no network counters.
func (c *Client) podNetworkCounters(ctx context.Context, namespace string, nodeNames []string) map[string]podNetworkCounters {
	out := map[string]podNetworkCounters{}
	if c.core == nil {
		return out
	}
	for _, nodeName := range nodeNames {
		raw, err := c.core.CoreV1().RESTClient().Get().AbsPath("/api/v1/nodes", nodeName, "proxy", "stats", "summary").DoRaw(ctx)
		if err != nil {
			continue
		}
		var summary kubeletSummary
		if err := json.Unmarshal(raw, &summary); err != nil {
			continue
		}
		for _, pod := range summary.Pods {
			if pod.PodRef.Namespace == namespace && pod.Network != nil {
				out[pod.PodRef.Name] = *pod.Network
			}
		}
	}
	return out
}

func readySchedulableNode(item *unstructured.Unstructured) bool {
	if unschedulable, found, _ := unstructured.NestedBool(item.Object, "spec", "unschedulable"); found && unschedulable {
		return false
	}
	conditions, found, _ := unstructured.NestedSlice(item.Object, "status", "conditions")
	if !found {
		return false
	}
	for _, raw := range conditions {
		condition, ok := raw.(map[string]interface{})
		if ok && condition["type"] == "Ready" && condition["status"] == "True" {
			return true
		}
	}
	return false
}
