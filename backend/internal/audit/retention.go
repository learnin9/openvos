package audit

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/validation"
)

const defaultRetentionDays = 90

var TimeZone = time.FixedZone("UTC+08:00", 8*60*60)

type Settings struct {
	ID            uint8 `json:"-" gorm:"primaryKey;autoIncrement:false"`
	RetentionDays int   `json:"retentionDays" gorm:"not null"`
}

func (Settings) TableName() string { return "audit_settings" }

func Register(db *gorm.DB) error {
	if err := db.AutoMigrate(&Entry{}, &Settings{}); err != nil {
		return err
	}
	defaults := Settings{ID: 1, RetentionDays: defaultRetentionDays}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&defaults).Error
}

func ReadSettings(db *gorm.DB) (Settings, error) {
	var settings Settings
	err := db.Take(&settings, 1).Error
	if err == nil && !validRetentionDays(settings.RetentionDays) {
		err = fmt.Errorf("系统日志保留天数配置无效：%d", settings.RetentionDays)
	}
	return settings, err
}

func SaveRetention(db *gorm.DB, days int) error {
	if !validRetentionDays(days) {
		return validation.Error("系统日志保留天数须为 1 至 3650 的整数")
	}
	return db.Model(&Settings{}).Where("id = ?", 1).Update("retention_days", days).Error
}

func validRetentionDays(days int) bool { return days >= 1 && days <= 3650 }

func Day(now time.Time) time.Time {
	local := now.In(TimeZone)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, TimeZone)
}

// Cutoff 返回仍在保留期内的第一天，保留天数包含当天。
func (s Settings) Cutoff(now time.Time) time.Time {
	return Day(now).AddDate(0, 0, 1-s.RetentionDays).UTC()
}

// Prune 每批重新读取并锁定配置，避免与保存保留天数并发时沿用旧设置。
func Prune(db *gorm.DB, now time.Time) (int64, error) {
	const batchSize = 1000
	var removed int64
	for {
		var count int64
		err := db.Transaction(func(tx *gorm.DB) error {
			settings, err := ReadSettings(tx.Clauses(clause.Locking{Strength: "UPDATE"}))
			if err != nil {
				return err
			}
			result := tx.Exec("DELETE FROM operation_logs WHERE created_at < ? ORDER BY created_at, id LIMIT ?", settings.Cutoff(now), batchSize)
			count = result.RowsAffected
			return result.Error
		}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			return removed, err
		}
		removed += count
		if count < batchSize {
			return removed, nil
		}
	}
}

func RunRetention(ctx context.Context, db *gorm.DB, log *zap.Logger) {
	for ctx.Err() == nil {
		count, err := Prune(db.WithContext(ctx), time.Now())
		delay := time.Hour
		if err != nil && ctx.Err() == nil {
			log.Error("系统日志清理失败，5 分钟后重试", zap.Error(err))
			delay = 5 * time.Minute
		}
		if count > 0 {
			log.Info("已清理过期系统日志", zap.Int64("records", count))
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
