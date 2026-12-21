package billing

import (
	"encoding/json"
	"math"
	"testing"
)

func TestCreditLimit(t *testing.T) {
	first, next := Money(500000), Money(10000)
	rates := Rate{FirstSeconds: 1, NextSeconds: 1, FirstPrice: &first, NextPrice: &next}
	if !rates.CanStart(-1500000, 2000000) || rates.CanStart(-1500001, 2000000) {
		t.Fatal("余额加欠费额度必须足以支付完整首段")
	}
	if !rates.CanStart(math.MaxInt64, 1) || rates.CanStart(math.MinInt64, 1) || rates.CanStart(0, -1) {
		t.Fatal("极值余额或非法授信判断错误")
	}
	first = 0
	if rates.CanStart(-2000000, 2000000) {
		t.Fatal("首段为零且续段收费时，仍需有可用额度")
	}
	next = 0
	if !rates.CanStart(-2000001, 2000000) {
		t.Fatal("达到欠费额度的账户应允许零价呼出")
	}
	if b, err := json.Marshal(Money(math.MinInt64)); err != nil || string(b) != `"-9223372036854.775808"` {
		t.Fatalf("最小余额序列化错误，%s，%v", b, err)
	}
}

func TestMoney(t *testing.T) {
	for _, tc := range []struct {
		input  string
		micros Money
		output string
	}{
		{`"0"`, 0, `"0"`},
		{`"0.000001"`, 1, `"0.000001"`},
		{`"0.100000"`, 100000, `"0.1"`},
		{`"999999.999999"`, 999999999999, `"999999.999999"`},
	} {
		var m Money
		if err := json.Unmarshal([]byte(tc.input), &m); err != nil || m != tc.micros {
			t.Fatalf("金额 %s 解析为 %d，%v", tc.input, m, err)
		}
		if b, err := json.Marshal(m); err != nil || string(b) != tc.output {
			t.Fatalf("金额 %d 输出为 %s，%v", m, b, err)
		}
	}
	for _, bad := range []string{`""`, `"-1"`, `"1.0000001"`, `"1e3"`, `"1000000"`, `0.1`} {
		var m Money
		if json.Unmarshal([]byte(bad), &m) == nil {
			t.Errorf("不应接受 %s", bad)
		}
	}
	if b, err := json.Marshal(Money(-100001)); err != nil || string(b) != `"-0.100001"` {
		t.Errorf("负毛利输出为 %s，%v", b, err)
	}
}

func TestChargeBoundaries(t *testing.T) {
	first, next := Money(100000), Money(10000)
	r := Rate{GroupID: 1, FirstSeconds: 60, FirstPrice: &first, NextSeconds: 6, NextPrice: &next}
	for _, tc := range []struct {
		ms      uint32
		seconds int64
		amount  Money
	}{
		{0, 0, 0}, {1, 60, 100000}, {60000, 60, 100000}, {60001, 66, 110000},
		{66000, 66, 110000}, {67000, 72, 120000},
	} {
		c := r.calculate(tc.ms)
		if c.Seconds != tc.seconds || c.Amount != tc.amount {
			t.Errorf("%d 毫秒得到 %+v", tc.ms, c)
		}
	}
}

func TestRateRequiresExplicitPrices(t *testing.T) {
	zero := Money(0)
	r := Rate{GroupID: 1, FirstSeconds: 1, NextSeconds: 1, FirstPrice: &zero}
	if r.validate() == nil {
		t.Fatal("未填续段金额应拒绝")
	}
	r.NextPrice = &zero
	if r.validate() != nil || r.calculate(60001).Amount != 0 {
		t.Fatal("应允许明确零价")
	}
	r.CallerPrefix = "10%"
	if r.validate() == nil {
		t.Fatal("不允许通配符前缀")
	}
	r.CallerPrefix = "001"
	r.NextSeconds = 0
	if r.validate() == nil {
		t.Fatal("不允许零秒计费段")
	}
}
