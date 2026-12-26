package telephony

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/billing"
)

var CallTimeZone = billing.BusinessTimeZone

type CallArchiveMonth struct {
	Month string `gorm:"type:char(6);primaryKey"`
}

type CallArchiveLocation struct {
	ID    uint64 `gorm:"primaryKey;autoIncrement:false"`
	Month string `gorm:"type:char(6);not null"`
}

func CallMonthTable(month string) (string, error) {
	if _, err := time.Parse("200601", month); err != nil || len(month) != 6 || month[:4] < "1000" {
		return "", errors.New("无效的话单月份")
	}
	return "call_records_" + month, nil
}

func CallDay(now time.Time) time.Time {
	local := now.In(CallTimeZone)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, CallTimeZone)
}

// 在同一可重复读事务里检查当前表和归档月表，归档搬迁时也不会漏查。
func HasCallHistory(tx *gorm.DB, condition string, args ...any) (bool, error) {
	var months []string
	if err := tx.Model(&CallArchiveMonth{}).Order("month DESC").Pluck("month", &months).Error; err != nil {
		return false, err
	}
	tables := []string{"call_records"}
	for _, month := range months {
		table, err := CallMonthTable(month)
		if err != nil {
			return false, err
		}
		tables = append(tables, table)
	}
	for _, table := range tables {
		var found int
		result := tx.Table(table).Select("1").Where("rejected=0").Where(condition, args...).Limit(1).Scan(&found)
		if result.Error != nil || found == 1 {
			return found == 1, result.Error
		}
	}
	return false, nil
}

// ArchiveCalls 将截止日之前的记录逐批迁移，原主键继续关联扣费流水与迟到信令。
func ArchiveCalls(db *gorm.DB, cutoff time.Time) (int64, error) {
	var moved int64
	var columns gorm.Statement
	columns.DB = db
	if err := columns.Parse(&CallRecord{}); err != nil {
		return 0, err
	}
	var writable []string
	for _, name := range columns.Schema.DBNames {
		if columns.Schema.FieldsByDBName[name].Creatable {
			writable = append(writable, name)
		}
	}
	// 生成列随归档记录的接听与结束时间重新计算。
	columnSQL := "`" + strings.Join(writable, "`,`") + "`"
	for {
		var first struct{ CreatedAt time.Time }
		err := db.Model(&CallRecord{}).Select("created_at").Where("created_at < ?", cutoff.UTC()).
			Order("created_at").Take(&first).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return moved, nil
		}
		if err != nil {
			return moved, err
		}
		month := first.CreatedAt.In(CallTimeZone).Format("200601")
		table, err := CallMonthTable(month)
		if err != nil {
			return moved, err
		}
		entry := CallArchiveMonth{Month: month}
		if err := db.Where("month=?", month).Take(&entry).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			if err := db.Exec("CREATE TABLE IF NOT EXISTS " + table + " LIKE call_records").Error; err != nil {
				return moved, err
			}
			if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&entry).Error; err != nil {
				return moved, err
			}
		} else if err != nil {
			return moved, err
		}

		start, _ := time.ParseInLocation("200601", month, CallTimeZone)
		end := start.AddDate(0, 1, 0)
		if cutoff.Before(end) {
			end = cutoff
		}
		for {
			n, err := archiveCallBatch(db, month, table, columnSQL, start.UTC(), end.UTC())
			if err != nil {
				return moved, err
			}
			moved += n
			if n < 1000 {
				break
			}
		}
	}
}

func archiveCallBatch(db *gorm.DB, month, table, columns string, start, end time.Time) (int64, error) {
	var count int64
	err := db.Transaction(func(tx *gorm.DB) error {
		var ids []uint64
		if err := tx.Model(&CallRecord{}).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("created_at >= ? AND created_at < ?", start, end).
			Order("created_at, id").Limit(1000).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
			return err
		}
		result := tx.Exec("INSERT INTO "+table+" ("+columns+") SELECT "+columns+" FROM call_records WHERE id IN ?", ids)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != int64(len(ids)) {
			return fmt.Errorf("话单归档写入条数不一致")
		}
		if err := tx.Exec("INSERT INTO call_archive_locations (id, month) SELECT id, ? FROM call_records WHERE id IN ?", month, ids).Error; err != nil {
			return err
		}
		result = tx.Exec("DELETE FROM call_records WHERE id IN ?", ids)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != int64(len(ids)) {
			return fmt.Errorf("话单归档迁出条数不一致")
		}
		count = result.RowsAffected
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// RunCallArchive 启动时补跑已到期的归档，之后每天本地时间 02:00 执行。
func RunCallArchive(ctx context.Context, db *gorm.DB, log *zap.Logger) {
	for ctx.Err() == nil {
		now := time.Now().In(CallTimeZone)
		cutoff := CallDay(now)
		if now.Hour() < 2 {
			cutoff = cutoff.AddDate(0, 0, -1)
		}
		count, err := ArchiveCalls(db.WithContext(ctx), cutoff)
		next := cutoff.AddDate(0, 0, 1).Add(2 * time.Hour)
		if err != nil && ctx.Err() == nil {
			log.Error("话单归档失败，5 分钟后重试", zap.Error(err))
			next = time.Now().Add(5 * time.Minute)
		} else if count > 0 {
			log.Info("话单归档完成", zap.Int64("records", count))
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
