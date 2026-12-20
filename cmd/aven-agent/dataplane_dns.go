package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"sync"

	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/netlog"
)

// dnsQueryLine is a DNS query a DNS Pod writes to its log for the controller's network logs.
type dnsQueryLine struct {
	Query *netlog.DNSQuery `json:"aven_dns_query"`
}

// runDNSDataPlane serves the cluster's private DNS. It reads the records from the cluster's
// Services and Pods, and writes each query of an Aven workload to stdout, where the controller
// follows it into the network logs.
func runDNSDataPlane(ctx context.Context, kube *kubernetes.Client, namespace string, state *dataPlaneState, log *slog.Logger) error {
	var mu sync.Mutex
	encoder := json.NewEncoder(os.Stdout)
	record := func(q netlog.DNSQuery) {
		mu.Lock()
		defer mu.Unlock()
		_ = encoder.Encode(dnsQueryLine{Query: &q})
	}
	runKubernetesPrivateDNS(ctx, kube, namespace, record, state.setReady, log)
	return nil
}

// followKubernetesDNSLogs records the queries the cluster's DNS Pods log into the network logs.
func followKubernetesDNSLogs(ctx context.Context, kube *kubernetes.Client, namespace, release string, collector *netlog.Collector) {
	kube.FollowDataPlaneLogs(ctx, namespace, release, kubernetes.DataPlaneDNS, "dns", func(line string) {
		var entry dnsQueryLine
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Query != nil {
			collector.RecordDNS(*entry.Query)
		}
	})
}
