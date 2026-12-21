package main

import (
	"context"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/netlog"
)

type kubernetesPrivateDNS struct {
	client    *kubernetes.Client
	namespace string
	upstreams []string
	searches  []string
	log       *slog.Logger
	mu        sync.RWMutex
	// records holds the addresses of each private name with the environment they belong to.
	// Environment names repeat across projects, so a workload only gets its own environment's.
	records          map[string][]privateAddress
	lastRefreshError string
	// record receives the DNS queries of Aven workload Pods, attributed through endpoints.
	record    func(netlog.DNSQuery)
	endpoints map[string]kubernetes.WorkloadEndpoint
}

// runKubernetesPrivateDNS serves the private DNS until ctx ends. It calls ready once it has read
// the records, and record with each query of an Aven workload.
func runKubernetesPrivateDNS(ctx context.Context, client *kubernetes.Client, namespace string, record func(netlog.DNSQuery), ready func(), log *slog.Logger) {
	upstreams, searches := kubernetes.ResolverSettings("/etc/resolv.conf")
	resolver := &kubernetesPrivateDNS{
		client: client, namespace: namespace, upstreams: upstreams, searches: searches,
		log: log, records: map[string][]privateAddress{}, record: record,
	}
	if err := resolver.refresh(ctx); err != nil {
		log.Warn("initial Kubernetes private DNS refresh failed", "err", err)
	} else {
		ready()
	}

	servers := []*dns.Server{
		{Addr: ":5353", Net: "udp", Handler: resolver, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second},
		{Addr: ":5353", Net: "tcp", Handler: resolver, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second},
	}
	for _, server := range servers {
		server := server
		go func() {
			if err := server.ListenAndServe(); err != nil && ctx.Err() == nil {
				log.Error("Kubernetes private DNS listener stopped", "network", server.Net, "err", err)
			}
		}()
	}
	log.Info("Kubernetes private DNS listening", "address", ":5353", "upstreams", len(upstreams), "search_domains", searches)

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			for _, server := range servers {
				_ = server.Shutdown()
			}
			return
		case <-ticker.C:
			if err := resolver.refresh(ctx); err != nil {
				resolver.warnRefresh(err)
			} else {
				ready()
			}
		}
	}
}

func (r *kubernetesPrivateDNS) refresh(ctx context.Context) error {
	list, err := r.client.ListPrivateDNSRecords(ctx, r.namespace)
	if err != nil {
		return err
	}
	// Services on other nodes that the mesh gateway imports resolve to their import Service.
	meshRecords, err := r.client.ListMeshImportRecords(ctx, r.namespace)
	if err != nil {
		return err
	}
	list = append(list, meshRecords...)
	endpoints, err := r.client.WorkloadEndpoints(ctx, r.namespace)
	if err != nil {
		return err
	}
	next := make(map[string][]privateAddress, len(list)*4)
	for _, record := range list {
		for _, alias := range record.Aliases {
			key := dns.CanonicalName(alias)
			for _, ip := range record.Addresses {
				entry := privateAddress{ip: append(net.IP(nil), ip...), env: record.EnvID}
				if !slices.ContainsFunc(next[key], entry.equal) {
					next[key] = append(next[key], entry)
				}
			}
		}
	}
	r.mu.Lock()
	r.records = next
	r.endpoints = endpoints
	r.lastRefreshError = ""
	r.mu.Unlock()
	return nil
}

func (r *kubernetesPrivateDNS) warnRefresh(err error) {
	r.mu.Lock()
	message := err.Error()
	shouldLog := message != r.lastRefreshError
	r.lastRefreshError = message
	r.mu.Unlock()
	if shouldLog {
		r.log.Warn("refresh Kubernetes private DNS records", "err", err)
	}
}

type privateAddress struct {
	ip  net.IP
	env string
}

func (a privateAddress) equal(b privateAddress) bool { return a.env == b.env && a.ip.Equal(b.ip) }

func (r *kubernetesPrivateDNS) ServeDNS(w dns.ResponseWriter, request *dns.Msg) {
	start := time.Now()
	response, resolver := r.answer(request, w.LocalAddr(), w.RemoteAddr())
	_ = w.WriteMsg(response)
	r.recordQuery(w.RemoteAddr(), request, response, resolver, start)
}

// answer resolves a query and names the resolver that answered: this server for Aven private
// names and errors, or the cluster DNS upstream it forwarded to.
func (r *kubernetesPrivateDNS) answer(request *dns.Msg, local, remote net.Addr) (*dns.Msg, string) {
	self, _, _ := net.SplitHostPort(local.String())
	if len(request.Question) == 0 {
		response := new(dns.Msg)
		response.SetRcode(request, dns.RcodeFormatError)
		return response, self
	}
	question := request.Question[0]
	name := dns.CanonicalName(question.Name)
	if strings.Contains(name, ".svc.") {
		// Preserve native Kubernetes Service DNS when it exists. If CoreDNS has no
		// such record, a search-expanded Aven alias can still resolve below.
		if response, upstream := r.forward(request); response != nil && response.Rcode != dns.RcodeNameError && (len(response.Answer) > 0 || response.Rcode == dns.RcodeSuccess) {
			return response, upstream
		}
	}
	source, _, _ := net.SplitHostPort(remote.String())
	addresses, found := r.privateAddresses(name, source)
	if found {
		response := new(dns.Msg)
		response.SetReply(request)
		response.Authoritative = true
		for _, ip := range addresses {
			switch question.Qtype {
			case dns.TypeA:
				if ipv4 := ip.To4(); ipv4 != nil {
					response.Answer = append(response.Answer, &dns.A{Hdr: dns.RR_Header{Name: question.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 5}, A: ipv4})
				}
			case dns.TypeAAAA:
				if ip.To4() == nil {
					response.Answer = append(response.Answer, &dns.AAAA{Hdr: dns.RR_Header{Name: question.Name, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: 5}, AAAA: ip})
				}
			}
		}
		return response, self
	}
	if response, upstream := r.forward(request); response != nil {
		return response, upstream
	}
	response := new(dns.Msg)
	response.SetRcode(request, dns.RcodeServerFailure)
	return response, self
}

// recordQuery adds a DNS query from an Aven workload Pod to the network logs. Queries from other
// Pods are not recorded.
func (r *kubernetesPrivateDNS) recordQuery(remote net.Addr, request, response *dns.Msg, resolver string, start time.Time) {
	if r.record == nil || len(request.Question) == 0 {
		return
	}
	source, _, err := net.SplitHostPort(remote.String())
	if err != nil {
		return
	}
	r.mu.RLock()
	endpoint, ok := r.endpoints[source]
	r.mu.RUnlock()
	if !ok {
		return
	}
	question := request.Question[0]
	status := "ok"
	if response.Rcode != dns.RcodeSuccess {
		status = "failed"
	}
	answers := []string{}
	var cnames []string
	for _, record := range response.Answer {
		switch value := record.(type) {
		case *dns.A:
			answers = append(answers, value.A.String())
		case *dns.AAAA:
			answers = append(answers, value.AAAA.String())
		case *dns.CNAME:
			cnames = append(cnames, strings.TrimSuffix(value.Target, "."))
		}
	}
	r.record(netlog.DNSQuery{
		T: start.UTC(), Environment: endpoint.EnvironmentID, ServiceID: endpoint.ServiceID, Replica: endpoint.Replica,
		QName: strings.TrimSuffix(question.Name, "."), QType: netlog.QTypeName(question.Qtype), Zone: netlog.Zone(question.Name),
		RCode: dns.RcodeToString[response.Rcode], Status: status, Answers: answers, CNAMEChain: cnames,
		Resolver: resolver, SrcAddr: source, DurationMS: float64(time.Since(start).Microseconds()) / 1000,
	})
}

// privateAddresses returns the addresses of a private name for the Pod at source: those of its
// environment, or all of them for a source that is not an Aven workload.
func (r *kubernetesPrivateDNS) privateAddresses(name, source string) ([]net.IP, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	endpoint, workload := r.endpoints[source]
	var addresses []net.IP
	for _, entry := range r.records[dns.CanonicalName(name)] {
		if !workload || entry.env == endpoint.EnvironmentID {
			addresses = append(addresses, entry.ip)
		}
	}
	return addresses, len(addresses) > 0
}

func (r *kubernetesPrivateDNS) forward(request *dns.Msg) (*dns.Msg, string) {
	for _, upstream := range r.upstreams {
		address := net.JoinHostPort(strings.Trim(upstream, "[]"), "53")
		client := &dns.Client{Net: "udp", Timeout: 2 * time.Second}
		response, _, err := client.Exchange(request.Copy(), address)
		if err != nil {
			continue
		}
		if response.Truncated {
			client.Net = "tcp"
			response, _, err = client.Exchange(request.Copy(), address)
			if err != nil {
				continue
			}
		}
		return response, strings.Trim(upstream, "[]")
	}
	return nil, ""
}
