//go:build darwin || freebsd

package sysstat

import "syscall"

// CPU, memory and network counters are only read on Linux (procfs) and Windows; on macOS and
// FreeBSD (development machines) they report nothing, but free disk space is real.

func hostCPU() (idle, total uint64, ok bool) { return 0, 0, false }

func hostMemory() (total, available uint64) { return 0, 0 }

func hostMemoryUsed() (total, used uint64) { return 0, 0 }

// DiskFree is the space available to unprivileged users on the file system holding path, or false if it cannot be measured.
func DiskFree(path string) (uint64, bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 0, false
	}
	avail := int64(st.Bavail) // FreeBSD reports a negative number when only reserved space is left
	if avail < 0 {
		avail = 0
	}
	return uint64(avail) * uint64(st.Bsize), true
}

func hostNet() (rx, tx uint64, ok bool) { return 0, 0, false }
