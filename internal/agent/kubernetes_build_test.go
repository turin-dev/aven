package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/node"
)

func TestKubernetesBuildNeedsBuildKitAndPushCredentials(t *testing.T) {
	request := agentprotocol.BuildRequest{Workspace: strings.Repeat("a", 24), Builder: "dockerfile", Image: "registry.example.com/team/aven-p-s:dep",
		Labels: map[string]string{node.LabelManaged: "true"}}
	cluster := &Handler{Runtime: node.RuntimeKubernetes, WorkDir: t.TempDir()}
	if _, err := cluster.build(context.Background(), request, func(string) {}); err == nil || !strings.Contains(err.Error(), "builds.enabled") {
		t.Fatalf("cluster without BuildKit: %v", err)
	}
	cluster.BuildKit = &node.BuildKit{Addr: "tcp://aven-buildkit:1234"}
	if _, err := cluster.build(context.Background(), request, func(string) {}); err == nil || !strings.Contains(err.Error(), "push credentials") {
		t.Fatalf("cluster build without push credentials: %v", err)
	}
	if !kubernetesOperationAllowed(agentprotocol.OpImageBuild) || !kubernetesOperationAllowed(agentprotocol.OpSourceFetch) {
		t.Fatal("cluster controllers must accept source fetch and build operations")
	}
}
