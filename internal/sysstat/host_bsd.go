//go:build darwin || freebsd

package sysstat

import "syscall"

// CPU, memory and network counters are only read on Linux (procfs) and Windows; on macOS and
// FreeBSD (development machines) they report nothing, but free disk space is real.

func hostCPU() (idle, total uint64, ok bool) { return 0, 0, false }

func hostMemory() (total, available uint64) { return 0, 0 }

func hostMemoryUsed() (total, used uint64) { return 0, 0 }

// DiskFreeBytes is the space available to unprivileged users on the file system holding path.
func DiskFreeBytes(path string) uint64 {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 0
	}
	return uint64(st.Bavail) * uint64(st.Bsize)
}

func hostNet() (rx, tx uint64, ok bool) { return 0, 0, false }
