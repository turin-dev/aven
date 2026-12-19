package kubernetes

import (
	"bufio"
	"bytes"
	"context"
	"regexp"
	"strconv"
	"strings"
)

var promLabelRe = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)="((?:[^"\\]|\\.)*)"`)

// podDiskReads reads the bytes each Pod's app container has read from disk, from the kubelets'
// cAdvisor metrics through the API server node proxy. The kubelet Summary API has no disk I/O.
// Like podNetworkCounters it needs the chart's opt-in rbac.kubeletStats permission, and a node
// whose kubelet does not answer contributes nothing.
func (c *Client) podDiskReads(ctx context.Context, namespace string, nodeNames []string) map[string]int64 {
	out := map[string]int64{}
	if c.core == nil {
		return out
	}
	for _, nodeName := range nodeNames {
		raw, err := c.core.CoreV1().RESTClient().Get().AbsPath("/api/v1/nodes", nodeName, "proxy", "metrics", "cadvisor").DoRaw(ctx)
		if err != nil {
			continue
		}
		for pod, bytes := range appDiskReads(raw, namespace) {
			out[pod] += bytes
		}
	}
	return out
}

// appDiskReads sums container_fs_reads_bytes_total of "app" containers in namespace, per Pod,
// from cAdvisor's Prometheus text output.
func appDiskReads(metrics []byte, namespace string) map[string]int64 {
	out := map[string]int64{}
	scanner := bufio.NewScanner(bytes.NewReader(metrics))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		rest, ok := strings.CutPrefix(line, "container_fs_reads_bytes_total{")
		if !ok {
			continue
		}
		labelText, valueText, ok := strings.Cut(rest, "} ")
		if !ok {
			continue
		}
		labels := map[string]string{}
		for _, match := range promLabelRe.FindAllStringSubmatch(labelText, -1) {
			labels[match[1]] = match[2]
		}
		if labels["namespace"] != namespace || labels["container"] != "app" || labels["pod"] == "" {
			continue
		}
		value, err := strconv.ParseFloat(strings.Fields(valueText)[0], 64)
		if err == nil && value > 0 {
			out[labels["pod"]] += int64(value)
		}
	}
	return out
}
