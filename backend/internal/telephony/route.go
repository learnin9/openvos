package telephony

import (
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/validation"
)

type InboundRoute struct {
	ID            uint64  `json:"id,string"`
	SourceTrunkID uint64  `json:"sourceTrunkId,string"`
	DID           string  `json:"did" gorm:"column:did"`
	AccountID     uint64  `json:"accountId,string"`
	ExtensionID   *uint64 `json:"extensionId,string"`
	TargetTrunkID *uint64 `json:"targetTrunkId,string"`
	Enabled       bool    `json:"enabled"`
}

type OutboundRoute struct {
	ID            uint64 `json:"id,string"`
	AccountID     uint64 `json:"accountId,string"`
	Prefix        string `json:"prefix"`
	Priority      uint32 `json:"priority"`
	TargetTrunkID uint64 `json:"targetTrunkId,string"`
	Enabled       bool   `json:"enabled"`
}

func checkCarrier(db *gorm.DB, id uint64) error {
	var carrier struct{ ID uint64 }
	err := db.Table("trunks").Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id=? AND kind='carrier'", id).Take(&carrier).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return validation.Error("请选择运营商中继")
	}
	return err
}

func (r *InboundRoute) Create(db *gorm.DB) error {
	return r.write(db, 0)
}

func (r *InboundRoute) Update(db *gorm.DB, id uint64) error {
	if id == 0 {
		return gorm.ErrRecordNotFound
	}
	return r.write(db, id)
}

func (r *InboundRoute) write(db *gorm.DB, id uint64) error {
	if !digits.MatchString(r.DID) || r.AccountID == 0 || (r.ExtensionID == nil) == (r.TargetTrunkID == nil) {
		return validation.Error("请输入完整数字 DID，并选择本账户的一台话机或一条客户中继")
	}
	// 组合外键保证目标归属，运营商中继没有 account_id。
	r.ID = id
	return writeRoute(db, r.SourceTrunkID, id, r)
}

func (r *OutboundRoute) Create(db *gorm.DB) error {
	return r.write(db, 0)
}

func (r *OutboundRoute) Update(db *gorm.DB, id uint64) error {
	if id == 0 {
		return gorm.ErrRecordNotFound
	}
	return r.write(db, id)
}

func (r *OutboundRoute) write(db *gorm.DB, id uint64) error {
	if !digits.MatchString(r.Prefix) || r.AccountID == 0 {
		return validation.Error("请选择账户并填写数字前缀")
	}
	r.ID = id
	return writeRoute(db, r.TargetTrunkID, id, r)
}

func writeRoute(db *gorm.DB, carrierID, id uint64, route any) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := checkCarrier(tx, carrierID); err != nil {
			return err
		}
		if id == 0 {
			return tx.Create(route).Error
		}
		// 必须写入空目标、零优先级和停用状态。更新不存在的 ID 不得插入新记录。
		result := tx.Model(route).Where("id=?", id).Select("*").Omit("id").Updates(route)
		if result.Error == nil && result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return result.Error
	})
}

type Preview struct {
	AccountID uint64 `json:"accountId,string"`
	Number    string `json:"number"`
}

type Match struct {
	Code     string `json:"code"`
	Prefix   string `json:"prefix"`
	Priority uint32 `json:"priority"`
}

func (p Preview) Lookup(db *gorm.DB) (Match, error) {
	var result Match
	if p.AccountID == 0 || !digits.MatchString(p.Number) {
		return result, validation.Error("请选择账户并填写被叫号码")
	}
	err := outboundRoutes(db, p.Number).Select("t.code,r.prefix,r.priority").
		Where("r.account_id=?", p.AccountID).Take(&result).Error
	return result, err
}

func outboundRoutes(db *gorm.DB, number string) *gorm.DB {
	return db.Table("outbound_routes AS r").
		Joins("JOIN accounts a ON a.id=r.account_id AND a.enabled=1").
		Joins("JOIN trunks t ON t.id=r.target_trunk_id AND t.kind='carrier' AND t.allow_send=1").
		Where("r.enabled=1 AND ? LIKE CONCAT(r.prefix,'%')", number).
		Order("CHAR_LENGTH(r.prefix) DESC,r.priority DESC")
}
