// Package report 维护可从原始话单和扣费流水重新生成的经营报表。
package report

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"openvos/internal/telephony"
)

const (
	minute = iota + 1
	Hour
	Day
	PlatformHour
	PlatformDay
)

// Bucket 只保存出现过的组合。金额仍为整数微元，合计可以超过 int64。
type Bucket struct {
	Grain         uint8     `gorm:"primaryKey;autoIncrement:false"`
	Period        time.Time `gorm:"primaryKey"`
	Direction     string    `gorm:"size:8;primaryKey"`
	Account       string    `gorm:"size:64;primaryKey"`
	Carrier       string    `gorm:"size:32;primaryKey"`
	Settlement    uint64    `gorm:"primaryKey;autoIncrement:false"`
	Code          uint16    `gorm:"primaryKey;autoIncrement:false"`
	Reason        string    `gorm:"size:16;primaryKey"`
	Calls         int64
	Answered      int64
	Failed        int64
	Ongoing       int64
	Review        int64
	Completed     int64
	DurationMs    int64
	SaleSeconds   int64
	CostSeconds   int64
	Sale          string `gorm:"type:decimal(38,0);not null"`
	Cost          string `gorm:"type:decimal(38,0);not null"`
	Profit        string `gorm:"type:decimal(38,0);not null"`
	CustomerDebit string `gorm:"type:decimal(38,0);not null"`
	CarrierDebit  string `gorm:"type:decimal(38,0);not null"`
}

func (Bucket) TableName() string { return "report_buckets" }

// 接入、选路被拒计入话务。此类呼叫无需核算，不能因为没有计费结果而进入待核对。
const rated = `rejected=0 AND direction='outbound' AND rated_at IS NOT NULL AND charge_sale IS NOT NULL
 AND charge_cost IS NOT NULL AND charge_profit IS NOT NULL`

const Review = `rejected=0 AND ended_at IS NOT NULL AND (
 (answered_at IS NULL AND ended_by NOT IN ('failed','cancelled')) OR
 (answered_at IS NOT NULL AND ended_at < answered_at) OR
 (direction='outbound' AND (NOT (` + rated + `) OR pricing_issue<>'')))`

// 原因与响应码共同分组。明细联查使用同一表达式，避免将本地选路失败与对端同码响应合并。
const FailureReason = `CASE WHEN ended_by='cancelled' THEN 'cancelled'
 WHEN ended_by='failed' THEN COALESCE(failure_reason,'') ELSE '' END`

const rawMetrics = `COUNT(*) AS calls, COUNT(answered_at) AS answered,
 SUM(ended_by IN ('failed','cancelled')) AS failed, SUM(ended_at IS NULL) AS ongoing,
 SUM(` + Review + `) AS review,
 COUNT(IF(ended_at>=answered_at,1,NULL)) AS completed,
 SUM(IF(ended_at>=answered_at,TIMESTAMPDIFF(MICROSECOND,answered_at,ended_at) DIV 1000,0)) AS duration_ms,
 SUM(IF(` + rated + `,COALESCE(charge_sale_seconds,0),0)) AS sale_seconds,
 SUM(IF(` + rated + `,COALESCE(charge_cost_seconds,0),0)) AS cost_seconds,
 SUM(IF(` + rated + `,charge_sale,0)) AS sale,
 SUM(IF(` + rated + `,charge_cost,0)) AS cost,
 SUM(IF(` + rated + `,charge_profit,0)) AS profit,
 SUM(COALESCE(cd.amount,0)) AS customer_debit, SUM(COALESCE(od.amount,0)) AS carrier_debit`

const dimensions = "direction,account,carrier,settlement,code,reason"
const values = "calls,answered,failed,ongoing,review,completed,duration_ms,sale_seconds,cost_seconds,sale,cost,profit,customer_debit,carrier_debit"

func sums() string {
	var fields []string
	for _, name := range strings.Split(values, ",") {
		fields = append(fields, "SUM("+name+") AS "+name)
	}
	return strings.Join(fields, ",")
}

// 每次至多一个发起小时。在同一个一致性快照读取热表、月表和流水，
// 不用 INSERT SELECT 锁住正在结算或归档的话单。
func readSource(tx *gorm.DB, ranges []span, compact bool) ([]Bucket, error) {
	tables := []string{"call_records"}
	month := ranges[0].from.In(telephony.CallTimeZone).Format("200601")
	var n int64
	if err := tx.Model(&telephony.CallArchiveMonth{}).Where("month=?", month).Count(&n).Error; err != nil {
		return nil, err
	}
	if n != 0 {
		table, err := telephony.CallMonthTable(month)
		if err != nil {
			return nil, err
		}
		tables = append(tables, table)
	}
	period := "CAST(DATE_FORMAT(r.created_at,'%Y-%m-%d %H:%i:00') AS DATETIME)"
	grain := minute
	if compact {
		period = "CAST(DATE_FORMAT(r.created_at,'%Y-%m-%d %H:00:00') AS DATETIME)"
		grain = Hour
	}
	var parts []string
	var args []any
	var filters []string
	for range ranges {
		filters = append(filters, "(r.created_at>=? AND r.created_at<?)")
	}
	for _, table := range tables {
		parts = append(parts, `SELECT `+period+` AS period, direction,account,carrier,
   COALESCE(carrier_account_id,0) AS settlement,
   IF(ended_by IN ('failed','cancelled'),sip_code,0) AS code, `+FailureReason+` AS reason,
   `+rawMetrics+` FROM `+table+` AS r
   LEFT JOIN call_debits AS cd ON r.rejected=0 AND cd.call_record_id=r.id
   LEFT JOIN carrier_debits AS od ON r.rejected=0 AND od.call_record_id=r.id
   WHERE (`+strings.Join(filters, " OR ")+") GROUP BY period,"+dimensions)
		for _, s := range ranges {
			args = append(args, s.from, s.until)
		}
	}
	var rows []Bucket
	query := fmt.Sprintf("SELECT %d AS grain, period,%s,%s FROM (%s) AS parts GROUP BY period,%s",
		grain, dimensions, sums(), strings.Join(parts, " UNION ALL "), dimensions)
	err := tx.Raw(query, args...).Scan(&rows).Error
	return rows, err
}

func clearRange(tx *gorm.DB, grain int, from, until time.Time) error {
	return tx.Exec("DELETE FROM report_buckets WHERE grain=? AND period>=? AND period<?", grain, from, until).Error
}

func rollup(tx *gorm.DB, src, dst int, from, until time.Time) error {
	if err := clearRange(tx, dst, from, until); err != nil {
		return err
	}
	fields, group := dimensions, dimensions
	if dst == PlatformDay || dst == PlatformHour {
		fields, group = "direction,'','',0,0,''", "direction"
	}
	return tx.Exec(`INSERT INTO report_buckets (grain,period,`+dimensions+","+values+`)
  SELECT ?,?,`+fields+","+sums()+` FROM report_buckets
  WHERE grain=? AND period>=? AND period<? GROUP BY `+group, dst, from, src, from, until).Error
}

// 每次在单个事务内替换整个受影响分钟、所属小时及日期，不在旧金额上累加。
// 北京时间凌晨一点后，历史小时从明细重建并回收该小时分钟小计。
func rebuild(tx *gorm.DB, ranges []span, compact bool, rows []Bucket) error {
	hour := ranges[0].from.Truncate(time.Hour)
	next := hour.Add(time.Hour)
	day := telephony.CallDay(hour).UTC()
	for _, s := range ranges {
		if err := clearRange(tx, minute, s.from, s.until); err != nil {
			return err
		}
	}
	if compact {
		if err := clearRange(tx, Hour, hour, next); err != nil {
			return err
		}
	}
	if len(rows) > 0 {
		if err := tx.CreateInBatches(rows, 300).Error; err != nil {
			return err
		}
	}
	if !compact {
		if err := rollup(tx, minute, Hour, hour, next); err != nil {
			return err
		}
	}
	if err := rollup(tx, Hour, PlatformHour, hour, next); err != nil {
		return err
	}
	if err := rollup(tx, Hour, Day, day, day.Add(24*time.Hour)); err != nil {
		return err
	}
	return rollup(tx, PlatformHour, PlatformDay, day, day.Add(24*time.Hour))
}

var snapshot = sql.TxOptions{Isolation: sql.LevelRepeatableRead}
