package node

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestRunSpecGPUs(t *testing.T) {
	for n, want := range map[int]string{-1: "all", 2: "2"} {
		args, _ := RunSpec{Name: "n", Image: "i", GPUs: n}.args(true)
		i := slices.Index(args, "--gpus")
		if i < 0 || args[i+1] != want || i > slices.Index(args, "i") {
			t.Fatalf("GPUs=%d: %v", n, args)
		}
	}
	args, _ := RunSpec{Name: "n", Image: "i"}.args(true)
	if slices.Contains(args, "--gpus") {
		t.Fatalf("no GPU requested: %v", args)
	}
	// GPU를 모르는 옛 agent는 모르는 필드를 거부한다. 일반 컨테이너의 스펙에는 필드가 없어야 한다.
	if b, _ := json.Marshal(RunSpec{Name: "n"}); strings.Contains(string(b), "GPU") {
		t.Fatalf("zero GPUs is sent to agents: %s", b)
	}
}

func TestRunSpecGPULimits(t *testing.T) {
	get := func(env []string, k string) string {
		v := ""
		for _, e := range env {
			if r, ok := strings.CutPrefix(e, k+"="); ok {
				v = r
			}
		}
		return v
	}
	user := map[string]string{"CUDA_MPS_ACTIVE_THREAD_PERCENTAGE": "100"}
	args, env := RunSpec{Name: "n", Image: "i", GPUs: 2, GPUMemoryMB: 8192, GPUPercent: 25, Env: user}.args(true)
	if got := get(env, "CUDA_MPS_PINNED_DEVICE_MEM_LIMIT"); got != "0=8192M,1=8192M" {
		t.Fatalf("memory limit %q", got)
	}
	if got := get(env, "CUDA_MPS_ACTIVE_THREAD_PERCENTAGE"); got != "25" {
		t.Fatalf("a service variable replaced the limit: %q", got)
	}
	if user["CUDA_MPS_ACTIVE_THREAD_PERCENTAGE"] != "100" {
		t.Fatal("the service's variables were modified")
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"source=" + MPSPipeDir + ",", "source=" + MPSShmDir + ",target=/dev/shm", "-e CUDA_MPS_PIPE_DIRECTORY"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q: %s", want, joined)
		}
	}
	// 제한이 없으면 MPS에 연결하지 않는다.
	args, _ = RunSpec{Name: "n", Image: "i", GPUs: 2}.args(true)
	if strings.Contains(strings.Join(args, " "), "nvidia-mps") {
		t.Fatalf("MPS without limits: %v", args)
	}
}
