package kubernetes

import (
	"testing"

	"github.com/turin-dev/aven/internal/node"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

func TestWorkloadSchedulingAndGPUs(t *testing.T) {
	labels := map[string]string{node.LabelInstance: "ins_abcd", node.LabelRole: node.RoleApp}
	spec := node.RunSpec{Name: "aven-ml-abcd-1", Image: "pytorch/pytorch", Restart: "always", GPUs: 1,
		Scheduling: &node.Scheduling{NodeSelector: map[string]string{"gpu": "true"},
			Tolerations: []node.Toleration{{Key: "nvidia.com/gpu", Operator: "Exists", Effect: "NoSchedule"}}}}
	object, _, err := workloadObject("aven-prj-abcd", labels, labels, "secret", spec, nil, "amd.com/gpu")
	if err != nil {
		t.Fatal(err)
	}
	pod := object.(*appsv1.Deployment).Spec.Template.Spec
	if q := pod.Containers[0].Resources.Limits["amd.com/gpu"]; q.Value() != 1 {
		t.Fatalf("GPU limit = %v", pod.Containers[0].Resources.Limits)
	}
	if pod.NodeSelector["gpu"] != "true" || len(pod.Tolerations) != 1 || pod.Tolerations[0].Operator != corev1.TolerationOpExists {
		t.Fatalf("scheduling = %v %v", pod.NodeSelector, pod.Tolerations)
	}
	if len(pod.TopologySpreadConstraints) != 1 || pod.TopologySpreadConstraints[0].LabelSelector.MatchLabels[node.LabelInstance] != "ins_abcd" {
		t.Fatalf("spread = %+v", pod.TopologySpreadConstraints)
	}
}
