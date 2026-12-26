package api

import (
	"context"
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/report"
	"openvos/internal/telephony"
	"openvos/internal/validation"
)

// 仅供管理端使用。客户对账接口继续使用原有的字段隔离和单月限制。
type reportQuery struct {
	filter                 callFilter
	group, customer, trunk string
	key, subKey, status    string
	matchGroup             bool
}

const settlementKey = "COALESCE(CAST(carrier_account_id AS CHAR), 'unassigned')"

// 分组和明细使用相同的表达式，SQL 中只允许预定义的维度。
var reportDimensions = map[string][2]string{
	"hour":     {"DATE_FORMAT(created_at + INTERVAL 8 HOUR, '%Y-%m-%d %H:00')", "''"},
	"day":      {"DATE_FORMAT(created_at + INTERVAL 8 HOUR, '%Y-%m-%d')", "''"},
	"month":    {"DATE_FORMAT(created_at + INTERVAL 8 HOUR, '%Y-%m')", "''"},
	"customer": {"account", "''"},
	"carrier":  {settlementKey, "''"},
	"pair":     {"account", settlementKey},
	"trunk":    {"carrier", "''"},
	"failure":  {"CAST(sip_code AS CHAR)", report.FailureReason},
}

func parseReportQuery(c *gin.Context, detail bool) (reportQuery, error) {
	r := reportQuery{group: c.Query("group"), customer: c.Query("customer"), trunk: c.Query("trunk"),
		key: c.Query("key"), subKey: c.Query("subKey"), status: c.Query("status"),
		matchGroup: detail && c.Request.URL.Query().Has("key")}
	if _, ok := reportDimensions[r.group]; !ok {
		return r, validation.Error("请选择报表统计维度")
	}
	if utf8.RuneCountInString(r.customer) > 64 || utf8.RuneCountInString(r.trunk) > 32 ||
		utf8.RuneCountInString(r.key) > 64 || len(r.subKey) > 32 || (detail && !r.matchGroup && r.status == "") ||
		(r.status != "" && (!detail || (r.status != "review" && r.status != "ongoing"))) {
		return r, validation.Error("请检查报表筛选条件")
	}
	f := &r.filter
	// 管理端报表明细必须与话务汇总一致。对账接口仍使用独立的筛选条件。
	f.includeRejected = true
	f.direction, f.carrierAccount = c.Query("direction"), c.Query("carrierAccount")
	if f.direction != "" && f.direction != "inbound" && f.direction != "outbound" {
		return r, validation.Error("请选择呼入或呼出")
	}
	if f.carrierAccount != "" && f.carrierAccount != "unassigned" && !validCallID(f.carrierAccount) {
		return r, validation.Error("请选择运营商结算账户")
	}
	if f.carrierAccount != "" || r.group == "carrier" || r.group == "pair" {
		if f.direction == "inbound" {
			return r, validation.Error("结算账户仅适用于呼出")
		}
		f.direction = "outbound"
	}
	start, e1 := time.ParseInLocation(time.DateOnly, c.Query("startDate"), telephony.CallTimeZone)
	end, e2 := time.ParseInLocation(time.DateOnly, c.Query("endDate"), telephony.CallTimeZone)
	if e1 != nil || e2 != nil || start.UTC().Year() < 1000 || end.Before(start) || end.After(telephony.CallDay(time.Now())) {
		return r, validation.Error("请选择有效日期，结束日期最晚为北京时间今天")
	}
	if end.Sub(start) >= 366*24*time.Hour {
		return r, validation.Error("单次报表最多查询 366 天，请缩短日期范围")
	}
	f.from, f.until = start, end.AddDate(0, 0, 1)
	return r, nil
}

func (r reportQuery) apply(q *gorm.DB) *gorm.DB {
	if r.customer != "" {
		q = q.Where("account=?", r.customer)
	}
	if r.trunk != "" {
		q = q.Where("carrier=?", r.trunk)
	}
	if r.group == "failure" {
		q = q.Where("ended_by IN ('failed','cancelled')")
	}
	switch r.status {
	case "ongoing":
		q = q.Where("ended_at IS NULL")
	case "review":
		q = q.Where(report.Review)
	}
	if r.matchGroup {
		dim := reportDimensions[r.group]
		q = q.Where(dim[0]+"=? AND "+dim[1]+"=?", r.key, r.subKey)
	}
	return q
}

func (r reportQuery) source(tx *gorm.DB) (callSource, error) {
	s := callSource{filter: r.filter, tables: []string{"call_records"}, report: &r}
	var months []telephony.CallArchiveMonth
	err := tx.Where("month BETWEEN ? AND ?", r.filter.from.Format("200601"), r.filter.until.Add(-time.Second).Format("200601")).Find(&months).Error
	if err != nil {
		return s, err
	}
	for _, m := range months {
		table, err := telephony.CallMonthTable(m.Month)
		if err != nil {
			return s, err
		}
		s.tables = append(s.tables, table)
	}
	return s, nil
}

func (s server) withReport(c *gin.Context, detail bool, read func(*gorm.DB, callSource) error) bool {
	r, err := parseReportQuery(c, detail)
	if err != nil {
		s.failure(c, err)
		return false
	}
	return s.readReport(c, func(tx *gorm.DB) error {
		if !detail {
			return read(tx, callSource{filter: r.filter, report: &r})
		}
		source, err := r.source(tx)
		if err != nil {
			return err
		}
		return read(tx, source)
	})
}

// 首页和报表共用并发上限，单次请求的所有数字取自同一只读快照。
func (s server) readReport(c *gin.Context, read func(*gorm.DB) error) bool {
	select {
	case s.reportSlots <- struct{}{}:
		defer func() { <-s.reportSlots }()
	default:
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "报表查询繁忙，请稍后重试"})
		return false
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	err := s.db.WithContext(ctx).Transaction(read, &callReadOnly)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		c.JSON(http.StatusGatewayTimeout, gin.H{"error": "报表查询超时，请缩短日期范围"})
		return false
	}
	if err != nil {
		s.failure(c, err)
		return false
	}
	return true
}

func (s server) reportRecords(c *gin.Context) {
	p, err := parsePageRequest(c)
	if err != nil || p.before != 0 {
		s.failure(c, validation.Error("请检查报表明细分页参数"))
		return
	}
	var result callResult
	if s.withReport(c, true, func(tx *gorm.DB, source callSource) error {
		result.Rows, result.Pagination, err = source.pageRows(tx, max(1, p.page), p.size)
		if err == nil {
			result.More = result.Pagination.Page < result.Pagination.Pages
		}
		return err
	}) {
		c.JSON(http.StatusOK, result)
	}
}

type statisticsRow struct {
	Bucket        string `json:"key"`
	SubKey        string `json:"subKey"`
	Calls         int64  `json:"calls"`
	Answered      int64  `json:"answered"`
	Failed        int64  `json:"failed"`
	Ongoing       int64  `json:"ongoing"`
	Review        int64  `json:"review"`
	Completed     int64  `json:"completed"`
	DurationMs    int64  `json:"durationMs"`
	SaleSeconds   int64  `json:"saleSeconds"`
	CostSeconds   int64  `json:"costSeconds"`
	Sale          string `json:"sale"`
	Cost          string `json:"cost"`
	Profit        string `json:"profit"`
	CustomerDebit string `json:"customerDebit"`
	CarrierDebit  string `json:"carrierDebit"`
}

// 报表接口只读取已经发布的小时或日汇总，只有联查明细才访问原始话单。
func (r reportQuery) statistics(tx *gorm.DB) ([]statisticsRow, error) {
	f := r.filter
	grain := report.Day
	if r.group == "hour" {
		grain = report.Hour
	}
	if r.customer == "" && f.carrierAccount == "" && r.trunk == "" {
		switch r.group {
		case "hour":
			grain = report.PlatformHour
		case "day", "month":
			grain = report.PlatformDay
		}
	}
	q := tx.Model(&report.Bucket{}).Where("grain=? AND period>=? AND period<?", grain, f.from.UTC(), f.until.UTC())
	if f.direction != "" {
		q = q.Where("direction=?", f.direction)
	}
	if f.carrierAccount == "unassigned" {
		q = q.Where("settlement=0")
	} else if f.carrierAccount != "" {
		q = q.Where("settlement=CAST(? AS UNSIGNED)", f.carrierAccount)
	}
	if r.customer != "" {
		q = q.Where("account=?", r.customer)
	}
	if r.trunk != "" {
		q = q.Where("carrier=?", r.trunk)
	}
	dim := reportDimensions[r.group]
	if r.group == "failure" {
		q = q.Where("failed>0")
		dim = [2]string{"CAST(code AS CHAR)", "reason"}
	}
	source := q.Select("*, period AS created_at, NULLIF(settlement,0) AS carrier_account_id")
	const maxGroups = 10000
	rows := make([]statisticsRow, 0)
	query := `SELECT ` + dim[0] + ` AS bucket, ` + dim[1] + ` AS sub_key,
 SUM(calls) AS calls, SUM(answered) AS answered,
 SUM(failed) AS failed,SUM(ongoing) AS ongoing,SUM(review) AS review,
 SUM(completed) AS completed,SUM(duration_ms) AS duration_ms,
 SUM(sale_seconds) AS sale_seconds,SUM(cost_seconds) AS cost_seconds,
 SUM(sale)*0.000001 AS sale,SUM(cost)*0.000001 AS cost,SUM(profit)*0.000001 AS profit,
 SUM(customer_debit)*0.000001 AS customer_debit,SUM(carrier_debit)*0.000001 AS carrier_debit
 FROM (?) AS grouped GROUP BY bucket,sub_key ORDER BY bucket,sub_key LIMIT ?`
	err := tx.Raw(query, source, maxGroups+1).Scan(&rows).Error
	if err == nil && len(rows) > maxGroups {
		return nil, validation.Error("分组超过 10000 条，请缩短时间范围或增加筛选条件")
	}
	return rows, err
}

func (s server) callStatistics(c *gin.Context) {
	var rows []statisticsRow
	var status report.Status
	if s.withReport(c, false, func(tx *gorm.DB, source callSource) error {
		var err error
		status, err = report.ReadStatus(tx, source.filter.from.UTC(), source.filter.until.UTC())
		if err != nil {
			return err
		}
		rows, err = source.report.statistics(tx)
		return err
	}) {
		c.JSON(http.StatusOK, gin.H{"rows": rows, "status": status})
	}
}

func (s server) reportStatus(c *gin.Context) {
	now := time.Now().UTC()
	status, err := report.ReadStatus(s.db.WithContext(c.Request.Context()), time.Date(1000, 1, 1, 0, 0, 0, 0, time.UTC), now)
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

func (s server) rebuildReports(c *gin.Context) {
	var body struct {
		Date string `json:"date"`
	}
	if !decode(c, &body) {
		return
	}
	day, err := time.ParseInLocation(time.DateOnly, body.Date, telephony.CallTimeZone)
	now := time.Now()
	if err != nil || day.UTC().Year() < 1000 || day.After(telephony.CallDay(now)) {
		s.failure(c, validation.Error("请选择今天或更早的报表日期"))
		return
	}
	if entry := auditEntry(c); entry != nil {
		entry.Detail = "申请重建 " + body.Date + " 呼叫报表"
	}
	if err := report.RequestDay(s.db.WithContext(c.Request.Context()), day, now); err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"date": body.Date})
}
