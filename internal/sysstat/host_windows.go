//go:build windows

package sysstat

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32HostStats             = windows.NewLazySystemDLL("kernel32.dll")
	getSystemTimesHostStats       = kernel32HostStats.NewProc("GetSystemTimes")
	globalMemoryStatusExHostStats = kernel32HostStats.NewProc("GlobalMemoryStatusEx")
)

type windowsFiletime struct {
	LowDateTime  uint32
	HighDateTime uint32
}

func filetimeValue(f windowsFiletime) uint64 {
	return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime)
}

func hostCPU() (idle, total uint64, ok bool) {
	var idleTime, kernelTime, userTime windowsFiletime
	r, _, _ := getSystemTimesHostStats.Call(
		uintptr(unsafe.Pointer(&idleTime)),
		uintptr(unsafe.Pointer(&kernelTime)),
		uintptr(unsafe.Pointer(&userTime)),
	)
	if r == 0 {
		return 0, 0, false
	}
	idle = filetimeValue(idleTime)
	total = filetimeValue(kernelTime) + filetimeValue(userTime)
	return idle, total, true
}

type windowsMemoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func hostMemory() (total, available uint64) {
	var status windowsMemoryStatusEx
	status.Length = uint32(unsafe.Sizeof(status))
	r, _, _ := globalMemoryStatusExHostStats.Call(uintptr(unsafe.Pointer(&status)))
	if r == 0 {
		return 0, 0
	}
	return status.TotalPhys, status.AvailPhys
}

func hostMemoryUsed() (total, used uint64) {
	total, available := hostMemory()
	if total >= available {
		used = total - available
	}
	return total, used
}

// DiskFree는 path가 있는 볼륨의 여유 공간이다. 재지 못하면 false.
func DiskFree(path string) (uint64, bool) {
	if path == "" {
		path = "."
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	var available, total, free uint64
	if windows.GetDiskFreeSpaceEx(name, &available, &total, &free) != nil {
		return 0, false
	}
	return available, true
}

// Bits of MIB_IF_ROW2.InterfaceAndOperStatusFlags. Loopback, VPN tunnels and Hyper-V switches are not hardware
// interfaces, and the filter drivers listed on top of a NIC are marked as filters, so no byte is counted twice.
const (
	ifHardware = 1 << 0
	ifFilter   = 1 << 1
)

func hostNet() (rx, tx uint64, ok bool) {
	var table *windows.MibIfTable2
	if windows.GetIfTable2Ex(windows.MibIfEntryNormal, &table) != nil || table == nil {
		return 0, 0, false
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	rows := unsafe.Slice(&table.Table[0], table.NumEntries)
	for i := range rows {
		row := &rows[i]
		if row.InterfaceAndOperStatusFlags&(ifHardware|ifFilter) != ifHardware {
			continue
		}
		rx += row.InOctets
		tx += row.OutOctets
		ok = true
	}
	return rx, tx, ok
}
