package node

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/turin-dev/aven/internal/sysstat"
)

// 노드의 NVIDIA MPS 데몬이 쓰는 호스트 디렉터리다(docs/self-hosting.md의 aven-nvidia-mps.service가 만든다).
// MPSShmDir은 데몬의 /dev/shm이다. 호스트의 /dev/shm 전체를 컨테이너에 보여 주지 않으려고 따로 둔다.
const (
	MPSPipeDir = "/run/nvidia-mps/pipe"
	MPSShmDir  = "/run/nvidia-mps/shm"
)

// gpuLimits는 VRAM·연산 제한에 필요한 docker 인자와 환경 변수다. 제한이 없으면 비어 있다.
//
// CUDA는 MPS 데몬에 연결하지 못하면 제한 없이 그냥 실행된다. --mount는 (-v와 달리) 호스트 경로가 없으면 실패하고,
// 데몬 유닛은 멈출 때 디렉터리를 지우므로, MPS가 없는 노드에서는 제한이 빠진 채 뜨지 않고 컨테이너 시작이 실패한다.
func (s RunSpec) gpuLimits() ([]string, map[string]string) {
	if s.GPUs == 0 || (s.GPUMemoryMB <= 0 && s.GPUPercent <= 0) {
		return nil, nil
	}
	args := []string{
		"--mount", "type=bind,source=" + MPSPipeDir + ",target=" + MPSPipeDir,
		"--mount", "type=bind,source=" + MPSShmDir + ",target=/dev/shm",
	}
	env := map[string]string{"CUDA_MPS_PIPE_DIRECTORY": MPSPipeDir}
	if s.GPUPercent > 0 {
		env["CUDA_MPS_ACTIVE_THREAD_PERCENTAGE"] = strconv.Itoa(s.GPUPercent)
	}
	if s.GPUMemoryMB > 0 {
		n := s.GPUs
		if n < 0 {
			n = sysstat.MaxGPUs
		}
		limits := make([]string, n)
		for i := range limits {
			limits[i] = fmt.Sprintf("%d=%dM", i, s.GPUMemoryMB)
		}
		env["CUDA_MPS_PINNED_DEVICE_MEM_LIMIT"] = strings.Join(limits, ",")
	}
	return args, env
}
