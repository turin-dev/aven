package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

// clusterBuildHub answers the agent operations of a cluster controller with builds enabled.
type clusterBuildHub struct {
	builds []agentprotocol.BuildRequest
	pulls  []agentprotocol.KubernetesImagePullRequest
}

func (h *clusterBuildHub) Online(string) bool { return true }
func (h *clusterBuildHub) Reply(context.Context, string, agentprotocol.Message) error {
	return nil
}
func (h *clusterBuildHub) CallStream(_ context.Context, _, op string, req, res any, _ func(json.RawMessage)) error {
	switch op {
	case agentprotocol.OpImageBuild:
		h.builds = append(h.builds, req.(agentprotocol.BuildRequest))
		return setResult(res, agentprotocol.BuildResult{Builder: "dockerfile"})
	case agentprotocol.OpKubernetesImagePull:
		h.pulls = append(h.pulls, req.(agentprotocol.KubernetesImagePullRequest))
		return nil
	}
	return fmt.Errorf("unexpected agent operation %s", op)
}

func TestClusterBuildPushesToTheBuildRegistry(t *testing.T) {
	f := newScaleFixture(t)
	ctx := context.Background()
	info := store.NodeInfo{Runtime: node.RuntimeKubernetes, RuntimeNamespace: "aven",
		RuntimeCapabilities: []string{node.RuntimeCapabilityAvenWorkloads, node.RuntimeCapabilityKubernetesBuilds}}
	if err := f.st.SetNodeInfo(ctx, f.rid, store.NodeAddress{}, info); err != nil {
		t.Fatal(err)
	}
	registry := store.Registry{Host: "registry.example.com", Username: "bot", Password: "pw", ForBuild: true, BuildRepository: "team/aven"}
	if err := f.st.SetRegistries(ctx, f.svc.ProjectID, []store.Registry{registry}); err != nil {
		t.Fatal(err)
	}
	hub := &clusterBuildHub{}
	f.m.Agents = hub

	spec := f.in.Spec
	spec.Placement = nil
	d := &store.Deployment{ServiceID: f.svc.ID, EnvironmentID: f.env.ID, InstanceID: f.in.ID, Trigger: "manual", Spec: spec, ReqSpec: spec, NodeID: f.rid}
	if err := f.st.CreateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	if !f.m.buildsOnCluster(ctx, d) {
		t.Fatal("a cluster advertising builds should build its own deployments")
	}
	d.Spec.BuildNode = store.BuildNodeLocal
	if f.m.buildsOnCluster(ctx, d) {
		t.Fatal("build_node=local must keep the build on the Aven server")
	}
	d.Spec.BuildNode = ""

	target, err := f.m.Load(ctx, f.in.ID)
	if err != nil {
		t.Fatal(err)
	}
	builder := f.m.driverForNode(f.rid).(sourceBuildAgent)
	if err := f.m.remoteBuildWorkspace(ctx, target, d, testBook(t), builder, &agentprotocol.FetchResult{Workspace: strings.Repeat("w", 24)}); err != nil {
		t.Fatal(err)
	}
	if len(hub.builds) != 1 {
		t.Fatalf("builds = %d, want 1", len(hub.builds))
	}
	build := hub.builds[0]
	if !strings.HasPrefix(build.Image, "registry.example.com/team/aven-") || build.Push == nil || build.Push.Username != "bot" || build.Push.Password != "pw" {
		t.Fatalf("build request image %q push %+v", build.Image, build.Push)
	}
	if d.Image == nil || *d.Image != build.Image || !f.m.isPublishedBuildImage(ctx, target, d, *d.Image) {
		t.Fatalf("deployment image = %v, want the published build image %q", d.Image, build.Image)
	}
	if len(hub.pulls) != 1 || hub.pulls[0].Image != build.Image || hub.pulls[0].Auth == nil {
		t.Fatalf("image pull Secret requests = %+v", hub.pulls)
	}

	info.RuntimeCapabilities = []string{node.RuntimeCapabilityAvenWorkloads}
	if err := f.st.SetNodeInfo(ctx, f.rid, store.NodeAddress{}, info); err != nil {
		t.Fatal(err)
	}
	if f.m.buildsOnCluster(ctx, d) {
		t.Fatal("a cluster without builds must leave the build to the Aven server")
	}
}
