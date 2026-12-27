package main

import (
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/netlog"
)

func TestPrivateDNSRecordsWorkloadQueries(t *testing.T) {
	collector := &netlog.Collector{NodeID: "nod_k8s"}
	resolver := &kubernetesPrivateDNS{record: collector.RecordDNS, endpoints: map[string]kubernetes.WorkloadEndpoint{
		"10.244.0.7": {EnvironmentID: "env_a", ServiceID: "svc_web", Replica: "aven-web-1"},
	}}
	request := new(dns.Msg)
	request.SetQuestion("api.example.com.", dns.TypeA)
	response := new(dns.Msg)
	response.SetReply(request)
	response.Answer = []dns.RR{
		&dns.CNAME{Hdr: dns.RR_Header{Name: "api.example.com.", Rrtype: dns.TypeCNAME, Class: dns.ClassINET}, Target: "edge.example.net."},
		&dns.A{Hdr: dns.RR_Header{Name: "edge.example.net.", Rrtype: dns.TypeA, Class: dns.ClassINET}, A: net.ParseIP("203.0.113.9")},
	}
	resolver.recordQuery(&net.UDPAddr{IP: net.ParseIP("10.244.0.7"), Port: 40000}, request, response, "10.96.0.10", time.Now())
	resolver.recordQuery(&net.UDPAddr{IP: net.ParseIP("10.244.0.99"), Port: 40000}, request, response, "10.96.0.10", time.Now())

	past, _, cancel := collector.Subscribe()
	defer cancel()
	var queries []*netlog.DNSQuery
	for _, event := range past {
		if event.Kind == "dns" {
			queries = append(queries, event.DNS)
		}
	}
	if len(queries) != 1 {
		t.Fatalf("recorded %d queries, want only the workload Pod's", len(queries))
	}
	q := queries[0]
	if q.ServiceID != "svc_web" || q.Environment != "env_a" || q.Replica != "aven-web-1" || q.QName != "api.example.com" || q.QType != "A" ||
		q.Zone != "external" || q.RCode != "NOERROR" || q.Status != "ok" || q.Resolver != "10.96.0.10" ||
		len(q.Answers) != 1 || q.Answers[0] != "203.0.113.9" || len(q.CNAMEChain) != 1 || q.CNAMEChain[0] != "edge.example.net" {
		t.Fatalf("recorded query = %+v", q)
	}
}
