//go:build linux

package sysstat

import (
	"os"
	"syscall"
)

func hostCPU() (idle, total uint64, ok bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	return ParseCPU(string(b))
}

func hostMemory() (total, available uint64) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	return ParseMem(string(b))
}

func hostMemoryUsed() (total, used uint64) {
	total, available := hostMemory()
	if total >= available {
		used = total - available
	}
	return total, used
}

// DiskFree는 path가 있는 파일 시스템의 여유 공간이다. 재지 못하면 false.
func DiskFree(path string) (uint64, bool) {
	if path == "" {
		path = "/"
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(path, &fs) != nil {
		return 0, false
	}
	return fs.Bavail * uint64(fs.Bsize), true
}

func hostNet() (rx, tx uint64, ok bool) {
	b, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0, 0, false
	}
	return ParseNetDev(string(b))
}
