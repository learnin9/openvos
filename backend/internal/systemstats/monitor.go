package systemstats

import (
	"context"
	"os"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

const Interval = 5 * time.Second

var startedAt = time.Now()

// 由发布脚本通过 Go 链接参数写入 UTC 时间。
var buildTime string

type systemInfo struct {
	Name        string `json:"name"`
	Kernel      string `json:"kernel"`
	Arch        string `json:"arch"`
	Hostname    string `json:"hostname"`
	LogicalCPUs int    `json:"logicalCpus"`
}

type capacity struct {
	Total     uint64 `json:"total"`
	Used      uint64 `json:"used"`
	Available uint64 `json:"available"`
}

type diskUsage struct {
	Path string `json:"path"`
	capacity
}

type networkRate struct {
	Name         string   `json:"name"`
	RxBitsPerSec *float64 `json:"rxBitsPerSec"`
	TxBitsPerSec *float64 `json:"txBitsPerSec"`
}

type processStats struct {
	BuiltAt       *time.Time `json:"builtAt"`
	StartedAt     time.Time  `json:"startedAt"`
	UptimeSeconds int64      `json:"uptimeSeconds"`
	ResidentBytes *uint64    `json:"residentBytes"`
}

type goStats struct {
	Version    string `json:"version"`
	HeapBytes  uint64 `json:"heapBytes"`
	HeapGoal   uint64 `json:"heapGoal"`
	GCCycles   uint64 `json:"gcCycles"`
	Goroutines uint64 `json:"goroutines"`
}

type snapshot struct {
	ObservedAt time.Time     `json:"observedAt"`
	System     systemInfo    `json:"system"`
	CPUPercent *float64      `json:"cpuPercent"`
	Load       *[3]float64   `json:"load"`
	Memory     *capacity     `json:"memory"`
	Disk       *diskUsage    `json:"disk"`
	Network    []networkRate `json:"network"`
	Process    processStats  `json:"process"`
	Go         goStats       `json:"go"`
}

type cpuTime struct{ total, idle uint64 }
type networkBytes struct{ rx, tx uint64 }

type counters struct {
	at      time.Time
	cpu     cpuTime
	network map[string]networkBytes
}

// Monitor 保存一份共享快照。各浏览器读同一份数据，不会触发额外采样。
type Monitor struct {
	latest atomic.Pointer[snapshot]
}

func Start(ctx context.Context) *Monitor {
	m := new(Monitor)
	name, kernel := osVersion()
	host, _ := os.Hostname()
	info := systemInfo{Name: name, Kernel: kernel, Arch: runtime.GOARCH, Hostname: host, LogicalCPUs: runtime.NumCPU()}
	var built *time.Time
	if t, err := time.Parse(time.RFC3339, buildTime); err == nil {
		built = &t
	}
	var previous counters
	collect := func() {
		now := counters{at: time.Now(), cpu: readCPU(), network: readNetwork()}
		m.latest.Store(&snapshot{
			ObservedAt: now.at, System: info, CPUPercent: cpuUsage(previous.cpu, now.cpu),
			Load: readLoad(), Memory: readMemory(), Disk: readDisk(),
			Network: networkRates(previous, now),
			Process: processStats{BuiltAt: built, StartedAt: startedAt,
				UptimeSeconds: int64(now.at.Sub(startedAt) / time.Second), ResidentBytes: readResidentMemory()},
			Go: readGoStats(),
		})
		previous = now
	}
	go func() {
		ticker := time.NewTicker(Interval)
		defer ticker.Stop()
		collect()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				collect()
			}
		}
	}()
	return m
}

func (m *Monitor) Snapshot() (*snapshot, bool) {
	if m == nil {
		return nil, false
	}
	sample := m.latest.Load()
	return sample, sample != nil && time.Since(sample.ObservedAt) < 3*Interval
}

func cpuUsage(before, now cpuTime) *float64 {
	if before.total == 0 || now.total <= before.total || now.idle < before.idle {
		return nil
	}
	total, idle := now.total-before.total, now.idle-before.idle
	if idle > total {
		return nil
	}
	percent := 100 * float64(total-idle) / float64(total)
	return &percent
}

func bitsPerSecond(before, now uint64, elapsed float64) *float64 {
	if now < before || elapsed <= 0 {
		return nil
	}
	value := float64(now-before) * 8 / elapsed
	return &value
}

func networkRates(before, now counters) []networkRate {
	if now.network == nil {
		return nil
	}
	elapsed := now.at.Sub(before.at).Seconds()
	rates := make([]networkRate, 0, len(now.network))
	for name, current := range now.network {
		rate := networkRate{Name: name}
		if old, ok := before.network[name]; ok {
			rate.RxBitsPerSec = bitsPerSecond(old.rx, current.rx, elapsed)
			rate.TxBitsPerSec = bitsPerSecond(old.tx, current.tx, elapsed)
		}
		rates = append(rates, rate)
	}
	slices.SortFunc(rates, func(a, b networkRate) int { return strings.Compare(a.Name, b.Name) })
	return rates
}

func readGoStats() goStats {
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/heap/goal:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
		{Name: "/sched/goroutines:goroutines"},
	}
	metrics.Read(samples)
	return goStats{
		Version: runtime.Version(), HeapBytes: samples[0].Value.Uint64(), HeapGoal: samples[1].Value.Uint64(),
		GCCycles: samples[2].Value.Uint64(), Goroutines: samples[3].Value.Uint64(),
	}
}
