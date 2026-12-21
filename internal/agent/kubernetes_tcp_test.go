package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/kubernetes"
)

func TestKubernetesTCPProxyReservesStatusPort(t *testing.T) {
	p := &kubernetesTCPProxy{routes: map[int]kubernetes.TCPProxyRoute{}}
	route := kubernetes.TCPProxyRoute{InstanceID: "ins_abcd", ProjectID: "prj_abcd", EnvID: "env_abcd", Network: "aven-env_abcd",
		Target: "db.production.aven.internal", PublicPort: kubernetes.DataPlaneStatusPort, ContainerPort: 5432}
	err := p.reconcile(context.Background(), []kubernetes.TCPProxyRoute{route}, false)
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("reconcile with port %d = %v, want it reserved", kubernetes.DataPlaneStatusPort, err)
	}
}
