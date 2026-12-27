package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/kubernetes"
)

// dataPlaneState is what a data-plane Pod reports to the controller and to its readiness probe.
type dataPlaneState struct {
	mu     sync.Mutex
	status kubernetes.DataPlaneStatus
	ready  bool
}

func (s *dataPlaneState) update(change func(*kubernetes.DataPlaneStatus)) {
	s.mu.Lock()
	change(&s.status)
	s.mu.Unlock()
}

// applied records the saved settings with hash as served, or as rejected with err.
func (s *dataPlaneState) applied(hash string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.status.Rejected, s.status.Error = hash, err.Error()
		return
	}
	s.status.Applied, s.status.Rejected, s.status.Error = hash, "", ""
	s.ready = true
}

func (s *dataPlaneState) setReady() {
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
}

func (s *dataPlaneState) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	status, ready := s.status, s.ready
	s.mu.Unlock()
	switch r.URL.Path {
	case "/status":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(status)
	case "/ready":
		if !ready {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
		}
	default:
		http.NotFound(w, r)
	}
}

// runDataPlane runs one data-plane role of a cluster's agent chart: ingress, dns, tcp or mesh. The
// role serves from the settings the controller saved in the cluster and needs neither the controller
// nor the Aven server while it runs.
func runDataPlane(ctx context.Context, role string, log *slog.Logger) error {
	namespace := strings.TrimSpace(os.Getenv("AVEN_AGENT_NAMESPACE"))
	if namespace == "" {
		return errors.New("a data-plane Pod needs AVEN_AGENT_NAMESPACE")
	}
	kube, err := kubernetes.NewInCluster()
	if err != nil {
		return err
	}
	if err := setupProjectNamespaces(kube, namespace, false); err != nil {
		return err
	}
	state := &dataPlaneState{status: kubernetes.DataPlaneStatus{Role: role}}
	// Flow Pods share the node's network, so the chart can move their status port.
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(envInt("K8S_STATUS_PORT", kubernetes.DataPlaneStatusPort)))
	if err != nil {
		return fmt.Errorf("listen for status requests: %w", err)
	}
	server := &http.Server{Handler: state, ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	defer server.Close()
	log.Info("aven data plane starting", "role", role, "namespace", namespace, "version", version)
	switch role {
	case kubernetes.DataPlaneDNS:
		return runDNSDataPlane(ctx, kube, namespace, state, log)
	case kubernetes.DataPlaneIngress:
		return runIngressDataPlane(ctx, kube, namespace, state, log)
	case kubernetes.DataPlaneTCP:
		return runTCPDataPlane(ctx, kube, namespace, state, log)
	case kubernetes.DataPlaneMesh:
		return runMeshDataPlane(ctx, kube, namespace, state, log)
	case kubernetes.DataPlaneFlows:
		return runFlowsDataPlane(ctx, kube, namespace, state, log)
	}
	return fmt.Errorf("unknown data-plane role %q (want ingress, dns, tcp, mesh or flows)", role)
}

// warnOnce logs an error only when it differs from the previous one, for loops that retry every few seconds.
type warnOnce struct{ last string }

func (w *warnOnce) warn(log *slog.Logger, msg string, err error) {
	if err == nil {
		w.last = ""
		return
	}
	if err.Error() != w.last {
		w.last = err.Error()
		log.Warn(msg, "err", err)
	}
}
