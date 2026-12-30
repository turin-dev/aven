package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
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

func TestRunSpecPinsCPUSocket(t *testing.T) {
	args, _ := RunSpec{Name: "aven-db-1", Image: "postgres", CPUs: "4", cpuset: "6-11,18-23"}.args(true)
	i := slices.Index(args, "--cpuset-cpus")
	if i < 0 || args[i+1] != "6-11,18-23" || !slices.Contains(args, "--cpus") {
		t.Errorf("args = %v", args)
	}
	missing := 1 << 20
	if err := (&RunSpec{CPUSocket: &missing}).resolveCPUSocket(); err == nil {
		t.Error("a socket this host does not have was accepted")
	}
	if b, _ := json.Marshal(RunSpec{}); strings.Contains(string(b), "CPUSocket") {
		t.Error("an unpinned spec must stay readable by older agents")
	}
}

func TestRunSpecServiceCPUs(t *testing.T) {
	s := RunSpec{Name: "aven-web-1", Image: "nginx", CPUSet: "6-11"}
	if err := s.resolveCPUSocket(); err != nil {
		t.Fatal(err)
	}
	args, _ := s.args(true)
	if i := slices.Index(args, "--cpuset-cpus"); i < 0 || args[i+1] != "6-11" {
		t.Errorf("args = %v", args)
	}
}

func TestBuildCPUArgs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake docker is a shell script")
	}
	fake := func(help string) *Docker {
		p := filepath.Join(t.TempDir(), "docker")
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho '"+help+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return &Docker{Bin: p}
	}
	ctx := WithBuildCPUs(context.Background(), "0-5,12")
	var log []string
	out := func(l string) { log = append(log, l) }
	if got := fake("--resource stringArray").buildCPUArgs(ctx, out); !slices.Equal(got, []string{"--resource", "cpuset-cpus=0-5,12"}) {
		t.Errorf("args = %v", got)
	}
	log = nil
	if got := fake("--cgroup-parent").buildCPUArgs(ctx, out); got != nil || len(log) != 1 || !strings.HasPrefix(log[0], "WARN") {
		t.Errorf("old buildx: %v, log %v", got, log)
	}
	if got := fake("--resource").buildCPUArgs(WithBuildCPUs(context.Background(), ""), nil); got != nil {
		t.Errorf("undivided node: %v", got)
	}
}
