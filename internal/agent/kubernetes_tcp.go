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
)

type kubernetesTCPProxy struct {
	client    *kubernetes.Client
	namespace string
	ctx       context.Context

	updateMu  sync.Mutex
	mu        sync.Mutex
	routes    map[int]kubernetes.TCPProxyRoute
	listeners map[int]net.Listener
	active    map[net.Conn]struct{}
	bootstrap net.Listener
	closed    bool
}

func (h *Handler) StartKubernetesTCPProxy(ctx context.Context) error {
	if h.Kubernetes == nil || h.KubernetesNamespace == "" {
		return errors.New("Kubernetes TCP proxy requires a Kubernetes client and namespace")
	}
	port, err := h.Kubernetes.TCPProxyBootstrapPort(ctx, h.KubernetesNamespace)
	if err != nil {
		return err
	}
	bootstrap, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("listen on Kubernetes TCP proxy bootstrap port %d: %w", port, err)
	}
	p := &kubernetesTCPProxy{
		client: h.Kubernetes, namespace: h.KubernetesNamespace, ctx: ctx,
		routes: map[int]kubernetes.TCPProxyRoute{}, listeners: map[int]net.Listener{},
		active: map[net.Conn]struct{}{}, bootstrap: bootstrap,
	}
	routes, err := h.Kubernetes.TCPProxyRoutes(ctx, h.KubernetesNamespace)
	if err == nil {
		err = p.reconcile(ctx, routes, false)
	}
	if err != nil {
		_ = bootstrap.Close()
		p.close()
		return fmt.Errorf("restore Kubernetes TCP proxy routes: %w", err)
	}
	h.tcpProxy = p
	go p.acceptBootstrap()
	go p.reconcileLoop(ctx)
	go func() {
		<-ctx.Done()
		p.close()
	}()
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

func (p *kubernetesTCPProxy) acceptBootstrap() {
	for {
		conn, err := p.bootstrap.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
	}
}

func (p *kubernetesTCPProxy) upsert(ctx context.Context, request agentprotocol.TCPProxyRequest) error {
	p.updateMu.Lock()
	defer p.updateMu.Unlock()
	if err := ValidateTCPProxy(request); err != nil {
		return err
	}
	route := tcpRouteFromRequest(request)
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
		if _, exists := nextRoutes[route.PublicPort]; exists || instances[route.InstanceID] {
			return errors.New("duplicate Kubernetes TCP proxy instance or public port")
		}
		if validateTargets {
			if err := p.client.ValidateTCPProxyTarget(ctx, p.namespace, route); err != nil {
				return err
			}
		}
		nextRoutes[route.PublicPort] = route
		instances[route.InstanceID] = true
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("Kubernetes TCP proxy is stopping")
	}
	newListeners := make(map[int]net.Listener)
	for port := range nextRoutes {
		if old, ok := p.routes[port]; ok && old.InstanceID != nextRoutes[port].InstanceID {
			return fmt.Errorf("Kubernetes TCP proxy port %d already belongs to another instance", port)
		}
		if p.listeners[port] != nil {
			continue
		}
		listener, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(port)))
		if err != nil {
			for _, opened := range newListeners {
				_ = opened.Close()
			}
			return fmt.Errorf("listen on Kubernetes TCP proxy port %d: %w", port, err)
		}
		newListeners[port] = listener
	}
	clientRoutes := make([]kubernetes.TCPProxyRoute, 0, len(nextRoutes))
	for _, route := range nextRoutes {
		clientRoutes = append(clientRoutes, route)
	}
	if err := p.client.ReconcileTCPProxy(ctx, p.namespace, clientRoutes); err != nil {
		for _, listener := range newListeners {
			_ = listener.Close()
		}
		return err
	}
	for port, listener := range p.listeners {
		if _, wanted := nextRoutes[port]; !wanted {
			_ = listener.Close()
			delete(p.listeners, port)
		}
	}
	p.routes = nextRoutes
	for port, listener := range newListeners {
		p.listeners[port] = listener
		go p.accept(port, listener)
	}
	return nil
}

func (p *kubernetesTCPProxy) accept(port int, listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		if p.closed || p.listeners[port] != listener {
			p.mu.Unlock()
			_ = conn.Close()
			return
		}
		p.active[conn] = struct{}{}
		route, ok := p.routes[port]
		p.mu.Unlock()
		go p.forward(conn, route, ok)
	}
}

func (p *kubernetesTCPProxy) forward(client net.Conn, route kubernetes.TCPProxyRoute, found bool) {
	defer func() {
		p.mu.Lock()
		delete(p.active, client)
		p.mu.Unlock()
		_ = client.Close()
	}()
	if !found || !tcpClientAllowed(client.RemoteAddr(), route.AllowCIDRs) {
		return
	}
	backend := kubernetes.PrivateServiceName(route.InstanceID) + "." + p.namespace
	dialCtx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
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

func (p *kubernetesTCPProxy) close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	for _, listener := range p.listeners {
		_ = listener.Close()
	}
	_ = p.bootstrap.Close()
	for conn := range p.active {
		_ = conn.Close()
	}
	p.mu.Unlock()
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
