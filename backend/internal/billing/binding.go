package billing

import (
	"gorm.io/gorm"

	"openvos/internal/validation"
)

// Binding 单独修改绑定，避免编辑中继地址时覆盖其他管理员刚设置的价格。
type Binding struct {
	Target  string `json:"target"`
	GroupID uint64 `json:"groupId,string"`
	Clear   bool   `json:"clear"`
}

func (b *Binding) Update(db *gorm.DB, id uint64) error {
	if b.Clear != (b.GroupID == 0) {
		return validation.Error("请选择费率组或明确解除绑定")
	}
	table, kind := "accounts", Sale
	switch b.Target {
	case "account":
	case "carrier":
		table, kind = "trunks", Cost
	case "customer":
		table = "trunks"
	default:
		return validation.Error("请选择账户或中继")
	}
	var groupID *uint64
	if !b.Clear {
		groupID = &b.GroupID
		if err := checkRateGroup(db, groupID, kind); err != nil {
			return err
		}
	}
	query := db.Table(table).Where("id=?", id)
	if table == "trunks" {
		query = query.Where("kind=?", b.Target)
	} else {
		query = query.Where("closed=0")
	}
	return updated(query.Update("rate_group_id", groupID))
}

func checkRateGroup(db *gorm.DB, id *uint64, kind string) error {
	if id == nil {
		return nil
	}
	var n int64
	if err := db.Model(&RateGroup{}).Where("id=? AND kind=?", *id, kind).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return validation.Error("费率组不存在或类型不匹配")
	}
	return nil
}
