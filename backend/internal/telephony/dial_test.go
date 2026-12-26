package telephony

import (
	"strings"
	"testing"
)

func TestDialRules(t *testing.T) {
	for _, tc := range []struct{ raw, number, want string }{
		{"", "001", "001"},
		{"*:0086*\n0:0\n010:025", "01012345678", "02512345678"},
		{"025:", "02584316146", "84316146"},
		{"*:025*", "117", "025117"},
		{"025*:010", "02584316146", "010"},
		{"*:12345678", "010123", "12345678"},
		{"0??8431:8431", "02584316146", "84316146"},
		{"0134:$$$", "0134263", "013263"},
		{"13E9:8613", "13800000001", "8613800000001"},
		{"13E9:8613", "1380000000", "1380000000"},
		{"010G7:025", "01012345678", "02512345678"},
		{"010G7:025", "0101234567", "0101234567"},
		{"1L2:8", "12", "82"},
		{"1L2:8", "123", "123"},
		{"1?:4\n12:9", "1234", "434"},
		{"9:\n8:", "981", "81"},
		{"*:00*\n1E0:7", "1", "7"},
	} {
		got, err := PreviewDial(tc.raw, tc.number)
		if err != nil || got.Number != tc.want {
			t.Errorf("%q 规整 %q 得到 %q，期望 %q，错误 %v", tc.raw, tc.number, got.Number, tc.want, err)
		}
	}
}

func TestRejectInvalidDialRules(t *testing.T) {
	for _, raw := range []string{"9", "9:1\n9:2", "*:", "*:1?", "9:$$", "0:1;2", "*:1-9", "13E64:1", "0L0:9", "1G63:9", "9:1|2", "9::", "?E:9", "9:1\r\nFrom: a"} {
		if err := (&DialPlan{InCalled: raw}).validate("phone"); err == nil {
			t.Errorf("应拒绝 %q", raw)
		}
	}
	if _, err := PreviewDial("9:", "9"); err == nil {
		t.Error("不允许删空")
	}
	if _, err := PreviewDial("*:8*", strings.Repeat("1", 64)); err == nil {
		t.Error("不允许超过 64 位")
	}
	if err := (&DialPlan{BillExtension: true}).validate("customer"); err == nil {
		t.Error("话机计费要求明确开启映射")
	}
	if err := (&DialPlan{CustomerOutbound: true}).validate("carrier"); err == nil {
		t.Error("运营商不可发起客户呼出")
	}
}

func TestPreviewDial(t *testing.T) {
	for _, tc := range []struct {
		rules, number string
		want          DialResult
	}{
		{"*:0086*\r\n\r\n  010:025  \r\n0:0", "010123", DialResult{"025123", 3, "010:025"}},
		{"1?:4\n12:9", "1234", DialResult{"434", 1, "1?:4"}},
		{"9:\n8:", "98001", DialResult{"8001", 1, "9:"}},
		{"0:0", "012", DialResult{"012", 1, "0:0"}},
		{"9:", "001", DialResult{Number: "001"}},
		{"", "001", DialResult{Number: "001"}},
		{"*:0086*", "", DialResult{}},
	} {
		got, err := PreviewDial(tc.rules, tc.number)
		if err != nil || got != tc.want {
			t.Errorf("规则 %q 试验 %q 得到 %+v，期望 %+v，错误 %v", tc.rules, tc.number, got, tc.want, err)
		}
	}
}

func TestDialRuleErrors(t *testing.T) {
	for _, tc := range []struct{ rules, number, message string }{
		{"", "12a", "1 至 64 位数字"},
		{"\n9：", "", "第 2 行格式无效"},
		{"9:\n\n9:1", "", "第 3 行与第 1 行的匹配条件重复"},
		{"*:1*\n9:", "9", "第 2 行会删空号码"},
		{"*:8*", strings.Repeat("1", 64), "超过 64 位"},
		{strings.Repeat(" ", 1537), "", "1536 字节"},
	} {
		if _, err := PreviewDial(tc.rules, tc.number); err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("期望错误包含 %q，得到 %v", tc.message, err)
		}
	}
	if err := (&DialPlan{OutCalled: "\n9"}).validate("carrier"); err == nil || !strings.Contains(err.Error(), "送出被叫 · 第 2 行") {
		t.Errorf("应指明规则组和行号，得到 %v", err)
	}
}
