package proxy

import "sync"

// TLSHosts remembers the hosts of the routes last applied to a proxy and whether Caddy may get an
// on-demand certificate for each: a host is allowed unless one of its routes is Unverified.
type TLSHosts struct {
	mu    sync.Mutex
	hosts map[string]bool
}

// Set replaces the remembered hosts with those of routes.
func (t *TLSHosts) Set(routes []Route) {
	hosts := map[string]bool{}
	for _, r := range routes {
		for _, host := range r.Hosts {
			ok, seen := hosts[host]
			if !seen {
				ok = true
			}
			hosts[host] = ok && !r.Unverified
		}
	}
	t.mu.Lock()
	t.hosts = hosts
	t.mu.Unlock()
}

// Allowed reports whether Caddy may get an on-demand certificate for host: an exact host first,
// otherwise the wildcard host covering it.
func (t *TLSHosts) Allowed(host string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if ok, seen := t.hosts[host]; seen {
		return ok
	}
	w := WildcardFor(host)
	return w != "" && t.hosts[w]
}
