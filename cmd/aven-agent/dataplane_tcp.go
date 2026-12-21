package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/agent"
	"github.com/turin-dev/aven/internal/kubernetes"
)

// runTCPDataPlane listens on the public ports of the cluster's TCP proxy routes, which the
// controller saves in a ConfigMap, and forwards allowed clients to the routes' Services.
func runTCPDataPlane(ctx context.Context, kube *kubernetes.Client, namespace string, state *dataPlaneState, log *slog.Logger) error {
	port, err := strconv.Atoi(strings.TrimSpace(os.Getenv("AVEN_K8S_TCP_BOOTSTRAP_PORT")))
	if err != nil || port < 1024 || port > 65535 {
		return errors.New("a TCP data-plane Pod needs AVEN_K8S_TCP_BOOTSTRAP_PORT (1024-65535)")
	}
	// The LoadBalancer Service always has this port, so its health checks find the Pod before any route exists.
	bootstrap, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("listen on the TCP proxy bootstrap port %d: %w", port, err)
	}
	defer bootstrap.Close()
	go func() {
		for {
			conn, err := bootstrap.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	forwarder := agent.NewTCPForwarder(ctx, namespace)
	var last []kubernetes.TCPProxyRoute
	loaded, failed := false, false
	var readErr, setErr warnOnce
	for ctx.Err() == nil {
		routes, err := kube.TCPProxyRoutes(ctx, namespace)
		readErr.warn(log, "read the TCP proxy routes", err)
		if err == nil && (!loaded || failed || !reflect.DeepEqual(routes, last)) {
			body, _ := json.Marshal(routes)
			// Ports this Pod could not listen on are left out and tried again on the next poll; the
			// other routes are served meanwhile. The Pod becomes ready after all routes applied once.
			err := forwarder.Set(routes)
			setErr.warn(log, "listen on the TCP proxy ports", err)
			state.applied(kubernetes.SettingsHash(body), err)
			last, loaded, failed = routes, true, err != nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(kubernetes.DataPlanePollInterval):
		}
	}
	return nil
}
