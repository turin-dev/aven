package sysstat

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// CPUSocket은 물리 CPU(소켓) 하나와 거기 속한 온라인 논리 CPU다.
type CPUSocket struct {
	ID      int    `json:"id"`      // 커널의 physical_package_id(0부터 이어지지 않을 수 있다)
	CPUs    string `json:"cpus"`    // docker --cpuset-cpus 형식(예: "0-5,12-17")
	Cores   int    `json:"cores"`   // 물리 코어 수
	Threads int    `json:"threads"` // 논리 CPU 수
}

const cpuSysfs = "/sys/devices/system/cpu"

// CPUSockets는 이 호스트의 소켓 목록이다(ID 순). 알 수 없으면 nil이다(Linux가 아니거나 토폴로지가 없는 VM).
func CPUSockets() []CPUSocket { return readCPUSockets(cpuSysfs) }

// CPUSetForSocket은 이 호스트에서 소켓 id에 속한 논리 CPU 목록이다.
func CPUSetForSocket(id int) (string, error) { return cpuSetForSocket(CPUSockets(), id) }

func cpuSetForSocket(sockets []CPUSocket, id int) (string, error) {
	ids := make([]string, 0, len(sockets))
	for _, s := range sockets {
		if s.ID == id {
			return s.CPUs, nil
		}
		ids = append(ids, strconv.Itoa(s.ID))
	}
	if len(ids) == 0 {
		return "", fmt.Errorf("cpu_socket %d: this node does not report its CPU sockets", id)
	}
	return "", fmt.Errorf("cpu_socket %d does not exist on this node (sockets: %s)", id, strings.Join(ids, ", "))
}

func readCPUSockets(root string) []CPUSocket {
	dirs, _ := filepath.Glob(filepath.Join(root, "cpu[0-9]*"))
	cpus, cores := map[int][]int{}, map[int]map[string]bool{}
	for _, dir := range dirs {
		n, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(dir), "cpu"))
		if err != nil {
			continue
		}
		read := func(name string) (string, bool) {
			b, err := os.ReadFile(filepath.Join(dir, "topology", name))
			return strings.TrimSpace(string(b)), err == nil
		}
		raw, ok := read("physical_package_id")
		if !ok { // 오프라인 CPU에는 topology가 없다
			continue
		}
		id, err := strconv.Atoi(raw)
		if err != nil || id < 0 { // -1: 펌웨어가 소켓을 알려 주지 않는다
			return nil
		}
		cpus[id] = append(cpus[id], n)
		// core_id는 die마다 다시 시작할 수 있어, 같은 코어의 스레드 목록으로 코어를 구분한다.
		core, ok := read("thread_siblings_list")
		if !ok {
			core = strconv.Itoa(n)
		}
		if cores[id] == nil {
			cores[id] = map[string]bool{}
		}
		cores[id][core] = true
	}
	var out []CPUSocket
	for id, list := range cpus {
		sort.Ints(list)
		out = append(out, CPUSocket{ID: id, CPUs: formatCPUList(list), Cores: len(cores[id]), Threads: len(list)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// formatCPUList는 정렬된 CPU 번호를 커널 cpulist 형식으로 줄인다.
func formatCPUList(list []int) string {
	var parts []string
	for i := 0; i < len(list); {
		j := i
		for j+1 < len(list) && list[j+1] == list[j]+1 {
			j++
		}
		if i == j {
			parts = append(parts, strconv.Itoa(list[i]))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d", list[i], list[j]))
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}

// ParseCPUList는 "0-5,12" 같은 CPU 목록을 정렬된 번호로 푼다. 겹치는 번호는 한 번만 센다.
func ParseCPUList(s string) ([]int, error) {
	seen := map[int]bool{}
	for _, part := range strings.Split(s, ",") {
		from, to, isRange := strings.Cut(strings.TrimSpace(part), "-")
		a, err := strconv.ParseUint(from, 10, 16)
		b := a
		if err == nil && isRange {
			b, err = strconv.ParseUint(to, 10, 16)
		}
		if err != nil || b < a {
			return nil, fmt.Errorf("invalid CPU list %q (use CPU numbers such as 0-5,12-17)", s)
		}
		for n := a; n <= b; n++ {
			seen[int(n)] = true
		}
	}
	out := make([]int, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Ints(out)
	return out, nil
}

// NormalizeCPUList는 CPU 목록을 검사해 표준 형식으로 바꾼다. sockets에 없는 CPU는 거부한다. 빈 값은 그대로 둔다.
func NormalizeCPUList(s string, sockets []CPUSocket) (string, error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}
	list, err := ParseCPUList(s)
	if err != nil {
		return "", err
	}
	have := map[int]bool{}
	for _, sock := range sockets {
		cpus, _ := ParseCPUList(sock.CPUs)
		for _, n := range cpus {
			have[n] = true
		}
	}
	for _, n := range list {
		if !have[n] {
			return "", fmt.Errorf("this node has no CPU %d", n)
		}
	}
	return formatCPUList(list), nil
}
