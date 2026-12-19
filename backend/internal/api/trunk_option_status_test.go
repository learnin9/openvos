package api

import (
	"testing"
	"time"

	"openvos/internal/telephony"
)

func TestTrunkOptionStatusExpiresAndIgnoresOlderProbes(t *testing.T) {
	now := time.Now()
	results := trunkOptionResults{samples: make(map[trunkOptionKey]trunkOptionSample)}
	trunk := telephony.Trunk{
		ID: 1, SourceIP: "192.0.2.1", SourcePort: 5061, SourceProto: "udp",
		GatewayIP: "192.0.2.2", GatewayPort: 5060, GatewayProto: "tcp", AllowSend: true,
	}
	source := trunkOptionKey{uri: "sip:192.0.2.1:5061;transport=udp", inbound: true}
	target := trunkOptionKey{uri: "sip:192.0.2.2:5060;transport=tcp"}
	results.record(source, trunkOptionSample{at: now, state: "ok"})
	results.record(target, trunkOptionSample{at: now, startedAt: now.Unix(), state: "ok"})
	results.record(target, trunkOptionSample{at: now.Add(time.Second), startedAt: now.Unix() - 30, state: "failed"})
	snapshot := func(at time.Time) trunkOptionStatus { return results.status([]telephony.Trunk{trunk}, at)["1"] }
	if got := snapshot(now.Add(time.Second)); got != (trunkOptionStatus{Inbound: "ok", Outbound: "ok"}) {
		t.Fatalf("较早探测的失败覆盖了更新的成功结果，%+v", got)
	}
	trunk.GatewayPort++
	if got := snapshot(now.Add(time.Second)); got != (trunkOptionStatus{Inbound: "ok"}) {
		t.Fatalf("新地址沿用了旧地址的探测结果，%+v", got)
	}
	trunk.GatewayPort--
	if got := snapshot(now.Add(trunkOptionLifetime)); got != (trunkOptionStatus{}) {
		t.Fatalf("过期结果仍然可见，%+v", got)
	}
}
