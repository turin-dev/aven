package main

import (
	"context"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
	"github.com/turin-dev/aven/internal/kubernetes"
)

type kubernetesPrivateDNS struct {
	client           *kubernetes.Client
	namespace        string
	upstreams        []string
	searches         []string
	log              *slog.Logger
	mu               sync.RWMutex
	records          map[string][]net.IP
	lastRefreshError string
}

func runKubernetesPrivateDNS(ctx context.Context, client *kubernetes.Client, namespace string, log *slog.Logger) {
	upstreams, searches := kubernetes.ResolverSettings("/etc/resolv.conf")
	resolver := &kubernetesPrivateDNS{
		client: client, namespace: namespace, upstreams: upstreams, searches: searches,
		log: log, records: map[string][]net.IP{},
	}
	if err := resolver.refresh(ctx); err != nil {
		log.Warn("initial Kubernetes private DNS refresh failed", "err", err)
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
			}
		}
	}
}

func (r *kubernetesPrivateDNS) refresh(ctx context.Context) error {
	list, err := r.client.ListPrivateDNSRecords(ctx, r.namespace)
	if err != nil {
		return err
	}
	next := make(map[string][]net.IP, len(list)*4)
	for _, record := range list {
		for _, alias := range record.Aliases {
			add := func(name string) {
				key := dns.CanonicalName(name)
				for _, ip := range record.Addresses {
					clone := append(net.IP(nil), ip...)
					if !containsIP(next[key], clone) {
						next[key] = append(next[key], clone)
					}
				}
			}
			add(alias)
		}
	}
	r.mu.Lock()
	r.records = next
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

func containsIP(ips []net.IP, target net.IP) bool {
	for _, ip := range ips {
		if ip.Equal(target) {
			return true
		}
	}
	return false
}

func (r *kubernetesPrivateDNS) ServeDNS(w dns.ResponseWriter, request *dns.Msg) {
	if len(request.Question) == 0 {
		response := new(dns.Msg)
		response.SetRcode(request, dns.RcodeFormatError)
		_ = w.WriteMsg(response)
		return
	}
	question := request.Question[0]
	name := dns.CanonicalName(question.Name)
	if strings.Contains(name, ".svc.") {
		// Preserve native Kubernetes Service DNS when it exists. If CoreDNS has no
		// such record, a search-expanded Aven alias can still resolve below.
		if response := r.forward(request); response != nil && response.Rcode != dns.RcodeNameError && (len(response.Answer) > 0 || response.Rcode == dns.RcodeSuccess) {
			_ = w.WriteMsg(response)
			return
		}
	}
	addresses, found := r.privateAddresses(name)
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
		_ = w.WriteMsg(response)
		return
	}
	if response := r.forward(request); response != nil {
		_ = w.WriteMsg(response)
		return
	}
	response := new(dns.Msg)
	response.SetRcode(request, dns.RcodeServerFailure)
	_ = w.WriteMsg(response)
}

func (r *kubernetesPrivateDNS) privateAddresses(name string) ([]net.IP, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	addresses, ok := r.records[dns.CanonicalName(name)]
	return addresses, ok
}

func (r *kubernetesPrivateDNS) forward(request *dns.Msg) *dns.Msg {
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
		return response
	}
	return nil
}
