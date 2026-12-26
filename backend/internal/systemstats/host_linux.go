package systemstats

import (
	"math"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func osVersion() (name, kernel string) {
	name = "Linux"
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		for line := range strings.SplitSeq(string(data), "\n") {
			if value, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok && value != "" {
				name = strings.Trim(value, "\"'")
				break
			}
		}
	}
	var info unix.Utsname
	if unix.Uname(&info) == nil {
		kernel = unix.ByteSliceToString(info.Release[:])
	}
	return name, kernel
}

func readCPU() cpuTime {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTime{}
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 9 || fields[0] != "cpu" {
		return cpuTime{}
	}
	var result cpuTime
	// guest 和 guest_nice 已包含在 user、nice 中。
	for i, field := range fields[1:9] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return cpuTime{}
		}
		result.total += value
		if i == 3 || i == 4 {
			result.idle += value
		}
	}
	return result
}

func readLoad() *[3]float64 {
	data, err := os.ReadFile("/proc/loadavg")
	fields := strings.Fields(string(data))
	if err != nil || len(fields) < 3 {
		return nil
	}
	var load [3]float64
	for i := range load {
		value, err := strconv.ParseFloat(fields[i], 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return nil
		}
		load[i] = value
	}
	return &load
}

func kilobytes(data, key string) (uint64, bool) {
	for line := range strings.SplitSeq(data, "\n") {
		if value, ok := strings.CutPrefix(line, key+":"); ok {
			fields := strings.Fields(value)
			if len(fields) != 2 || fields[1] != "kB" {
				return 0, false
			}
			n, err := strconv.ParseUint(fields[0], 10, 64)
			return n * 1024, err == nil
		}
	}
	return 0, false
}

func readMemory() *capacity {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil
	}
	total, ok := kilobytes(string(data), "MemTotal")
	available, availOK := kilobytes(string(data), "MemAvailable")
	if !ok || !availOK || total == 0 || available > total {
		return nil
	}
	return &capacity{Total: total, Used: total - available, Available: available}
}

func readDisk() *diskUsage {
	var stats unix.Statfs_t
	if unix.Statfs("/", &stats) != nil || stats.Blocks == 0 || stats.Bfree > stats.Blocks || stats.Bsize <= 0 {
		return nil
	}
	block := uint64(stats.Bsize)
	if stats.Frsize > 0 {
		block = uint64(stats.Frsize)
	}
	return &diskUsage{Path: "/", capacity: capacity{
		Total: stats.Blocks * block, Used: (stats.Blocks - stats.Bfree) * block, Available: stats.Bavail * block,
	}}
}

func readNetwork() map[string]networkBytes {
	data, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return nil
	}
	result := make(map[string]networkBytes)
	for line := range strings.SplitSeq(string(data), "\n") {
		name, fields, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		values := strings.Fields(fields)
		if !ok || name == "" || name == "lo" || len(values) < 16 {
			continue
		}
		rx, rxErr := strconv.ParseUint(values[0], 10, 64)
		tx, txErr := strconv.ParseUint(values[8], 10, 64)
		if rxErr == nil && txErr == nil {
			result[name] = networkBytes{rx: rx, tx: tx}
		}
	}
	return result
}

func readResidentMemory() *uint64 {
	if data, err := os.ReadFile("/proc/self/status"); err == nil {
		if value, ok := kilobytes(string(data), "VmRSS"); ok {
			return &value
		}
	}
	return nil
}
