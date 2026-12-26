package systemstats

import (
	"fmt"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	getSystemTimes       = kernel32.NewProc("GetSystemTimes")
	globalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	getProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
)

func osVersion() (name, kernel string) {
	version := windows.RtlGetVersion()
	return "Windows", fmt.Sprintf("%d.%d.%d", version.MajorVersion, version.MinorVersion, version.BuildNumber)
}

func readCPU() cpuTime {
	var idle, kernel, user windows.Filetime
	ok, _, _ := getSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if ok == 0 {
		return cpuTime{}
	}
	ticks := func(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
	// Windows 的内核用时已包含空闲用时。
	return cpuTime{total: ticks(kernel) + ticks(user), idle: ticks(idle)}
}

func readLoad() *[3]float64 { return nil }

type memoryStatus struct {
	length, load                 uint32
	totalPhysical, availPhysical uint64
	totalPageFile, availPageFile uint64
	totalVirtual, availVirtual   uint64
	availExtendedVirtual         uint64
}

func readMemory() *capacity {
	var stats memoryStatus
	stats.length = uint32(unsafe.Sizeof(stats))
	ok, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&stats)))
	if ok == 0 || stats.totalPhysical == 0 || stats.availPhysical > stats.totalPhysical {
		return nil
	}
	return &capacity{Total: stats.totalPhysical, Used: stats.totalPhysical - stats.availPhysical, Available: stats.availPhysical}
}

func readDisk() *diskUsage {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil
	}
	path := filepath.VolumeName(dir) + `\`
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	var available, total, free uint64
	if windows.GetDiskFreeSpaceEx(name, &available, &total, &free) != nil || total == 0 || free > total {
		return nil
	}
	return &diskUsage{Path: path, capacity: capacity{Total: total, Used: total - free, Available: available}}
}

func readNetwork() map[string]networkBytes {
	var table *windows.MibIfTable2
	if windows.GetIfTable2Ex(windows.MibIfTableNormal, &table) != nil {
		return nil
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	result := make(map[string]networkBytes)
	for _, row := range unsafe.Slice(&table.Table[0], int(table.NumEntries)) {
		if row.Type == windows.IF_TYPE_SOFTWARE_LOOPBACK || row.OperStatus != windows.IfOperStatusUp {
			continue
		}
		name := windows.UTF16ToString(row.Alias[:])
		if name != "" {
			result[name] = networkBytes{rx: row.InOctets, tx: row.OutOctets}
		}
	}
	return result
}

type processMemoryCounters struct {
	size, pageFaults                 uint32
	peakWorkingSet, workingSet       uintptr
	peakPagedPool, pagedPool         uintptr
	peakNonPagedPool, nonPagedPool   uintptr
	pagefileUsage, peakPagefileUsage uintptr
}

func readResidentMemory() *uint64 {
	var stats processMemoryCounters
	stats.size = uint32(unsafe.Sizeof(stats))
	ok, _, _ := getProcessMemoryInfo.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&stats)), uintptr(stats.size))
	if ok == 0 {
		return nil
	}
	value := uint64(stats.workingSet)
	return &value
}
