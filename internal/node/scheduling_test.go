package node

import (
	"slices"
	"testing"
)

func TestSchedulingValidate(t *testing.T) {
	valid := &Scheduling{
		NodeSelector: map[string]string{"node.kubernetes.io/instance-type": "g5.xlarge", "gpu": "true"},
		Tolerations:  []Toleration{{Key: "nvidia.com/gpu", Operator: "Exists", Effect: "NoSchedule"}, {Key: "dedicated", Value: "ml"}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []*Scheduling{
		{NodeSelector: map[string]string{"bad key": "x"}},
		{NodeSelector: map[string]string{"zone": "has space"}},
		{Tolerations: []Toleration{{Operator: "Equal", Value: "x"}}},
		{Tolerations: []Toleration{{Key: "a", Operator: "Exists", Value: "x"}}},
		{Tolerations: []Toleration{{Key: "a", Operator: "Gt"}}},
		{Tolerations: []Toleration{{Key: "a", Effect: "Sometimes"}}},
	} {
		if bad.Validate() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestRunSpecRequestsGPUs(t *testing.T) {
	args, _ := RunSpec{Name: "aven-ml-1", Image: "pytorch/pytorch", GPUs: 2}.args(true)
	i := slices.Index(args, "--gpus")
	if i < 0 || args[i+1] != "2" {
		t.Fatalf("args = %v", args)
	}
}
