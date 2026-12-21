package report

import (
	"slices"
	"testing"
	"time"

	"openvos/internal/telephony"
)

func TestChangedMinutes(t *testing.T) {
	hour := time.Date(2024, 2, 29, 15, 0, 0, 0, time.UTC)
	at := func(n int) time.Time { return hour.Add(time.Duration(n) * time.Minute) }
	j := job{hour: hour, marks: []telephony.ReportMark{
		{Minute: at(59)}, {Minute: at(1)}, {Minute: at(1), Slot: 1}, {Minute: at(2)},
	}}
	// 北京时间三月一日零点五十九分仍按变化分钟发布，凌晨一点起整小时重算。
	parts, compact := j.spans(at(119))
	if compact || !slices.Equal(parts, []span{{at(1), at(3)}, {at(59), at(60)}}) {
		t.Fatalf("分散分钟的合并不正确 %+v", parts)
	}
	parts, compact = j.spans(at(120))
	if !compact || !slices.Equal(parts, []span{{hour, at(60)}}) {
		t.Fatalf("跨日压缩错误 %+v", parts)
	}
}

func TestCurrentHourRebuild(t *testing.T) {
	hour := time.Date(2024, 12, 31, 16, 0, 0, 0, time.UTC)
	cutoff := hour.Add(4 * time.Minute)
	for _, slot := range []uint8{history, daily, manual} {
		j := job{hour: hour, marks: []telephony.ReportMark{{Minute: hour, Slot: slot}}}
		parts, compact := j.spans(cutoff)
		if compact || !slices.Equal(parts, []span{{hour, cutoff}}) {
			t.Errorf("不得计入当前未完成的分钟 %+v", parts)
		}
	}
}
