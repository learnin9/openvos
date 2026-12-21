package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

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
	"failure": {"CAST(sip_code AS CHAR)", `CASE WHEN ended_by='cancelled' THEN 'cancelled'
		WHEN sip_code=480 AND failure_reason IN ('offline','over_limit') THEN failure_reason ELSE '' END`},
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
	if e1 != nil || e2 != nil || start.Year() < 1000 || end.Before(start) || end.After(telephony.CallDay(time.Now())) {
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
		q = q.Where(reportReview)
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
	// 限制大范围汇总对共享连接池的占用，不在呼叫处理路径中计算统计值。
	select {
	case s.reportSlots <- struct{}{}:
		defer func() { <-s.reportSlots }()
	default:
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "报表查询繁忙，请稍后重试"})
		return false
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		source, err := r.source(tx)
		if err != nil {
			return err
		}
		return read(tx, source)
	}, &callReadOnly)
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

// 只加总已核算的历史金额。两侧流水均以话单 ID 为唯一主键，未绑上家仍可能有成本。
const reportRated = `direction='outbound' AND rated_at IS NOT NULL AND charge_sale IS NOT NULL
	AND charge_cost IS NOT NULL AND charge_profit IS NOT NULL`

const reportReview = `ended_at IS NOT NULL AND (
		(answered_at IS NULL AND ended_by NOT IN ('failed','cancelled')) OR
		(answered_at IS NOT NULL AND ended_at < answered_at) OR
		(direction='outbound' AND (NOT (` + reportRated + `) OR pricing_issue<>'')))`

const reportMetrics = `COUNT(*) AS calls, COUNT(answered_at) AS answered,
	SUM(ended_by IN ('failed','cancelled')) AS failed, SUM(ended_at IS NULL) AS ongoing,
	SUM(` + reportReview + `) AS review,
	COUNT(IF(ended_at>=answered_at,1,NULL)) AS completed,
	SUM(IF(ended_at>=answered_at,TIMESTAMPDIFF(MICROSECOND,answered_at,ended_at) DIV 1000,0)) AS duration_ms,
	SUM(IF(` + reportRated + `,COALESCE(charge_sale_seconds,0),0)) AS sale_seconds,
	SUM(IF(` + reportRated + `,COALESCE(charge_cost_seconds,0),0)) AS cost_seconds,
	SUM(IF(` + reportRated + `,charge_sale,0)) AS sale,
	SUM(IF(` + reportRated + `,charge_cost,0)) AS cost,
	SUM(IF(` + reportRated + `,charge_profit,0)) AS profit,
	SUM(COALESCE(cd.amount,0)) AS customer_debit, SUM(COALESCE(od.amount,0)) AS carrier_debit`

func (s callSource) statistics(tx *gorm.DB) ([]statisticsRow, error) {
	dim := reportDimensions[s.report.group]
	parts := make([]string, 0, len(s.tables))
	args := make([]any, 0, len(s.tables))
	for _, table := range s.tables {
		// 先在各表按索引筛选并分组，只合并分组小计。聚合前保留毫秒精度。
		base := s.query(tx, table).Select("id, " + dim[0] + " AS bucket, " + dim[1] + ` AS sub_key,
			answered_at, ended_at, ended_by, direction, rated_at, pricing_issue,
			charge_sale_seconds, charge_cost_seconds, charge_sale, charge_cost, charge_profit`)
		part := tx.Table("(?) AS r", base).
			Joins("LEFT JOIN call_debits AS cd ON cd.call_record_id=r.id").
			Joins("LEFT JOIN carrier_debits AS od ON od.call_record_id=r.id").
			Select("r.bucket, r.sub_key, " + reportMetrics).Group("r.bucket, r.sub_key")
		parts = append(parts, "?")
		args = append(args, part)
	}
	// MariaDB 的 SUM(BIGINT) 使用 DECIMAL。汇总后再转元，避免微元合计超出 int64。
	const maxGroups = 10000
	rows := make([]statisticsRow, 0)
	query := `SELECT bucket,sub_key,SUM(calls) AS calls,SUM(answered) AS answered,
		SUM(failed) AS failed,SUM(ongoing) AS ongoing,SUM(review) AS review,
		SUM(completed) AS completed,SUM(duration_ms) AS duration_ms,
		SUM(sale_seconds) AS sale_seconds,SUM(cost_seconds) AS cost_seconds,
		SUM(sale)*0.000001 AS sale,SUM(cost)*0.000001 AS cost,SUM(profit)*0.000001 AS profit,
		SUM(customer_debit)*0.000001 AS customer_debit,SUM(carrier_debit)*0.000001 AS carrier_debit
		FROM (` + strings.Join(parts, " UNION ALL ") + `) AS grouped
		GROUP BY bucket,sub_key ORDER BY bucket,sub_key LIMIT ?`
	err := tx.Raw(query, append(args, maxGroups+1)...).Scan(&rows).Error
	if err == nil && len(rows) > maxGroups {
		return nil, validation.Error("分组超过 10000 条，请缩短时间范围或增加筛选条件")
	}
	return rows, err
}

func (s server) callStatistics(c *gin.Context) {
	var rows []statisticsRow
	if s.withReport(c, false, func(tx *gorm.DB, source callSource) error {
		var err error
		rows, err = source.statistics(tx)
		return err
	}) {
		c.JSON(http.StatusOK, gin.H{"rows": rows})
	}
}
