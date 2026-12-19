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
	if !digits.MatchString(r.DID) || r.AccountID == 0 || (r.ExtensionID == nil) == (r.TargetTrunkID == nil) {
		return validation.Error("请输入完整数字 DID，并选择本账户的一台话机或一条客户中继")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := checkCarrier(tx, r.SourceTrunkID); err != nil {
			return err
		}
		// 组合外键保证目标归属，运营商中继没有 account_id。
		r.ID = 0
		return tx.Create(r).Error
	})
}

func (r *OutboundRoute) Create(db *gorm.DB) error {
	if !digits.MatchString(r.Prefix) || r.AccountID == 0 {
		return validation.Error("请选择账户并填写数字前缀")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := checkCarrier(tx, r.TargetTrunkID); err != nil {
			return err
		}
		r.ID = 0
		return tx.Create(r).Error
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
	err := db.Table("outbound_routes AS r").Select("t.code,r.prefix,r.priority").
		Joins("JOIN accounts a ON a.id=r.account_id AND a.enabled=1").
		Joins("JOIN trunks t ON t.id=r.target_trunk_id AND t.kind='carrier' AND t.allow_send=1").
		Where("r.enabled=1 AND r.account_id=? AND ? LIKE CONCAT(r.prefix,'%')", p.AccountID, p.Number).
		Order("CHAR_LENGTH(r.prefix) DESC,r.priority DESC").Take(&result).Error
	return result, err
}
