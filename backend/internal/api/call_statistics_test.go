package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"openvos/internal/audit"
	"openvos/internal/billing"
	"openvos/internal/config"
	"openvos/internal/report"
	"openvos/internal/schema"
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

// 仅在一次性容器首次启动前执行，模拟旧版本写入的无标记话单。
func TestReportBootstrap(t *testing.T) {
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
	must(schema.Ensure(db))
	day := telephony.CallDay(time.Now().Add(-time.Hour)).UTC().Add(-24 * time.Hour)
	for i := range 2 {
		row := telephony.CallRecord{CreatedAt: day.Add(time.Duration(i) * time.Minute),
			Direction: "inbound", Account: "old-report", CallID: "old"}
		must(db.Session(&gorm.Session{SkipHooks: true}).Create(&row).Error)
		if i == 0 {
			_, err := telephony.ArchiveCalls(db, day.Add(time.Minute))
			must(err)
		}
	}
	check := func() {
		t.Helper()
		for _, grain := range []int{report.Hour, report.Day, report.PlatformHour, report.PlatformDay} {
			var bucket report.Bucket
			must(db.Where("grain=? AND period=?", grain, day).Take(&bucket).Error)
			if bucket.Calls != 2 {
				t.Fatalf("首次回填或跨日核对丢失话单 %+v", bucket)
			}
		}
	}
	_, err = report.Tick(db, day.Add(2*time.Hour))
	must(err)
	check()
	_, err = telephony.ArchiveCalls(db, day.Add(24*time.Hour))
	must(err)
	must(schema.Ensure(db))
	// 停机跨过北京时间凌晨一点，重启后分批核对，不能重复汇总。
	for range 3 {
		_, err = report.Tick(db, day.Add(25*time.Hour))
		must(err)
	}
	check()
	status, err := report.ReadStatus(db, day, day.Add(24*time.Hour))
	must(err)
	if !status.Initialized || status.Pending+status.Backfill+status.Rebuild != 0 {
		t.Fatalf("跨日核对未完成 %+v", status)
	}
	var count int64
	must(db.Model(&audit.Entry{}).Where("action='schedule' AND detail LIKE '%每日核对%' AND status=200 AND finished_at IS NOT NULL").Count(&count).Error)
	if count != 2 {
		t.Fatalf("期待分两批完成每日核对，得到 %d 批", count)
	}
	testRejectedReports(t, db, day.Add(-24*time.Hour))
}

// 复现旧版只产生三条拒绝记录，没有成功话单也没有分钟标记的场景。
func testRejectedReports(t *testing.T, db *gorm.DB, day time.Time) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	at := day.Add(9*time.Hour + 30*time.Minute)
	rejection := func(reason string, code uint16) telephony.CallRecord {
		return telephony.CallRecord{CreatedAt: at, EndedAt: &at, Direction: "outbound", Account: "rejected-test",
			CallID: reason, Rejected: true, EndedBy: "failed", SIPCode: code, FailureReason: reason}
	}
	rows := []telephony.CallRecord{rejection("out_route", 404), rejection("route_off", 404), rejection("sale_group", 403)}
	legacy := db.Session(&gorm.Session{SkipHooks: true})
	must(legacy.Create(&rows[0]).Error)
	_, err := telephony.ArchiveCalls(db, at.Add(time.Second))
	must(err)
	must(legacy.Create(&rows[1]).Error)
	must(legacy.Create(&rows[2]).Error)
	// 一次性测试库模拟升级。自动补齐版本字段，已有进度不能阻止旧话单回填。
	must(db.Migrator().DropColumn(&report.Progress{}, "SummaryVersion"))
	must(schema.Ensure(db))
	now := day.Add(49 * time.Hour)
	flush := func() {
		t.Helper()
		for range 12 {
			more, err := report.Tick(db, now)
			must(err)
			if !more {
				return
			}
		}
		t.Fatal("拒绝记录回填未完成")
	}
	flush()
	date := day.In(telephony.CallTimeZone).Format(time.DateOnly)
	s := server{db: db, log: zap.NewNop(), reportSlots: make(chan struct{}, 2)}
	read := func(group string, details bool, dest any) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/?startDate="+date+"&endDate="+date+"&group="+group, nil)
		if details {
			s.reportRecords(c)
		} else {
			s.callStatistics(c)
		}
		if w.Code != 200 {
			t.Fatalf("查询拒绝话务失败 %d %s", w.Code, w.Body)
		}
		must(json.Unmarshal(w.Body.Bytes(), dest))
	}
	check := func(calls int64) {
		t.Helper()
		var dashboard dashboardData
		must(dashboard.load(db, at.Add(time.Hour)))
		var traffic struct{ Rows []statisticsRow }
		read("hour", false, &traffic)
		if len(traffic.Rows) != 1 || len(dashboard.Hours) != 1 || traffic.Rows[0] != dashboard.Hours[0] {
			t.Fatalf("拒绝呼叫的两处总览不一致 %+v %+v", traffic.Rows, dashboard.Hours)
		}
		row := traffic.Rows[0]
		if row.Calls != calls || row.Failed != calls || row.Answered+row.Ongoing+row.Review+row.Completed+row.DurationMs != 0 ||
			row.Sale != "0.000000" || row.Cost != "0.000000" || row.Profit != "0.000000" ||
			row.CustomerDebit != "0.000000" || row.CarrierDebit != "0.000000" || len(dashboard.Failures) != 3 {
			t.Fatalf("失败数、应答、待核对或收支有误 %+v %+v", row, dashboard.Failures)
		}
	}
	check(3)
	var details struct {
		Rows []struct{ FailureReason string }
	}
	for _, row := range rows {
		read("failure&key="+fmt.Sprint(row.SIPCode)+"&subKey="+row.FailureReason, true, &details)
		if len(details.Rows) != 1 || details.Rows[0].FailureReason != row.FailureReason {
			t.Fatalf("失败明细混入同码原因 %+v", details)
		}
	}
	read("day&status=review", true, &details)
	if len(details.Rows) != 0 {
		t.Fatal("未获准呼叫不应列入计费待核对")
	}
	// 只有新增拒绝时也要驱动增量更新。重复启动及手动重建不能重复累加。
	extra := rejection("out_route", 404)
	extra.CallID = "retry"
	must(db.Create(&extra).Error)
	status, err := report.ReadStatus(db, day, day.Add(24*time.Hour))
	must(err)
	if status.Pending != 1 || status.Backfill != 0 {
		t.Fatalf("拒绝记录的增量标记错误 %+v", status)
	}
	flush()
	check(4)
	must(schema.Ensure(db))
	must(report.RequestDay(db, day, now))
	flush()
	check(4)
	_, err = telephony.ArchiveCalls(db, day.Add(24*time.Hour))
	must(err)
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
	worker, err := cfg.ConnectReports()
	must(err)
	workerPool, err := worker.DB()
	must(err)
	defer workerPool.Close()
	if workerPool.Stats().MaxOpenConnections != 1 {
		t.Fatal("汇总未限制为独立单连接")
	}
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
	now := time.Now().UTC().Truncate(time.Minute)
	flush := func() {
		t.Helper()
		for i := 0; i < 500; i++ {
			again, err := report.Tick(worker, now)
			must(err)
			if !again {
				return
			}
		}
		t.Fatal("报表回填未完成")
	}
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
	if a := rows("customer"); len(a) != 0 {
		t.Fatalf("定时汇总前已查询到明细 %+v", a)
	}
	var dashboard dashboardData
	must(dashboard.load(db, end.Add(2*time.Hour)))
	if len(dashboard.Hours)+len(dashboard.Customers)+len(dashboard.Failures)+len(dashboard.Losses)+len(dashboard.Outbound) != 0 {
		t.Fatal("发布汇总前首页不应查询话单")
	}
	flush()
	a := rows("customer")
	must(dashboard.load(db, end.Add(2*time.Hour)))
	if dashboard.Day != "2024-03-01" || len(dashboard.Hours) != 2 || len(dashboard.Outbound) != 2 ||
		dashboard.Hours[1].Calls != 6 || dashboard.Outbound[1].Calls != 5 || dashboard.Outbound[1].Profit != "-0.000009" ||
		dashboard.Outbound[0].CustomerDebit != "0.000001" || dashboard.Outbound[0].CarrierDebit != "0.000003" ||
		dashboard.Outbound[1].Cost != "0.000009" || dashboard.Outbound[1].CarrierDebit != "0.000000" ||
		len(dashboard.Customers) != 1 || dashboard.Customers[0].Calls != 6 || len(dashboard.Failures) != 3 ||
		len(dashboard.Losses) != 1 || dashboard.Losses[0].Total != 1 || dashboard.Losses[0].Profit != "-0.000009" {
		t.Fatalf("首页汇总与报表不一致 %+v", dashboard)
	}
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
	flush()
	if a = rows("hour&trunk=late-test"); len(a) != 1 || a[0].Ongoing != 1 || a[0].Failed != 0 || a[0].Bucket != "2024-02-29 23:00" {
		t.Fatalf("归档待应答统计错误 %+v", a)
	}
	for range 2 {
		must(telephony.RecordEvent(db, late.ID, late.CallID, 200, "", "", at))
		must(telephony.RecordEvent(db, late.ID, late.CallID, 0, "caller", "", end))
	}
	flush()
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
	flush()
	if a = rows("customer&trunk=large-test"); len(a) != 1 || a[0].Sale != "10000000000000.000002" || a[0].Profit != a[0].Sale {
		t.Fatalf("超出 int64 的微元合计不正确 %+v", a)
	}

	rebuild := func(date string, code int) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/api/reports/rebuild", strings.NewReader(`{"date":"`+date+`"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		s.rebuildReports(c)
		if w.Code != code {
			t.Fatalf("申请重建 %s 返回 %d %s", date, w.Code, w.Body)
		}
	}
	rebuild("9999-01-01", 400)
	rebuild("2024-02-30", 400)
	rebuild("2024-03-01", 202)
	rebuild("2024-03-01", 202)
	var status report.Status
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/reports/status", nil)
	s.reportStatus(c)
	must(json.Unmarshal(w.Body.Bytes(), &status))
	if !status.Initialized || status.CheckedAt == nil || status.SucceededAt == nil || status.Rebuild != 24 {
		t.Fatalf("重建排队状态错误 %+v", status)
	}
	flush()
	if after := rows("customer&trunk=large-test"); len(after) != 1 || after[0] != a[0] {
		t.Fatalf("重复重建改变了金额 %+v", after)
	}
	testReportTasks(t, db, worker, now)
}

func testReportTasks(t *testing.T, db, worker *gorm.DB, now time.Time) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	latest := func() audit.Entry {
		t.Helper()
		var row audit.Entry
		must(db.Where("resource=? AND action=?", "reports", "schedule").Last(&row).Error)
		return row
	}
	start := now.Add(-time.Minute)
	call := telephony.CallRecord{CreatedAt: start, Account: "report-live", Direction: "inbound", CallID: "test-task"}
	must(db.Create(&call).Error)
	read := func() (report.Status, report.Bucket) {
		t.Helper()
		status, err := report.ReadStatus(db, start, now)
		must(err)
		var bucket report.Bucket
		must(db.Where("grain=? AND period=? AND account=?", report.Hour, start.Truncate(time.Hour), call.Account).Find(&bucket).Error)
		return status, bucket
	}
	// 模拟工作进程在上轮写入开始日志之后退出。
	orphan := audit.Entry{Resource: "reports", Action: "schedule", Operator: "系统"}
	must(db.Create(&orphan).Error)
	injected := errors.New("模拟汇总写入失败")
	attempt := 0
	var runningID uint64
	must(worker.Callback().Raw().Before("gorm:raw").Register("test:report_publish", func(tx *gorm.DB) {
		if !strings.HasPrefix(tx.Statement.SQL.String(), "DELETE FROM report_marks") {
			return
		}
		attempt++
		active := latest()
		runningID = active.ID
		if active.Status != 0 || active.FinishedAt != nil || active.CreatedAt.IsZero() || active.Operator != "系统" {
			t.Errorf("执行中日志错误 %+v", active)
		}
		switch attempt {
		case 1:
			// 第二个调度进程不得把正在执行的任务判为中断。
			_, err := report.Tick(db, now)
			must(err)
			if other := latest(); other.ID != active.ID || other.Status != 0 {
				t.Errorf("并发调度重复执行 %+v", other)
			}
			tx.AddError(injected)
		case 2:
			// 快照产生后到达新事件，提交时不能把新版本一并删除。
			must(telephony.RecordEvent(db, call.ID, call.CallID, 486, "failed", "", start.Add(time.Second)))
		}
	}))
	_, err := report.Tick(worker, now)
	if !errors.Is(err, injected) {
		t.Fatalf("故障未触发 %v", err)
	}
	if failed := latest(); failed.ID != runningID || failed.Status != 500 || failed.FinishedAt == nil ||
		failed.FinishedAt.Before(failed.CreatedAt) || !strings.Contains(failed.Detail, "重试") {
		t.Fatalf("失败日志错误 %+v", failed)
	}
	must(db.First(&orphan, orphan.ID).Error)
	if orphan.Status != 500 || orphan.FinishedAt != nil || !strings.Contains(orphan.Detail, "中断") {
		t.Fatalf("中断日志错误 %+v", orphan)
	}
	if status, b := read(); status.LastError == "" || status.Pending != 1 || b.Calls != 0 {
		t.Fatalf("回滚后进度或结果错误 %+v %+v", status, b)
	}
	_, err = report.Tick(worker, now)
	must(err)
	if status, b := read(); status.LastError != "" || status.Pending != 1 || b.Ongoing != 1 {
		t.Fatalf("并发变更被丢弃 %+v %+v", status, b)
	}
	_, err = report.Tick(worker, now)
	must(err)
	if status, b := read(); status.Pending != 0 || b.Calls != 1 || b.Ongoing != 0 || b.Failed != 1 {
		t.Fatalf("重试结果错误 %+v %+v", status, b)
	}
	ok := latest()
	if ok.ID != runningID || ok.Status != 200 || ok.FinishedAt == nil || ok.FinishedAt.Before(ok.CreatedAt) {
		t.Fatalf("成功日志错误 %+v", ok)
	}
	_, err = report.Tick(worker, now)
	must(err)
	if latest().ID != ok.ID {
		t.Fatal("空闲检查产生了任务日志")
	}
}
