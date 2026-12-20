package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/agent"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/platform"
	"github.com/turin-dev/aven/internal/proxy"
)

// ingressWakeListen is where an ingress Pod's sidecar answers Caddy's on-demand TLS questions and
// passes sleeping-service wake requests on to the controller, on the Pod's loopback.
const ingressWakeListen = "127.0.0.1:5381"

// runIngressDataPlane is the sidecar of an ingress Pod. It loads the routes the controller saved
// into the Pod's Caddy, runs the edge engine, answers Caddy's on-demand TLS questions from the
// routes, and relays ACME HTTP-01 requests between the ingress Pods, whose certificate storage is
// separate. Only waking a sleeping service needs the controller.
func runIngressDataPlane(ctx context.Context, kube *kubernetes.Client, namespace string, state *dataPlaneState, log *slog.Logger) error {
	release := strings.TrimSpace(os.Getenv("AVEN_K8S_RELEASE"))
	podName := strings.TrimSpace(os.Getenv("AVEN_AGENT_POD_NAME"))
	secret := strings.TrimSpace(os.Getenv("AVEN_K8S_INGRESS_ROUTES_SECRET"))
	wakeURL, err := url.Parse(strings.TrimSpace(os.Getenv("AVEN_K8S_WAKE_URL")))
	if release == "" || podName == "" || secret == "" || err != nil || wakeURL.Host == "" {
		return errors.New("an ingress Pod needs AVEN_K8S_RELEASE, AVEN_AGENT_POD_NAME, AVEN_K8S_INGRESS_ROUTES_SECRET and AVEN_K8S_WAKE_URL")
	}
	caddy := proxy.New(proxy.Config{
		AdminPort: envInt("PROXY_ADMIN_PORT", 2019), WakeAddr: ingressWakeListen,
		// The sidecar and Caddy share the Pod's loopback interface.
		EdgeAddr: "127.0.0.1:5382", EdgeOriginAddr: "127.0.0.1:5383",
		TLS: proxy.TLSMode(env("TLS", "auto")), ACMEEmail: platform.Env("ACME_EMAIL"),
		WakeSecret: platform.Env("K8S_WAKE_SECRET"),
	})
	if _, err := caddy.StartLoopbackEdge(ctx, log); err != nil {
		log.Warn("edge engine disabled (CDN caching, WAF and edge rules are not applied by this Pod)", "err", err)
	}
	var hosts proxy.TLSHosts
	if err := serveIngressWake(ctx, &hosts, wakeURL); err != nil {
		return err
	}

	var body []byte
	var peers []proxy.ACMEPeer
	var lastPeers string
	var appliedAt time.Time
	var readErr, peersErr warnOnce
	for tick := 0; ctx.Err() == nil; tick++ {
		data, err := kube.DataPlaneSecret(ctx, namespace, secret)
		readErr.warn(log, "read the saved routes", err)
		changed := false
		if err == nil && data == nil && body == nil {
			// Nothing saved yet: Caddy serves what it resumed from its last configuration.
			state.setReady()
		}
		if err == nil && data != nil && !bytes.Equal(data[agent.IngressRoutesKey], body) {
			body, changed = data[agent.IngressRoutesKey], true
		}
		if tick%5 == 0 {
			pods, err := kube.DataPlanePods(ctx, namespace, release, kubernetes.DataPlaneIngress)
			peersErr.warn(log, "list the ingress Pods", err)
			if err == nil {
				peers = ingressPeers(podName, pods)
				if key := fmt.Sprint(peers); key != lastPeers {
					lastPeers, changed = key, true
				}
			}
		}
		if body != nil && (changed || time.Since(appliedAt) >= proxy.ReapplyEvery) {
			if err := applyIngressRoutes(ctx, caddy, &hosts, podName, peers, body); err == nil {
				state.applied(kubernetes.SettingsHash(body), nil)
				appliedAt = time.Now()
			} else if caddy.Ping(ctx) == nil {
				// Caddy is up and refused the routes: report it so the controller restores the previous ones.
				log.Warn("Caddy rejected the saved routes", "err", err)
				state.applied(kubernetes.SettingsHash(body), err)
				appliedAt = time.Now()
			} else {
				// Caddy is not up yet: try again on the next tick.
				appliedAt = time.Time{}
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(kubernetes.DataPlanePollInterval):
		}
	}
	return nil
}

func applyIngressRoutes(ctx context.Context, caddy *proxy.Caddy, hosts *proxy.TLSHosts, podName string, peers []proxy.ACMEPeer, body []byte) error {
	var routes []proxy.Route
	if err := json.Unmarshal(body, &routes); err != nil {
		return fmt.Errorf("decode the saved routes: %w", err)
	}
	caddy.SetACMEPeers(podName, peers)
	if err := caddy.Apply(ctx, routes); err != nil {
		return err
	}
	hosts.Set(routes)
	return nil
}

// ingressPeers returns the other running ingress Pods in the order this Pod relays ACME requests to
// them: the Pods after it by name, then the Pods before it, so the Pods form one ring.
func ingressPeers(self string, pods []kubernetes.DataPlanePod) []proxy.ACMEPeer {
	var after, before []proxy.ACMEPeer
	for _, pod := range pods {
		peer := proxy.ACMEPeer{ID: pod.Name, Addr: net.JoinHostPort(pod.IP, "80")}
		switch {
		case pod.Name > self:
			after = append(after, peer)
		case pod.Name < self:
			before = append(before, peer)
		}
	}
	return append(after, before...)
}

// serveIngressWake answers Caddy's on-demand TLS questions from the applied routes and passes the
// other requests, which wake sleeping services, to the controller's wake handler.
func serveIngressWake(ctx context.Context, hosts *proxy.TLSHosts, controller *url.URL) error {
	listener, err := net.Listen("tcp", ingressWakeListen)
	if err != nil {
		return fmt.Errorf("listen for wake requests: %w", err)
	}
	// Caddy already set the visitor's X-Forwarded-* headers; pass them on unchanged.
	toController := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(controller)
		pr.Out.Host = pr.In.Host
	}}
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if proxy.HandleTLSAsk(w, r, hosts.Allowed) {
			return
		}
		toController.ServeHTTP(w, r)
	})}
	go server.Serve(listener)
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	return nil
}

// wakeSecretHeader carries the wake secret from an ingress Pod to the controller's wake handler.
const wakeSecretHeader = "X-Aven-Wake-Secret"

// kubernetesWakeListen is where the controller serves wake requests from the ingress Pods.
const kubernetesWakeListen = ":5381"
