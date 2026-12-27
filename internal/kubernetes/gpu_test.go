package kubernetes

import (
	"testing"

	"github.com/turin-dev/aven/internal/node"
)

func TestWorkloadRefusesDockerGPUSettings(t *testing.T) {
	for name, set := range map[string]func(*node.RunSpec){
		"all":     func(s *node.RunSpec) { s.GPUs = -1 },
		"memory":  func(s *node.RunSpec) { s.GPUMemoryMB = 1024 },
		"percent": func(s *node.RunSpec) { s.GPUPercent = 50 },
	} {
		spec := node.RunSpec{Name: "aven-ml-abcd-1", Image: "pytorch/pytorch", Restart: "always", GPUs: 1}
		set(&spec)
		if err := validateWorkload("aven", "owner", spec); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
