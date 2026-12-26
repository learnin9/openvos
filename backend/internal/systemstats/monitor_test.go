package systemstats

import (
	"testing"
	"time"
)

func TestCPUUsage(t *testing.T) {
	for _, tt := range []struct {
		name        string
		before, now cpuTime
		want        float64
		valid       bool
	}{
		{"首帧", cpuTime{}, cpuTime{100, 60}, 0, false},
		{"采样间隔", cpuTime{100, 60}, cpuTime{200, 135}, 25, true},
		{"空闲", cpuTime{100, 60}, cpuTime{200, 160}, 0, true},
		{"计数重置", cpuTime{100, 60}, cpuTime{20, 15}, 0, false},
		{"空闲计数回退", cpuTime{100, 60}, cpuTime{130, 50}, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := cpuUsage(tt.before, tt.now)
			if (got != nil) != tt.valid || got != nil && *got != tt.want {
				t.Fatalf("cpuUsage = %v，期望可用=%v，值=%v", got, tt.valid, tt.want)
			}
		})
	}
}

func TestNetworkRates(t *testing.T) {
	start := time.Now()
	before := counters{at: start, network: map[string]networkBytes{
		"eth0": {rx: 10_000, tx: 20_000},
		"eth1": {rx: 30_000, tx: 40_000},
	}}
	now := counters{at: start.Add(4 * time.Second), network: map[string]networkBytes{
		"eth0": {rx: 12_000, tx: 10},
		"eth2": {rx: 200, tx: 10},
	}}
	got := networkRates(before, now)
	if len(got) != 2 || got[0].Name != "eth0" || got[1].Name != "eth2" ||
		got[0].RxBitsPerSec == nil || *got[0].RxBitsPerSec != 4000 || got[0].TxBitsPerSec != nil ||
		got[1].RxBitsPerSec != nil || got[1].TxBitsPerSec != nil {
		t.Fatalf("网卡应按实际间隔换算，计数回退或没有前次采样时不应给出速率，%+v", got)
	}
}
