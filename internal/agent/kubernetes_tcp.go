package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/node"
	"k8s.io/apimachinery/pkg/util/validation"
)

// kubernetesTCPProxy keeps the cluster's TCP proxy routes: it checks each route's target, saves the
// routes in the cluster and publishes their ports on the TCP LoadBalancer Service. The TCP
// data-plane Pods behind that Service listen on the ports (TCPForwarder).
type kubernetesTCPProxy struct {
	client    *kubernetes.Client
	namespace string

	updateMu sync.Mutex
	mu       sync.Mutex
	routes   map[int]kubernetes.TCPProxyRoute
}

func (h *Handler) StartKubernetesTCPProxy(ctx context.Context) error {
	if h.Kubernetes == nil || h.KubernetesNamespace == "" {
		return errors.New("Kubernetes TCP proxy requires a Kubernetes client and namespace")
	}
	p := &kubernetesTCPProxy{client: h.Kubernetes, namespace: h.KubernetesNamespace, routes: map[int]kubernetes.TCPProxyRoute{}}
	routes, err := h.Kubernetes.TCPProxyRoutes(ctx, h.KubernetesNamespace)
	if err == nil {
		err = p.reconcile(ctx, routes, false)
	}
	if err != nil {
		return fmt.Errorf("restore Kubernetes TCP proxy routes: %w", err)
	}
	h.tcpProxy = p
	go p.reconcileLoop(ctx)
	return nil
}

func (p *kubernetesTCPProxy) reconcileLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.updateMu.Lock()
			p.mu.Lock()
			routes := routeValues(p.routes)
			p.mu.Unlock()
			err := p.reconcile(ctx, routes, false)
			p.updateMu.Unlock()
			if err != nil && ctx.Err() == nil {
				slog.Warn("reconcile Kubernetes TCP proxy Service", "err", err)
			}
		}
	}
}

func (p *kubernetesTCPProxy) upsert(ctx context.Context, request agentprotocol.TCPProxyRequest) error {
	p.updateMu.Lock()
	defer p.updateMu.Unlock()
	if err := ValidateTCPProxy(request); err != nil {
		return err
	}
	route := tcpRouteFromRequest(request)
	route.Namespace = p.client.PrivateServiceNamespace(ctx, p.namespace, route.InstanceID)
	if err := p.client.ValidateTCPProxyTarget(ctx, p.namespace, route); err != nil {
		return err
	}
	p.mu.Lock()
	routes := routeValues(p.routes)
	p.mu.Unlock()
	for i := range routes {
		if routes[i].InstanceID == route.InstanceID {
			routes[i] = route
			return p.reconcile(ctx, routes, false)
		}
	}
	routes = append(routes, route)
	return p.reconcile(ctx, routes, false)
}

func (p *kubernetesTCPProxy) remove(ctx context.Context, instanceID string) error {
	p.updateMu.Lock()
	defer p.updateMu.Unlock()
	p.mu.Lock()
	routes := routeValues(p.routes)
	p.mu.Unlock()
	next := routes[:0]
	for _, route := range routes {
		if route.InstanceID != instanceID {
			next = append(next, route)
		}
	}
	return p.reconcile(ctx, next, false)
}

func (p *kubernetesTCPProxy) replace(ctx context.Context, routes []kubernetes.TCPProxyRoute) error {
	p.updateMu.Lock()
	defer p.updateMu.Unlock()
	return p.reconcile(ctx, routes, true)
}

func (p *kubernetesTCPProxy) reconcile(ctx context.Context, routes []kubernetes.TCPProxyRoute, validateTargets bool) error {
	nextRoutes := make(map[int]kubernetes.TCPProxyRoute, len(routes))
	instances := make(map[string]bool, len(routes))
	for _, route := range routes {
		request := tcpRequestFromRoute(route)
		if err := ValidateTCPProxy(request); err != nil {
			return fmt.Errorf("invalid persisted Kubernetes TCP proxy route: %w", err)
		}
		if route.PublicPort == kubernetes.DataPlaneStatusPort {
			return fmt.Errorf("Kubernetes TCP proxy port %d is reserved for the TCP Pods' status", route.PublicPort)
		}
		if _, exists := nextRoutes[route.PublicPort]; exists || instances[route.InstanceID] {
			return errors.New("duplicate Kubernetes TCP proxy instance or public port")
		}
		if validateTargets {
			route.Namespace = p.client.PrivateServiceNamespace(ctx, p.namespace, route.InstanceID)
			if err := p.client.ValidateTCPProxyTarget(ctx, p.namespace, route); err != nil {
				return err
			}
		}
		nextRoutes[route.PublicPort] = route
		instances[route.InstanceID] = true
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	for port, route := range nextRoutes {
		if old, ok := p.routes[port]; ok && old.InstanceID != route.InstanceID {
			return fmt.Errorf("Kubernetes TCP proxy port %d already belongs to another instance", port)
		}
	}
	if err := p.client.ReconcileTCPProxy(ctx, p.namespace, routeValues(nextRoutes)); err != nil {
		return err
	}
	p.routes = nextRoutes
	return nil
}

// TCPForwarder listens on the public ports of the cluster's TCP proxy routes in a TCP data-plane
// Pod and forwards allowed clients to each route's private Service.
type TCPForwarder struct {
	namespace string
	ctx       context.Context

	mu        sync.Mutex
	routes    map[int]kubernetes.TCPProxyRoute
	listeners map[int]net.Listener
	active    map[net.Conn]struct{}
	closed    bool
}

// NewTCPForwarder returns a forwarder for routes in namespace that stops when ctx ends.
func NewTCPForwarder(ctx context.Context, namespace string) *TCPForwarder {
	f := &TCPForwarder{namespace: namespace, ctx: ctx, routes: map[int]kubernetes.TCPProxyRoute{},
		listeners: map[int]net.Listener{}, active: map[net.Conn]struct{}{}}
	go func() {
		<-ctx.Done()
		f.close()
	}()
	return f
}

// Set listens on the ports of routes and stops listening on the other ports. A port it cannot
// listen on is reported in the error and the other routes still apply.
func (f *TCPForwarder) Set(routes []kubernetes.TCPProxyRoute) error {
	next := make(map[int]kubernetes.TCPProxyRoute, len(routes))
	for _, route := range routes {
		if err := ValidateTCPProxy(tcpRequestFromRoute(route)); err != nil {
			return fmt.Errorf("invalid saved Kubernetes TCP proxy route: %w", err)
		}
		if route.Namespace != "" && len(validation.IsDNS1123Label(route.Namespace)) > 0 {
			return fmt.Errorf("invalid namespace %q in a saved Kubernetes TCP proxy route", route.Namespace)
		}
		next[route.PublicPort] = route
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return errors.New("Kubernetes TCP forwarder is stopping")
	}
	var errs []error
	for port := range next {
		if f.listeners[port] != nil {
			continue
		}
		listener, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(port)))
		if err != nil {
			errs = append(errs, fmt.Errorf("listen on TCP proxy port %d: %w", port, err))
			delete(next, port)
			continue
		}
		f.listeners[port] = listener
		go f.accept(port, listener)
	}
	for port, listener := range f.listeners {
		if _, wanted := next[port]; !wanted {
			_ = listener.Close()
			delete(f.listeners, port)
		}
	}
	f.routes = next
	return errors.Join(errs...)
}

func (f *TCPForwarder) accept(port int, listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		f.mu.Lock()
		if f.closed || f.listeners[port] != listener {
			f.mu.Unlock()
			_ = conn.Close()
			return
		}
		f.active[conn] = struct{}{}
		route, ok := f.routes[port]
		f.mu.Unlock()
		go f.forward(conn, route, ok)
	}
}

func (f *TCPForwarder) forward(client net.Conn, route kubernetes.TCPProxyRoute, found bool) {
	defer func() {
		f.mu.Lock()
		delete(f.active, client)
		f.mu.Unlock()
		_ = client.Close()
	}()
	if !found || !tcpClientAllowed(client.RemoteAddr(), route.AllowCIDRs) {
		return
	}
	namespace := f.namespace
	if route.Namespace != "" {
		namespace = route.Namespace
	}
	backend := kubernetes.PrivateServiceName(route.InstanceID) + "." + namespace
	dialCtx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()
	dialer := net.Dialer{}
	upstream, err := dialer.DialContext(dialCtx, "tcp", net.JoinHostPort(backend, strconv.Itoa(route.ContainerPort)))
	if err != nil {
		return
	}
	defer upstream.Close()
	copyDone := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upstream, client)
		if half, ok := upstream.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		}
		copyDone <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(client, upstream)
		if half, ok := client.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		}
		copyDone <- struct{}{}
	}()
	<-copyDone
	_ = client.Close()
	_ = upstream.Close()
	<-copyDone
}

func tcpClientAllowed(address net.Addr, cidrs []string) bool {
	if len(cidrs) == 0 || (len(cidrs) == 1 && cidrs[0] == node.TCPAllowAll) {
		return true
	}
	host, _, err := net.SplitHostPort(address.String())
	if err != nil {
		return false
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || ip.To4() == nil {
		return false
	}
	for _, raw := range cidrs {
		_, prefix, err := net.ParseCIDR(raw)
		if err == nil && prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (f *TCPForwarder) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	f.closed = true
	for _, listener := range f.listeners {
		_ = listener.Close()
	}
	for conn := range f.active {
		_ = conn.Close()
	}
}

func routeValues(routes map[int]kubernetes.TCPProxyRoute) []kubernetes.TCPProxyRoute {
	out := make([]kubernetes.TCPProxyRoute, 0, len(routes))
	for _, route := range routes {
		out = append(out, route)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PublicPort < out[j].PublicPort })
	return out
}

func tcpRouteFromRequest(request agentprotocol.TCPProxyRequest) kubernetes.TCPProxyRoute {
	return kubernetes.TCPProxyRoute{
		InstanceID: request.InstanceID, ProjectID: request.ProjectID, EnvID: request.EnvID,
		Network: request.Network, Target: request.Target, PublicPort: request.PublicPort,
		ContainerPort: request.ContainerPort, AllowCIDRs: append([]string(nil), request.AllowCIDRs...),
	}
}

func tcpRequestFromRoute(route kubernetes.TCPProxyRoute) agentprotocol.TCPProxyRequest {
	return agentprotocol.TCPProxyRequest{
		InstanceID: route.InstanceID, ProjectID: route.ProjectID, EnvID: route.EnvID,
		Network: route.Network, Target: route.Target, PublicPort: route.PublicPort,
		ContainerPort: route.ContainerPort, AllowCIDRs: append([]string(nil), route.AllowCIDRs...),
	}
}
