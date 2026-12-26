package api

import (
	"cmp"
	"database/sql"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/account"
	"openvos/internal/telephony"
	"openvos/internal/validation"
)

type callFilter struct {
	direction, carrierAccount, customer, month string
	caller, called, trunkIP                    string
	outcome                                    string
	includeRejected                            bool
	minSeconds                                 *uint64
	from, until                                time.Time
	clockRange                                 bool
}

func parseCallFilter(c *gin.Context) (callFilter, error) {
	f := callFilter{direction: c.Query("direction"), carrierAccount: c.Query("carrierAccount"),
		customer: c.Query("accountId"), month: c.Query("month"),
		caller: strings.TrimSpace(c.Query("caller")), called: strings.TrimSpace(c.Query("called"))}
	if len(f.caller) > 128 || len(f.called) > 64 {
		return f, validation.Error("主叫或被叫筛选条件过长")
	}
	if value := strings.TrimSpace(c.Query("minSeconds")); value != "" {
		seconds, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return f, validation.Error("接通时长须为非负整数秒")
		}
		f.minSeconds = &seconds
	}
	if value := strings.TrimSpace(c.Query("trunkIp")); value != "" {
		addr, err := netip.ParseAddr(value)
		if err != nil || addr.Zone() != "" {
			return f, validation.Error("请输入完整的 IPv4 或 IPv6 中继地址")
		}
		f.trunkIP = addr.Unmap().String()
	}
	if f.direction != "" && f.direction != "inbound" && f.direction != "outbound" {
		return f, validation.Error("请选择呼入或呼出")
	}
	if f.customer != "" && f.carrierAccount != "" {
		return f, validation.Error("请选择客户账户或运营商结算账户")
	}
	if f.customer != "" && !validCallID(f.customer) {
		return f, validation.Error("请选择客户账户")
	}
	if f.carrierAccount != "" {
		if f.carrierAccount != "unassigned" && !validCallID(f.carrierAccount) {
			return f, validation.Error("请选择运营商结算账户")
		}
		if f.direction == "inbound" {
			return f, validation.Error("运营商结算账户筛选适用于呼出")
		}
		f.direction = "outbound"
	}
	if c.Query("from") != "" || c.Query("until") != "" {
		return f, validation.Error("请使用月份或起始时间和结束时间查询")
	}
	if startTime, endTime := c.Query("startTime"), c.Query("endTime"); startTime != "" || endTime != "" {
		if f.month != "" || startTime == "" || endTime == "" {
			return f, validation.Error("请选择查询月份，或填写完整的起始时间和结束时间")
		}
		const layout = "2006-01-02T15:04:05"
		start, startErr := time.ParseInLocation(layout, startTime, telephony.CallTimeZone)
		end, endErr := time.ParseInLocation(layout, endTime, telephony.CallTimeZone)
		if startErr != nil || endErr != nil || start.Format(layout) != startTime || end.Format(layout) != endTime {
			return f, validation.Error("请选择有效的查询时间")
		}
		f.clockRange = true
		err := f.setRange(start, end, end.Add(time.Second))
		return f, err
	}
	if f.month == "" {
		f.from = telephony.CallDay(time.Now())
		f.until = f.from.AddDate(0, 0, 1)
		return f, nil
	}
	start, err := time.ParseInLocation("2006-01", f.month, telephony.CallTimeZone)
	if err != nil || start.Year() < 1000 || start.After(telephony.CallDay(time.Now())) {
		return f, validation.Error("请选择有效的历史月份")
	}
	f.from, f.until = start, start.AddDate(0, 1, 0)
	return f, nil
}

func (f *callFilter) setRange(start, end, until time.Time) error {
	month := start.Format("2006-01")
	if month != end.Format("2006-01") {
		return validation.Error("只能查询同一个月的记录，请选择同月的开始和结束时间")
	}
	if end.Before(start) {
		return validation.Error("结束时间不能早于起始时间")
	}
	if start.Year() < 1000 || month > telephony.CallDay(time.Now()).Format("2006-01") {
		return validation.Error("请选择有效的查询时间")
	}
	f.month, f.from, f.until = month, start, until
	return nil
}

var callNumberWildcard = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_", "*", "%")

func validCallID(value string) bool {
	id, err := strconv.ParseUint(value, 10, 64)
	return err == nil && id > 0
}

type callSource struct {
	filter       callFilter
	tables       []string
	customerCode string
	report       *reportQuery
}

func (f callFilter) source(tx *gorm.DB) (callSource, error) {
	source := callSource{filter: f, tables: []string{"call_records"}}
	if f.month != "" {
		month := f.from.Format("200601")
		var entry telephony.CallArchiveMonth
		err := tx.Where("month=?", month).Take(&entry).Error
		if err == nil {
			table, err := telephony.CallMonthTable(month)
			if err != nil {
				return source, err
			}
			source.tables = append(source.tables, table)
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return source, err
		}
	}
	if f.customer != "" {
		var customer account.Account
		id, _ := strconv.ParseUint(f.customer, 10, 64)
		if err := tx.Select("code").Take(&customer, id).Error; err != nil {
			return source, err
		}
		source.customerCode = customer.Code
	}
	return source, nil
}

func (s callSource) query(db *gorm.DB, table string) *gorm.DB {
	f := s.filter
	q := db.Table(table).Model(&telephony.CallRecord{}).Where("created_at >= ? AND created_at < ?", f.from.UTC(), f.until.UTC())
	if !f.includeRejected {
		q = q.Where("rejected=0")
	}
	switch f.outcome {
	case "":
	case "answered":
		q = q.Where("answered_at IS NOT NULL")
	case "failed":
		q = q.Where("ended_by='failed'")
	case "cancelled":
		q = q.Where("ended_by='cancelled'")
	case "rejected":
		q = q.Where("rejected=1")
	case "486", "408":
		q = q.Where("ended_by='failed' AND sip_code=?", f.outcome)
	default:
		q = q.Where("ended_by='failed' AND failure_reason=?", f.outcome)
	}
	if s.report != nil {
		q = s.report.apply(q)
	}
	if f.direction != "" {
		q = q.Where("direction=?", f.direction)
	}
	for _, number := range []struct{ column, pattern string }{{"caller", f.caller}, {"called", f.called}} {
		if number.pattern == "" {
			continue
		}
		if strings.Contains(number.pattern, "*") {
			q = q.Where(number.column+" LIKE ? ESCAPE '!'", callNumberWildcard.Replace(number.pattern))
		} else {
			q = q.Where(number.column+"=?", number.pattern)
		}
	}
	if f.trunkIP != "" {
		q = q.Where("trunk_ip=?", f.trunkIP)
	}
	if f.minSeconds != nil {
		q = q.Where("connected_seconds >= ?", *f.minSeconds)
	}
	if f.customer != "" {
		id, _ := strconv.ParseUint(f.customer, 10, 64)
		q = q.Where("(account_id=? OR (account_id IS NULL AND account=?))", id, s.customerCode)
	}
	switch f.carrierAccount {
	case "":
	case "unassigned":
		q = q.Where("carrier_account_id IS NULL")
	default:
		id, _ := strconv.ParseUint(f.carrierAccount, 10, 64)
		q = q.Where("carrier_account_id=?", id)
	}
	return q
}

type callTotals struct {
	Count  uint64 `json:"count"`
	Rated  uint64 `json:"rated"`
	Sale   string `json:"sale,omitempty"`
	Cost   string `json:"cost,omitempty"`
	Profit string `json:"profit,omitempty"`
}

type callResult struct {
	historyResult[telephony.CallRecord]
	Totals *callTotals `json:"totals,omitempty"`
}

func (s callSource) withDebits(query *gorm.DB) *gorm.DB {
	query = query.Omit("RateSnapshot", "Flow").Preload("Debit")
	if s.filter.customer == "" {
		query = query.Preload("CarrierDebit")
	}
	return query
}

func (s callSource) rows(tx *gorm.DB, before uint64, size int, details bool) ([]telephony.CallRecord, error) {
	rows := make([]telephony.CallRecord, 0, size)
	for _, table := range s.tables {
		query := s.query(tx, table)
		if before != 0 {
			query = query.Where("id < ?", before)
		}
		if details {
			query = s.withDebits(query)
		} else {
			query = query.Omit("RateSnapshot", "PricingIssue", "Flow")
			f := s.filter
			if f.caller == "" && f.called == "" && f.trunkIP == "" && f.minSeconds == nil {
				// 无明细筛选的批量导出沿主键读下一段，避免重复排序整月数据。
				query = query.Table(table + " FORCE INDEX (PRIMARY)")
			}
		}
		var part []telephony.CallRecord
		if err := query.Order("id DESC").Limit(size).Find(&part).Error; err != nil {
			return nil, err
		}
		rows = append(rows, part...)
	}
	slices.SortFunc(rows, func(a, b telephony.CallRecord) int { return cmp.Compare(b.ID, a.ID) })
	return rows[:min(len(rows), size)], nil
}

func (s callSource) totals(tx *gorm.DB) (callTotals, error) {
	s.filter.includeRejected = false
	// 每张表先独立聚合，避免把整月记录拼成临时明细表。
	parts := make([]string, 0, len(s.tables))
	args := make([]any, 0, len(s.tables))
	for _, table := range s.tables {
		parts = append(parts, "?")
		args = append(args, s.query(tx, table).Select(`COUNT(*) AS row_count, COUNT(rated_at) AS rated,
			COALESCE(SUM(charge_sale), 0) AS sale, COALESCE(SUM(charge_cost), 0) AS cost,
			COALESCE(SUM(charge_profit), 0) AS profit`))
	}
	var totals callTotals
	columns := "SUM(row_count) AS count, SUM(rated) AS rated, SUM(sale)*0.000001 AS sale"
	if s.filter.customer == "" {
		columns += ", SUM(cost)*0.000001 AS cost, SUM(profit)*0.000001 AS profit"
	}
	err := tx.Raw("SELECT "+columns+" FROM ("+strings.Join(parts, " UNION ALL ")+") AS sums", args...).Scan(&totals).Error
	return totals, err
}

var callReadOnly = sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}

func (s server) calls(c *gin.Context) {
	f, err := parseCallFilter(c)
	if err != nil {
		s.failure(c, err)
		return
	}
	if f.customer == "" && f.carrierAccount == "" {
		f.includeRejected = c.Query("includeRejected") == "1"
		f.outcome = c.Query("outcome")
		if len(f.outcome) > 16 {
			s.failure(c, validation.Error("呼叫结果筛选条件无效"))
			return
		}
	}
	p, err := parsePageRequest(c)
	if err != nil {
		s.failure(c, err)
		return
	}
	var result callResult
	err = s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		source, err := f.source(tx)
		if err != nil {
			return err
		}
		if p.page > 0 {
			result.Rows, result.Pagination, err = source.pageRows(tx, p.page, p.size)
			if err != nil {
				return err
			}
			result.More = result.Pagination.Page < result.Pagination.Pages
		} else {
			rows, err := source.rows(tx, p.before, p.size+1, true)
			if err != nil {
				return err
			}
			result.Rows, result.More = rows[:min(p.size, len(rows))], len(rows) > p.size
		}
		if f.customer != "" {
			for i := range result.Rows {
				row := &result.Rows[i]
				row.Carrier, row.Target, row.SentCalled = "", "", ""
				row.RouteCaller, row.RouteCalled, row.SentCaller = "", "", ""
				row.TrunkIP = nil
				row.CarrierAccountID, row.CarrierAccountName, row.CarrierAccountNumber = nil, "", ""
				row.PricingIssue = ""
				if row.FailureReason != "offline" && row.FailureReason != "over_limit" {
					row.FailureReason = ""
				}
				if row.Charges != nil {
					row.Charges.Cost, row.Charges.CostSeconds, row.Charges.Profit = 0, 0, 0
				}
			}
		}
		if c.Query("summary") == "1" {
			totals, err := source.totals(tx)
			if err != nil {
				return err
			}
			result.Totals = &totals
		}
		return nil
	}, &callReadOnly)
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
