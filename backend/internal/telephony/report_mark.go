package telephony

import (
	"time"

	"gorm.io/gorm"
)

// ReportMark 只记录需要重算的发起分钟。分散并发写入，避免所有呼叫等待同一行。
type ReportMark struct {
	Minute   time.Time `gorm:"primaryKey;autoCreateTime:false"`
	Slot     uint8     `gorm:"primaryKey;autoIncrement:false;index"`
	Revision uint64    `gorm:"not null"`
}

const ReportSlots = 32

// 新话单及后续事件与标记同事务提交，归档用原生 SQL 搬迁不触发回调。
func (r *CallRecord) AfterCreate(tx *gorm.DB) error {
	if r.Rejected {
		return nil
	}
	return r.markReport(tx)
}

func (r *CallRecord) markReport(tx *gorm.DB) error {
	return tx.Exec(`INSERT INTO report_marks (minute, slot, revision) VALUES (?, ?, 1)
   ON DUPLICATE KEY UPDATE revision=revision+1`, r.CreatedAt.UTC().Truncate(time.Minute), r.ID%ReportSlots).Error
}
