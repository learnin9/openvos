package telephony

import (
	"testing"
	"time"

	"openvos/internal/billing"
)

func TestCallRating(t *testing.T) {
	sale, cost := billing.Money(12000), billing.Money(50000)
	rates := billing.RatePair{
		Sale: billing.MatchedRate{Rate: billing.Rate{FirstSeconds: 6, NextSeconds: 6, FirstPrice: &sale, NextPrice: &sale}},
		Cost: billing.MatchedRate{Rate: billing.Rate{FirstSeconds: 60, NextSeconds: 60, FirstPrice: &cost, NextPrice: &cost}},
	}
	answer := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		duration   time.Duration
		answered   bool
		endBy      string
		rates      *billing.RatePair
		wantSale   billing.Money
		wantCost   billing.Money
		wantProfit billing.Money
		wantIssue  string
	}{
		{name: "独立取整", duration: 60*time.Second + time.Millisecond, answered: true, endBy: "callee",
			rates: &rates, wantSale: 132000, wantCost: 100000, wantProfit: 32000},
		{name: "同毫秒接听及挂断", answered: true, endBy: "caller",
			rates: &rates, wantSale: 12000, wantCost: 50000, wantProfit: -38000},
		{name: "取消", endBy: "cancelled"},
		{name: "挂断早于应答", duration: -time.Millisecond, answered: true, endBy: "caller",
			rates: &rates, wantIssue: "应答和结束时间异常，需核对信令"},
		{name: "历史费率缺失", duration: time.Second, answered: true, endBy: "caller",
			wantIssue: "这通呼叫缺少发起时的费率"},
		{name: "运营商计费段损坏", duration: time.Second, answered: true, endBy: "caller",
			rates: &billing.RatePair{Sale: rates.Sale, DebitCarrier: true}, wantIssue: "通话费率快照无效，需核对计费段和金额"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			end := answer.Add(tc.duration)
			row := CallRecord{Direction: "outbound", EndedAt: &end, EndedBy: tc.endBy, RateSnapshot: tc.rates}
			if tc.answered {
				row.AnsweredAt = &answer
			}
			fields := map[string]any{}
			row.rateCall(fields)
			if fields["pricing_issue"] != tc.wantIssue {
				t.Fatalf("核算说明错误，得到 %v", fields)
			}
			if tc.wantIssue != "" {
				if _, ok := fields["charge_sale"]; ok {
					t.Fatalf("异常记录产生费用，得到 %v", fields)
				}
				return
			}
			if fields["charge_sale"] != tc.wantSale || fields["charge_cost"] != tc.wantCost || fields["charge_profit"] != tc.wantProfit {
				t.Fatalf("金额错误，得到 %v", fields)
			}
		})
	}
	fields := map[string]any{}
	CallRecord{EndedAt: &answer, EndedBy: "callee", RateSnapshot: &rates}.rateCall(fields)
	if len(fields) != 0 {
		t.Fatalf("应等到接听事件后再算费，得到 %v", fields)
	}
}
