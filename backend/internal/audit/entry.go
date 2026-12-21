package audit

import "time"

// Entry 记录管理端操作。状态为零表示已登记请求，但结果尚未写入。
type Entry struct {
	ID          uint64     `json:"id,string"`
	CreatedAt   time.Time  `json:"createdAt" gorm:"not null;index"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
	Operator    string     `json:"operator" gorm:"size:64;not null"`
	IP          string     `json:"ip" gorm:"size:45;not null;index"`
	Resource    string     `json:"resource" gorm:"size:32;not null;index;index:operation_task_status,priority:1"`
	Action      string     `json:"action" gorm:"size:16;not null;index:operation_task_status,priority:2"`
	TargetID    uint64     `json:"targetId,string,omitempty" gorm:"not null"`
	TargetLabel string     `json:"targetLabel,omitempty" gorm:"-"`
	Detail      string     `json:"detail" gorm:"size:240;not null"`
	Status      int        `json:"status" gorm:"not null;index:operation_task_status,priority:3"`
}

func (Entry) TableName() string { return "operation_logs" }
