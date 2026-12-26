package report

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/audit"
	"openvos/internal/telephony"
)

// 同一张队列表中保留三个独立的槽位，用于按小时回填、核对和手工重建。
const (
	history = telephony.ReportSlots + iota
	daily
	manual
)

// 旧版未为接入和选路拒绝写入分钟标记。升级时一次性补排历史小时，复用分批回填流程。
const summaryVersion = 2

type Progress struct {
	ID             uint8     `gorm:"primaryKey;autoIncrement:false"`
	SummaryVersion uint8     `gorm:"not null;default:0"`
	Daily          time.Time `gorm:"not null"`
	CheckedAt      *time.Time
	SucceededAt    *time.Time
	LastError      string `gorm:"size:160;not null"`
}

func (Progress) TableName() string { return "report_progress" }

type Status struct {
	Initialized bool       `json:"initialized"`
	CheckedAt   *time.Time `json:"checkedAt"`
	SucceededAt *time.Time `json:"succeededAt"`
	Delayed     bool       `json:"delayed"`
	Pending     int64      `json:"pending"`
	Backfill    int64      `json:"backfill"`
	Rebuild     int64      `json:"rebuild"`
	LastError   string     `json:"lastError,omitempty"`
}

// 页面只读任务进度和汇总，不访问话单及扣费流水。
func ReadStatus(db *gorm.DB, from, until time.Time) (Status, error) {
	var p Progress
	result := db.Limit(1).Find(&p)
	st := Status{Initialized: result.RowsAffected == 1, CheckedAt: p.CheckedAt, SucceededAt: p.SucceededAt, LastError: p.LastError}
	if result.Error != nil {
		return st, result.Error
	}
	st.Delayed = st.CheckedAt != nil && time.Since(*st.CheckedAt) >= 3*time.Minute
	err := db.Raw(`SELECT COUNT(DISTINCT IF(slot<?,minute,NULL)) AS pending,
    COUNT(IF(slot=?,1,NULL)) AS backfill, COUNT(DISTINCT IF(slot>?,minute,NULL)) AS rebuild
    FROM report_marks WHERE minute>=? AND minute<?`, history, history, history, from, until).
		Row().Scan(&st.Pending, &st.Backfill, &st.Rebuild)
	return st, err
}

func enqueue(db *gorm.DB, start, end time.Time, slot uint8) error {
	var marks []telephony.ReportMark
	for at := start.UTC().Truncate(time.Hour); at.Before(end); at = at.Add(time.Hour) {
		marks = append(marks, telephony.ReportMark{Minute: at, Slot: slot, Revision: 1})
	}
	if len(marks) == 0 {
		return nil
	}
	return db.Clauses(clause.OnConflict{DoUpdates: clause.Assignments(map[string]any{
		"revision": gorm.Expr("revision+1"),
	})}).CreateInBatches(marks, 240).Error
}

func RequestDay(db *gorm.DB, day, now time.Time) error {
	end := day.AddDate(0, 0, 1)
	if end.After(now) {
		end = now
	}
	return enqueue(db, day, end, manual)
}

// 初始化或统计口径变化时只查各表发起时间索引的两端，历史扫描分散在后续批次。
func seed(tx *gorm.DB) error {
	tables := []string{"call_records"}
	var months []telephony.CallArchiveMonth
	if err := tx.Find(&months).Error; err != nil {
		return err
	}
	for _, entry := range months {
		table, err := telephony.CallMonthTable(entry.Month)
		if err != nil {
			return err
		}
		tables = append(tables, table)
	}
	for _, table := range tables {
		var span struct{ FirstAt, LastAt *time.Time }
		if err := tx.Table(table).Select("MIN(created_at) AS first_at, MAX(created_at) AS last_at").Scan(&span).Error; err != nil {
			return err
		}
		if span.FirstAt != nil {
			if err := enqueue(tx, *span.FirstAt, span.LastAt.Truncate(time.Hour).Add(time.Hour), history); err != nil {
				return err
			}
		}
	}
	return nil
}

func schedule(db *gorm.DB, cutoff time.Time) error {
	// 北京时间 01:00 前仍保留前一日分钟小计，停机跨日则补齐漏跑的日期。
	boundary := telephony.CallDay(cutoff.Add(-time.Hour)).UTC()
	return db.Transaction(func(tx *gorm.DB) error {
		var p Progress
		err := tx.Take(&p, 1).Error
		missing := errors.Is(err, gorm.ErrRecordNotFound)
		if err != nil && !missing {
			return err
		}
		if missing || p.SummaryVersion < summaryVersion {
			if err := seed(tx); err != nil {
				return err
			}
			if missing {
				return tx.Create(&Progress{ID: 1, Daily: boundary, SummaryVersion: summaryVersion}).Error
			}
			// 版本和回填队列同事务提交。保留每日核对进度，仍按原计划补跑停机期间的日期。
			if err := tx.Model(&p).Update("summary_version", summaryVersion).Error; err != nil {
				return err
			}
		}
		if !p.Daily.Before(boundary) {
			return nil
		}
		if err := enqueue(tx, p.Daily, boundary, daily); err != nil {
			return err
		}
		return tx.Model(&p).Update("daily", boundary).Error
	}, &snapshot)
}

type job struct {
	hour  time.Time
	marks []telephony.ReportMark
}

// 每批优先处理新事件，同时给回填任务保留处理机会。相同小时只发布一次。
func pending(db *gorm.DB, cutoff time.Time) ([]job, bool, error) {
	var live, batch []telephony.ReportMark
	const liveLimit, batchLimit = 2048, 12
	if err := db.Where("minute<? AND slot<?", cutoff, history).Order("minute DESC").Limit(liveLimit).Find(&live).Error; err != nil {
		return nil, false, err
	}
	if err := db.Where("minute<? AND slot>=?", cutoff, history).Order("slot DESC, minute DESC").Limit(batchLimit).Find(&batch).Error; err != nil {
		return nil, false, err
	}
	var jobs []job
	more := len(live) == liveLimit || len(batch) == batchLimit
	index := map[time.Time]int{}
	for _, m := range append(live, batch...) {
		at := m.Minute.Truncate(time.Hour)
		i, ok := index[at]
		if !ok {
			if m.Slot < history && len(jobs) == batchLimit {
				more = true
				continue
			}
			i = len(jobs)
			index[at] = i
			jobs = append(jobs, job{hour: at})
		}
		jobs[i].marks = append(jobs[i].marks, m)
	}
	return jobs, more, nil
}

type span struct {
	from, until time.Time
}

// 合并相邻分钟。零散的迟到事件无需扫描两者之间所有话单。
func (j job) spans(cutoff time.Time) ([]span, bool) {
	compact := j.hour.Before(telephony.CallDay(cutoff.Add(-time.Hour)).UTC())
	var dirty [60]bool
	for _, m := range j.marks {
		if compact || m.Slot >= history {
			end := j.hour.Add(time.Hour)
			if end.After(cutoff) {
				end = cutoff
			}
			return []span{{j.hour, end}}, compact
		}
		dirty[m.Minute.Minute()] = true
	}
	var ranges []span
	for i, changed := range dirty {
		if !changed {
			continue
		}
		at := j.hour.Add(time.Duration(i) * time.Minute)
		if i == 0 || !dirty[i-1] {
			ranges = append(ranges, span{from: at})
		}
		ranges[len(ranges)-1].until = at.Add(time.Minute)
	}
	return ranges, false
}

func (j job) publish(db *gorm.DB, cutoff time.Time) error {
	ranges, compact := j.spans(cutoff)
	from, until := ranges[0].from, ranges[len(ranges)-1].until
	// MariaDB 快照隔离会拒绝修改在扫描期间已变化的标记（错误 1020）。
	// 在同一把调度锁下先结束只读快照，再以已提交读发布并比对最新版本。
	var rows []Bucket
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		rows, err = readSource(tx, ranges, compact)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := rebuild(tx, ranges, compact, rows); err != nil {
			return err
		}
		// 只确认扫描前看到的版本。扫描期间新到的应答和挂断保留在队列中。
		keys := make([][]any, 0, len(j.marks))
		for _, m := range j.marks {
			keys = append(keys, []any{m.Minute, m.Slot, m.Revision})
		}
		return tx.Exec("DELETE FROM report_marks WHERE minute>=? AND minute<? AND (minute,slot,revision) IN ?", from, until, keys).Error
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
}

func describe(jobs []job, cutoff time.Time) string {
	start, end := cutoff, time.Time{}
	kinds := map[uint8]bool{}
	for _, j := range jobs {
		ranges, _ := j.spans(cutoff)
		a, b := ranges[0].from, ranges[len(ranges)-1].until
		if a.Before(start) {
			start = a
		}
		if b.After(end) {
			end = b
		}
		for _, m := range j.marks {
			kinds[m.Slot] = true
		}
	}
	label := "话务与收支汇总"
	if kinds[history] {
		label += "、历史回填"
	}
	if kinds[daily] {
		label += "、每日核对"
	}
	if kinds[manual] {
		label += "、指定日期重建"
	}
	const layout = "2006-01-02 15:04"
	return fmt.Sprintf("%s，涉及发起时段 %s 至 %s（不含）", label, start.In(telephony.CallTimeZone).Format(layout), end.In(telephony.CallTimeZone).Format(layout))
}

// 使用同一物理连接持有命名锁，避免多进程重复发布或覆盖较新的结果。
func Tick(db *gorm.DB, now time.Time) (bool, error) {
	cutoff := now.UTC().Truncate(time.Minute)
	catchUp := false
	err := db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{NewDB: true})
		var locked int
		if err := conn.Raw("SELECT GET_LOCK('openvos.call_reports',0)").Scan(&locked).Error; err != nil || locked != 1 {
			return err
		}
		defer conn.WithContext(context.Background()).Exec("SELECT RELEASE_LOCK('openvos.call_reports')")
		if err := conn.Model(&audit.Entry{}).Where("resource='reports' AND action='schedule' AND status=0").
			Updates(map[string]any{"status": 500, "detail": gorm.Expr("CONCAT(detail, '，上次任务中断，结束时间未知')")}).Error; err != nil {
			return err
		}
		var err error
		catchUp, err = process(conn, cutoff)
		return err
	})
	return catchUp, err
}

// 时间从本轮检查开始计。空闲检查不写日志，准备阶段出错也要留下失败记录。
func process(conn *gorm.DB, cutoff time.Time) (more bool, err error) {
	entry := audit.Entry{CreatedAt: time.Now().UTC(), Resource: "reports", Action: "schedule", Operator: "系统", Detail: "安排呼叫报表汇总"}
	var jobs []job
	done := 0
	defer func() {
		if recover() != nil {
			err = errors.New("呼叫报表任务异常中止")
		}
		if err == nil && len(jobs) == 0 {
			return
		}
		finished := time.Now().UTC()
		entry.FinishedAt = &finished
		entry.Status = 200
		if len(jobs) != 0 {
			entry.Detail += fmt.Sprintf("，已完成 %d/%d 个小时分区", done, len(jobs))
		}
		fields := map[string]any{"last_error": ""}
		if err != nil {
			entry.Status = 500
			entry.Detail += "，未完成部分将重试"
			fields["last_error"] = "汇总未完成，将自动重试，请查看系统日志"
		} else {
			fields["succeeded_at"] = finished
			fields["checked_at"] = cutoff
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(conn.Statement.Context), 5*time.Second)
		defer cancel()
		finishErr := conn.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if entry.ID == 0 {
				if e := tx.Create(&entry).Error; e != nil {
					return e
				}
			} else if e := tx.Model(&entry).Select("Status", "FinishedAt", "Detail").Updates(&entry).Error; e != nil {
				return e
			}
			return tx.Model(&Progress{}).Where("id=1").Updates(fields).Error
		})
		err = errors.Join(err, finishErr)
	}()

	if err = schedule(conn, cutoff); err != nil {
		return false, err
	}
	entry.Detail = "读取呼叫报表待处理时段"
	jobs, more, err = pending(conn, cutoff)
	if err != nil {
		return false, err
	}
	if len(jobs) == 0 {
		return false, conn.Model(&Progress{}).Where("id=1").Updates(map[string]any{"checked_at": cutoff, "last_error": ""}).Error
	}
	entry.Detail = describe(jobs, cutoff)
	if err = conn.Create(&entry).Error; err != nil {
		return false, err
	}
	for _, j := range jobs {
		if err = j.publish(conn, cutoff); err != nil {
			entry.Detail += "，出错小时 " + j.hour.In(telephony.CallTimeZone).Format("2006-01-02 15:04")
			return false, err
		}
		done++
	}
	return more, nil
}

// 启动即补跑。定时器在前一轮结束后调度，历史积压按小批次追赶。
func Run(ctx context.Context, db *gorm.DB, log *zap.Logger) {
	for ctx.Err() == nil {
		start := time.Now()
		more, err := Tick(db.WithContext(ctx), start)
		delay := time.Until(time.Now().Truncate(time.Minute).Add(time.Minute))
		if err != nil && ctx.Err() == nil {
			log.Error("呼叫报表汇总失败，下一分钟重试", zap.Error(err))
		} else if more || time.Since(start) >= time.Minute {
			delay = time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
