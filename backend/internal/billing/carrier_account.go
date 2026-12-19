package billing

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"

	"openvos/internal/validation"
)

// CarrierAccount 对应上游运营商的一个账单账号，可关联多个落地中继。
type CarrierAccount struct {
	ID          uint64  `json:"id,string"`
	Name        string  `json:"name" gorm:"size:64;not null;uniqueIndex:carrier_account,priority:1"`
	Number      string  `json:"number" gorm:"size:64;not null;uniqueIndex:carrier_account,priority:2"`
	RateGroupID *uint64 `json:"rateGroupId,string"`
}

func (a *CarrierAccount) validate(db *gorm.DB) error {
	a.Name, a.Number = strings.TrimSpace(a.Name), strings.TrimSpace(a.Number)
	if !validCarrierLabel(a.Name) || !validCarrierLabel(a.Number) {
		return validation.Error("请输入运营商名称和结算账号，每项限 64 字，不能包含控制字符")
	}
	return checkRateGroup(db, a.RateGroupID, Cost)
}

func validCarrierLabel(value string) bool {
	return value != "" && utf8.RuneCountInString(value) <= 64 && strings.IndexFunc(value, unicode.IsControl) < 0
}

func (a *CarrierAccount) Create(db *gorm.DB) error {
	if err := a.validate(db); err != nil {
		return err
	}
	a.ID = 0
	return db.Create(a).Error
}

func (a *CarrierAccount) Update(db *gorm.DB, id uint64) error {
	if err := a.validate(db); err != nil {
		return err
	}
	return updated(db.Model(&CarrierAccount{}).Where("id=?", id).Select("Name", "Number", "RateGroupID").Updates(a))
}
