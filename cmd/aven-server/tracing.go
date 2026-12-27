package main

import (
	"context"
	"errors"
	"github.com/turin-dev/aven/internal/platform"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/tracing"
)

// otlpEndpoint는 컨테이너(서비스, aven-proxy)가 span을 보낼 OTLP/HTTP 주소다. 다른 노드의 컨테이너도 보내야 하면
// 그 노드에서 닿는 주소(예: http://<사설 IP>:4318 또는 AVEN_PUBLIC_URL)로 바꾼다.
func otlpEndpoint() string { return env("OTLP_ENDPOINT", deploy.DefaultOTLPEndpoint) }

// traceRetention은 span 보관 기간이다(AVEN_TRACE_RETENTION, 예: 72h, 기본 7일).
func traceRetention(log *slog.Logger) time.Duration {
	if v := platform.Env("TRACE_RETENTION"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
		log.Warn("AVEN_TRACE_RETENTION is not a duration; using the default", "value", v)
	}
	return tracing.DefaultRetention
}

// getTracingProxyToken은 aven-proxy가 edge span을 보낼 때 쓰는 토큰이다(처음 한 번 만들어 암호화해 둔다).
func getTracingProxyToken(st *store.Store) (string, error) {
	const setting = "tracing_proxy_token"
	value, err := st.GetSetting(context.Background(), setting)
	if err == nil {
		return st.Unseal(value)
	}
	if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	token := store.RandomSecret(48)
	if err := st.SetSetting(context.Background(), setting, st.Seal(token)); err != nil {
		return "", err
	}
	return token, nil
}

// cgnat is 100.64.0.0/10 (carrier-grade NAT, also Tailscale and other overlay networks).
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// privateSource reports whether a connection comes from this host, a Docker bridge or a private
// network: the places apps and region nodes send spans from.
func privateSource(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip)
}

// otlpSourceGuard keeps the OTLP port (:4318 on every address by default) closed to the internet.
// Every request needs a trace token anyway, but there is no reason to take them from public
// addresses unless the operator pointed apps at a public endpoint: AVEN_OTLP_ENDPOINT set to
// something other than the default, or AVEN_OTLP_ALLOW_PUBLIC=1. Spans sent through
// AVEN_PUBLIC_URL arrive on the API port and are not affected.
func otlpSourceGuard(next http.Handler, log *slog.Logger) http.Handler {
	if otlpEndpoint() != deploy.DefaultOTLPEndpoint || env("OTLP_ALLOW_PUBLIC", "") == "1" {
		return next
	}
	var once sync.Once
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !privateSource(r.RemoteAddr) {
			once.Do(func() {
				log.Info("OTLP receiver: refusing connections from public addresses (set AVEN_OTLP_ALLOW_PUBLIC=1 to accept them)", "remote", r.RemoteAddr)
			})
			http.Error(w, "OTLP is only accepted from private networks", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
