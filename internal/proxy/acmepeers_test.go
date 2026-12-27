package proxy

import (
	"encoding/json"
	"strings"
	"testing"
)

// Ingress replicas relay unknown ACME requests to each other before the next node, and turn off
// TLS-ALPN-01 for the hosts they relay.
func TestACMEPeerRelay(t *testing.T) {
	c := New(Config{TLS: TLSAuto})
	c.SetACMEPeers("ingress-1", []ACMEPeer{{ID: "ingress-2", Addr: "10.244.0.12:80"}, {ID: "ingress-0", Addr: "10.244.0.10:80"}})
	body, err := c.Build([]Route{{Hosts: []string{"app.example.com"}, Upstreams: []string{"aven-web:80"},
		ACMERelay: &ACMERelay{Self: "nod_cluster", Next: "nod_docker", NextAddrs: []string{"203.0.113.7:80"}}}})
	if err != nil {
		t.Fatal(err)
	}
	config := string(body)
	order := []string{`"*,ingress-1,*"`, `10.244.0.12:80`, `10.244.0.10:80`, `203.0.113.7:80`}
	last := -1
	for _, want := range order {
		at := strings.Index(config, want)
		if at < last {
			t.Fatalf("%s is missing or out of order in %s", want, config)
		}
		last = at
	}
	if !strings.Contains(config, `{http.request.header.X-Aven-Acme-Via},ingress-1,nod_cluster,`) {
		t.Fatal("the relay to the next node does not add this node to the visited list")
	}
	var parsed struct {
		Apps struct {
			TLS struct {
				Automation struct {
					Policies []struct {
						Subjects []string         `json:"subjects"`
						Issuers  []map[string]any `json:"issuers"`
					} `json:"policies"`
				} `json:"automation"`
			} `json:"tls"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Apps.TLS.Automation.Policies) == 0 {
		t.Fatal("no ACME policy for the host")
	}
	for _, policy := range parsed.Apps.TLS.Automation.Policies {
		challenges, _ := json.Marshal(policy.Issuers)
		if !strings.Contains(string(challenges), "tls-alpn") {
			t.Fatalf("relayed host keeps TLS-ALPN-01: %s", challenges)
		}
	}
}

// A peer that is unavailable falls through to the peers after it, so the replica that started the
// order still gets the request.
func TestACMEPeerRelaySkipsUnavailablePeer(t *testing.T) {
	routes := acmePeerRoutes("app.example.com", acmePeers{self: "ingress-0", peers: []ACMEPeer{
		{ID: "ingress-1", Addr: "10.244.0.11:80"}, {ID: "ingress-2", Addr: "10.244.0.12:80"},
	}}, nil)
	first, _ := json.Marshal(routes[1]["handle"])
	if !strings.Contains(string(first), "10.244.0.11:80") || !strings.Contains(string(first), "10.244.0.12:80") {
		t.Fatalf("the relay to ingress-1 does not fall back to ingress-2: %s", first)
	}
	last, _ := json.Marshal(routes[2]["handle"])
	if strings.Contains(string(last), "10.244.0.11:80") {
		t.Fatalf("the relay to ingress-2 goes back to ingress-1: %s", last)
	}
}
