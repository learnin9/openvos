package api

import (
	"strconv"
	"strings"
	"time"

	"openvos/internal/telephony"
)

func reportHeaders(scope string) []string {
	if scope == "customer" {
		return []string{"话单ID", "Call-ID", "发起时间", "接听时间", "结束时间", "方向", "主叫", "被叫",
			"客户账户", "呼叫结果", "计费秒数", "客户应收（元）"}
	}
	return []string{"话单ID", "Call-ID", "发起时间", "接听时间", "结束时间", "主叫", "原始被叫", "送出被叫",
		"运营商", "运营商结算账号", "落地中继", "呼叫结果", "计费秒数", "运营商核算成本（元）", "送出主叫"}
}

func reportRow(r telephony.CallRecord, scope string) []string {
	row := []string{strconv.FormatUint(r.ID, 10), r.CallID,
		reportTime(&r.CreatedAt), reportTime(r.AnsweredAt), reportTime(r.EndedAt)}
	result := reportOutcome(r)
	if scope == "customer" {
		direction := "呼出"
		if r.Direction == "inbound" {
			direction = "呼入"
		}
		row = append(row, direction, r.Caller, r.Called, r.Account, result)
		if r.Direction == "inbound" {
			return append(row, "0", "0")
		}
		if r.Charges == nil {
			return append(row, "", "")
		}
		amount, _ := r.Charges.Sale.MarshalText()
		return append(row, strconv.FormatInt(r.Charges.SaleSeconds, 10), string(amount))
	}
	row = append(row, r.Caller, r.Called, r.SentCalled, r.CarrierAccountName,
		r.CarrierAccountNumber, r.Carrier, result)
	if r.Charges == nil {
		return append(row, "", "", r.SentCaller)
	}
	amount, _ := r.Charges.Cost.MarshalText()
	return append(row, strconv.FormatInt(r.Charges.CostSeconds, 10), string(amount), r.SentCaller)
}

func reportOutcome(r telephony.CallRecord) string {
	switch r.EndedBy {
	case "caller":
		return "主叫挂断"
	case "callee":
		return "被叫挂断"
	case "cancelled":
		return "已取消"
	case "failed":
		if r.SIPCode == 480 {
			switch r.FailureReason {
			case "over_limit":
				return "并发已满 480"
			case "offline":
				return "话机离线 480"
			}
		}
		return "未接通 " + strconv.Itoa(int(r.SIPCode))
	}
	if r.AnsweredAt != nil {
		return "已接听"
	}
	return "已收到请求"
}

func reportTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.In(telephony.CallTimeZone).Format("2006-01-02 15:04:05.000")
}

// 阻止外部 SIP 字段或运营配置在电子表格中被解释为公式。
func csvText(value string) string {
	trimmed := strings.TrimSpace(value)
	if (trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0]))) ||
		strings.HasPrefix(value, "\t") || strings.HasPrefix(value, "\r") || strings.HasPrefix(value, "\n") {
		return "'" + value
	}
	return value
}
