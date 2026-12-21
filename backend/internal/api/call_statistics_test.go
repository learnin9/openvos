package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"openvos/internal/billing"
	"openvos/internal/config"
	"openvos/internal/telephony"
)

func TestReportParameters(t *testing.T) {
	base := "/?startDate=2024-02-29&endDate=2024-03-01"
	for _, item := range []struct {
		query      string
		detail, ok bool
	}{
		{base + "&group=day", false, true},
		{base + "&group=customer&customer=ABC&carrierAccount=12", false, true},
		{base + "&group=hour", true, false},
		{base + "&group=day&status=other", true, false},
		{base + "&group=customer&status=review", true, true},
		{base + "&group=hour&key=2024-03-01+00:00", true, true},
		{base + "&group=carrier&direction=inbound", false, false},
		{base + "&group=pair&carrierAccount=0", false, false},
		{base + "&group=trunk&direction=unknown", false, false},
		{base + "&group=invalid", false, false},
		{"/?group=day&startDate=2023-02-29&endDate=2023-03-01", false, false},
		{"/?group=day&startDate=2023-03-03&endDate=2023-03-01", false, false},
		{"/?group=month&startDate=2023-01-01&endDate=2024-12-31", false, false},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", item.query, nil)
		if _, err := parseReportQuery(c, item.detail); (err == nil) != item.ok {
			t.Errorf("%s: %v", item.query, err)
		}
	}
}

// 仅在一次性管理端测试容器中执行，跨北京时间月界混合热表、归档和迟到事件。
func TestCallStatistics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	if !*integration {
		t.Skip("需要隔离的 MariaDB")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Load("/tmp/openvos.toml")
	must(err)
	db, err := cfg.Connect()
	must(err)
	pool, err := db.DB()
	must(err)
	defer pool.Close()
	at := time.Date(2024, 2, 29, 15, 59, 59, 999000000, time.UTC)
	end := at.Add(1500 * time.Millisecond)
	carrierID := uint64(19)
	call := func(when time.Time) telephony.CallRecord {
		return telephony.CallRecord{CreatedAt: when, Account: "report-test", Carrier: "report-trunk",
			Direction: "outbound", CarrierAccountID: &carrierID, CallID: "report"}
	}
	row := call(at)
	row.AnsweredAt, row.EndedAt, row.RatedAt, row.EndedBy, row.SIPCode = &at, &end, &end, "caller", 200
	row.Charges = &telephony.CallCharges{Sale: 1, Cost: 3, Profit: -2, SaleSeconds: 6, CostSeconds: 60}
	must(db.Create(&row).Error)
	must(db.Create(&billing.CallDebit{CallRecordID: row.ID, AccountID: 1, Amount: 1}).Error)
	must(db.Create(&billing.CarrierDebit{CallRecordID: row.ID, AccountID: carrierID, Amount: 3}).Error)
	_, err = telephony.ArchiveCalls(db, at.Add(time.Millisecond))
	must(err)
	// 未绑定的旧话单有成本、无扣款，同毫秒挂断也算一次已应答。
	row = call(end)
	row.CarrierAccountID = nil
	row.AnsweredAt, row.EndedAt, row.RatedAt, row.EndedBy, row.SIPCode = &end, &end, &end, "callee", 200
	row.Charges = &telephony.CallCharges{Sale: 0, Cost: 9, Profit: -9, CostSeconds: 60}
	must(db.Create(&row).Error)
	for _, reason := range []string{"over_limit", "offline", ""} {
		row = call(end)
		row.EndedAt, row.RatedAt, row.EndedBy, row.SIPCode, row.FailureReason = &end, &end, "failed", 480, reason
		row.Charges = &telephony.CallCharges{}
		must(db.Create(&row).Error)
	}
	row = call(end)
	row.Direction, row.CarrierAccountID, row.AnsweredAt = "inbound", nil, &end
	must(db.Create(&row).Error)
	row = call(end)
	row.EndedAt, row.EndedBy = &end, "caller"
	must(db.Create(&row).Error)
	row = call(time.Date(2024, 3, 1, 16, 0, 0, 0, time.UTC))
	must(db.Create(&row).Error)
	s := server{db: db, log: zap.NewNop(), reportSlots: make(chan struct{}, 2)}
	get := func(query string, records bool, dest any) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/?startDate=2024-02-29&endDate=2024-03-01&customer=report-test&group="+query, nil)
		if records {
			s.reportRecords(c)
		} else {
			s.callStatistics(c)
		}
		if w.Code != 200 {
			t.Fatalf("%s 请求失败 %d %s", query, w.Code, w.Body)
		}
		must(json.Unmarshal(w.Body.Bytes(), dest))
	}
	rows := func(query string) []statisticsRow {
		var result struct{ Rows []statisticsRow }
		get(query, false, &result)
		return result.Rows
	}
	a := rows("customer")
	if len(a) != 1 || a[0].Calls != 7 || a[0].Answered != 3 || a[0].Ongoing != 1 || a[0].Completed != 2 ||
		a[0].DurationMs != 1500 || a[0].Review != 1 || a[0].Failed != 3 || a[0].SaleSeconds != 6 || a[0].CostSeconds != 120 ||
		a[0].Sale != "0.000001" || a[0].Cost != "0.000012" || a[0].Profit != "-0.000011" ||
		a[0].CustomerDebit != "0.000001" || a[0].CarrierDebit != "0.000003" {
		t.Fatalf("跨月统计错误 %+v", a)
	}
	for _, group := range []string{"day", "month", "hour"} {
		a = rows(group)
		if len(a) != 2 || a[0].Calls != 1 || a[1].Calls != 6 {
			t.Fatalf("时间分组错误 %+v", a)
		}
	}
	if a = rows("failure"); len(a) != 3 {
		t.Fatalf("480 未区分 %+v", a)
	}
	if a = rows("carrier"); len(a) != 2 || a[0].Calls != 5 || a[1].Calls != 1 {
		t.Fatalf("结算账户分组错误 %+v", a)
	}
	if a = rows("pair&carrierAccount=unassigned"); len(a) != 1 || a[0].Cost != "0.000009" {
		t.Fatalf("未归属成本错误 %+v", a)
	}
	if a = rows("trunk&carrierAccount=19&trunk=report-trunk"); len(a) != 1 || a[0].Calls != 5 {
		t.Fatalf("中继分组错误 %+v", a)
	}
	var details struct {
		Rows []struct {
			FailureReason string
			CarrierDebit  *struct{ Amount string }
			Charges       *struct{ Profit string }
		}
	}
	get("failure&key=480&subKey=offline", true, &details)
	if len(details.Rows) != 1 || details.Rows[0].FailureReason != "offline" {
		t.Fatalf("失败明细错误 %+v", details)
	}
	for _, filter := range []string{"review", "ongoing"} {
		get("customer&status="+filter, true, &details)
		if len(details.Rows) != 1 {
			t.Fatalf("%s 明细数量错误 %+v", filter, details)
		}
	}
	get("pair&key=report-test&subKey=19", true, &details)
	if len(details.Rows) != 5 || details.Rows[4].CarrierDebit == nil || details.Rows[4].CarrierDebit.Amount != "0.000003" ||
		details.Rows[4].Charges == nil || details.Rows[4].Charges.Profit != "-0.000002" {
		t.Fatalf("跨月组合明细错误 %+v", details)
	}
	if a = rows("customer&trunk=missing"); len(a) != 0 {
		t.Fatal("空结果错误")
	}
	// 归档月里补到的应答和结束事件只入统计一次，未结束的不能当作失败。
	late := call(at)
	late.Direction, late.CarrierAccountID, late.Carrier = "inbound", nil, "late-test"
	must(db.Create(&late).Error)
	_, err = telephony.ArchiveCalls(db, at.Add(time.Millisecond))
	must(err)
	if a = rows("hour&trunk=late-test"); len(a) != 1 || a[0].Ongoing != 1 || a[0].Failed != 0 || a[0].Bucket != "2024-02-29 23:00" {
		t.Fatalf("归档待应答统计错误 %+v", a)
	}
	for range 2 {
		must(telephony.RecordEvent(db, late.ID, late.CallID, 200, "", "", at))
		must(telephony.RecordEvent(db, late.ID, late.CallID, 0, "caller", "", end))
	}
	if a = rows("day&trunk=late-test"); len(a) != 1 || a[0].Ongoing != 0 || a[0].Completed != 1 || a[0].DurationMs != 1500 {
		t.Fatalf("迟到事件统计错误 %+v", a)
	}
	get("hour&key=2024-02-29+23:00&trunk=late-test", true, &details)
	if len(details.Rows) != 1 {
		t.Fatalf("归档小时明细错误 %+v", details)
	}

	for range 2 {
		large := call(end)
		large.Carrier = "large-test"
		large.AnsweredAt, large.EndedAt, large.RatedAt = &at, &end, &end
		large.Charges = &telephony.CallCharges{Sale: 5_000_000_000_000_000_001, Profit: 5_000_000_000_000_000_001}
		must(db.Create(&large).Error)
	}
	if a = rows("customer&trunk=large-test"); len(a) != 1 || a[0].Sale != "10000000000000.000002" || a[0].Profit != a[0].Sale {
		t.Fatalf("超出 int64 的微元合计不正确 %+v", a)
	}
}
