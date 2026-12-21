package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/netlog"
	"github.com/turin-dev/aven/internal/platform"
)

// defaultFlowInterfaces matches the host side of Pod interfaces of common CNIs.
const defaultFlowInterfaces = "^(veth|cali|lxc|eni|gke|azv|vnet|tap)"

// flowLine is a connection a flow Pod writes to its log for the controller's network logs.
type flowLine struct {
	Flow *netlog.Flow `json:"aven_flow"`
}

// runFlowsDataPlane records the connections of the Aven workload Pods on this Pod's node and
// writes them to stdout, where the controller follows them into the network logs.
func runFlowsDataPlane(ctx context.Context, kube *kubernetes.Client, namespace string, state *dataPlaneState, log *slog.Logger) error {
	nodeName := strings.TrimSpace(platform.Env("K8S_NODE_NAME"))
	if nodeName == "" {
		return errors.New("a flow Pod needs AVEN_K8S_NODE_NAME")
	}
	pattern, err := regexp.Compile(env("K8S_FLOW_INTERFACES", defaultFlowInterfaces))
	if err != nil {
		return fmt.Errorf("AVEN_K8S_FLOW_INTERFACES: %w", err)
	}
	var mu sync.Mutex
	encoder := json.NewEncoder(os.Stdout)
	flows := &netlog.PodFlows{
		Interfaces: pattern,
		Log:        log,
		Emit: func(e netlog.Event) {
			if e.Flow == nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			_ = encoder.Encode(flowLine{Flow: e.Flow})
		},
		Endpoints: func(ctx context.Context) (map[netip.Addr]netlog.Endpoint, map[netip.Addr]bool, error) {
			workloads, err := kube.WorkloadEndpoints(ctx, namespace)
			if err != nil {
				return nil, nil, err
			}
			local, err := kube.NodePodAddresses(ctx, nodeName)
			if err != nil {
				return nil, nil, err
			}
			services, err := kube.ServiceAddresses(ctx, namespace, workloads)
			if err != nil {
				return nil, nil, err
			}
			endpoints := make(map[netip.Addr]netlog.Endpoint, len(workloads)+len(services))
			for ip, w := range services {
				if addr, err := netip.ParseAddr(ip); err == nil {
					endpoints[addr] = netlog.Endpoint{Kind: "service", ServiceID: w.ServiceID, EnvironmentID: w.EnvironmentID}
				}
			}
			for ip, w := range workloads {
				if addr, err := netip.ParseAddr(ip); err == nil {
					endpoints[addr] = netlog.Endpoint{Kind: "service", ServiceID: w.ServiceID, Replica: w.Replica, EnvironmentID: w.EnvironmentID}
				}
			}
			return endpoints, local, nil
		},
	}
	flows.Run(ctx, state.setReady)
	return nil
}

// followKubernetesFlowLogs records the connections the cluster's flow Pods log into the network logs.
func followKubernetesFlowLogs(ctx context.Context, kube *kubernetes.Client, namespace, release string, collector *netlog.Collector) {
	kube.FollowDataPlaneLogs(ctx, namespace, release, kubernetes.DataPlaneFlows, "flows", func(line string) {
		var entry flowLine
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Flow != nil {
			collector.RecordFlow(*entry.Flow)
		}
	})
}
