package telephony

import (
	"time"

	"gorm.io/gorm"
)

// CallRecord 保存呼叫请求和同机信令事件。未收到的事件保留空时间。
type CallRecord struct {
	ID         uint64     `json:"id,string"`
	CreatedAt  time.Time  `json:"createdAt" gorm:"not null"`
	Direction  string     `json:"direction" gorm:"size:8;not null;index"`
	Account    string     `json:"account" gorm:"size:64;not null"`
	Carrier    string     `json:"carrier" gorm:"size:32;not null"`
	Caller     string     `json:"caller" gorm:"size:128;not null"`
	Called     string     `json:"called" gorm:"size:64;not null"`
	Target     string     `json:"target" gorm:"size:160;not null"`
	CallID     string     `json:"callId" gorm:"size:255;not null"`
	AnsweredAt *time.Time `json:"answeredAt"`
	EndedAt    *time.Time `json:"endedAt"`
	EndedBy    string     `json:"endedBy" gorm:"size:12;not null;default:''"`
	SIPCode    uint16     `json:"sipCode" gorm:"column:sip_code;not null;default:0"`
}

// RecordEvent 按平台记录 ID 和原始 Call-ID 同时匹配。重传不覆盖首次时间，
// 异步 BYE 先到时仍允许补齐应答，已失败的请求不能再变为接通。
func RecordEvent(db *gorm.DB, id uint64, callID string, code int, endedBy string, at time.Time) error {
	query := db.Model(&CallRecord{}).Where("id=? AND BINARY call_id=?", id, callID)
	if code >= 200 && code < 300 {
		return query.Where("answered_at IS NULL AND sip_code=0").
			Updates(map[string]any{"answered_at": at, "sip_code": code}).Error
	}
	fields := map[string]any{"ended_at": at, "ended_by": endedBy}
	if code >= 300 {
		query = query.Where("answered_at IS NULL")
		fields["sip_code"] = code
	}
	return query.Where("ended_at IS NULL").Updates(fields).Error
}
