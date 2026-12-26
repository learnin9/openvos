//go:build !linux && !windows

package systemstats

import "runtime"

func osVersion() (string, string)          { return runtime.GOOS, "" }
func readCPU() cpuTime                     { return cpuTime{} }
func readLoad() *[3]float64                { return nil }
func readMemory() *capacity                { return nil }
func readDisk() *diskUsage                 { return nil }
func readNetwork() map[string]networkBytes { return nil }
func readResidentMemory() *uint64          { return nil }
