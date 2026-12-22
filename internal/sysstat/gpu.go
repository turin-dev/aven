package sysstat

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// GPU는 노드에 꽂힌 NVIDIA GPU 하나다.
type GPU struct {
	Name     string `json:"name"`
	MemoryMB int64  `json:"memory_mb"` // 0이면 모름(드라이버 정보만 읽었거나 통합 메모리)
}

// GPUAll은 노드의 모든 GPU를 뜻하는 개수 값이고, MaxGPUs는 개수로 정할 때의 상한이다.
const (
	GPUAll  = -1
	MaxGPUs = 16
	// GPU 하나당 VRAM 상한(MiB)의 범위
	MinGPUMemoryMB = 256
	MaxGPUMemoryMB = 1 << 20
)

const (
	gpuCacheTTL     = time.Minute
	gpuProbeTimeout = 5 * time.Second
	gpuProcDir      = "/proc/driver/nvidia/gpus"
)

var gpuCache struct {
	sync.Mutex
	at   time.Time
	gpus []GPU
}

// GPUs는 이 호스트의 NVIDIA GPU 목록이다(1분 캐시). 찾지 못하면 비어 있다.
// nvidia-smi를 먼저 쓰고, 없으면(예: aven-server가 컨테이너 안에서 돈다) 커널 드라이버의 /proc 정보로 모델만 읽는다.
func GPUs(ctx context.Context) []GPU {
	gpuCache.Lock()
	defer gpuCache.Unlock()
	if !gpuCache.at.IsZero() && time.Since(gpuCache.at) < gpuCacheTTL {
		return gpuCache.gpus
	}
	// 요청이 끊겨도 빈 결과를 캐시하지 않게 호출자의 취소와 분리한다.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gpuProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits")
	cmd.WaitDelay = time.Second
	var gpus []GPU
	if out, err := cmd.Output(); err == nil {
		gpus = ParseNvidiaSMI(string(out))
	}
	if len(gpus) == 0 {
		gpus = procGPUs(gpuProcDir)
	}
	gpuCache.at, gpuCache.gpus = time.Now(), gpus
	return gpus
}

// ParseNvidiaSMI는 `nvidia-smi --query-gpu=name,memory.total --format=csv,noheader,nounits` 출력을 읽는다.
func ParseNvidiaSMI(out string) []GPU {
	var gpus []GPU
	for _, line := range strings.Split(out, "\n") {
		i := strings.LastIndexByte(line, ',')
		if i < 0 {
			continue // 빈 줄, "No devices were found" 같은 안내
		}
		name := strings.TrimSpace(line[:i])
		if name == "" {
			continue
		}
		mem, err := strconv.ParseInt(strings.TrimSpace(line[i+1:]), 10, 64) // 통합 메모리 GPU는 "[N/A]"
		if err != nil || mem < 0 {
			mem = 0
		}
		gpus = append(gpus, GPU{Name: name, MemoryMB: mem})
	}
	return gpus
}

// procGPUs는 드라이버가 GPU마다 만드는 <dir>/<PCI 주소>/information에서 모델을 읽는다.
func procGPUs(dir string) []GPU {
	files, _ := filepath.Glob(filepath.Join(dir, "*", "information"))
	sort.Strings(files)
	var gpus []GPU
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		g := GPU{Name: "NVIDIA GPU"}
		for _, line := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "Model" && strings.TrimSpace(v) != "" {
				g.Name = strings.TrimSpace(v)
			}
		}
		gpus = append(gpus, g)
	}
	return gpus
}
