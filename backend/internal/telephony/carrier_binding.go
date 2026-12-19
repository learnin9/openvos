package telephony

import (
	"errors"

	"gorm.io/gorm"

	"openvos/internal/billing"
	"openvos/internal/validation"
)

type CarrierBinding struct {
	AccountID uint64 `json:"carrierAccountId,string"`
	Clear     bool   `json:"clear"`
}

func (b *CarrierBinding) Update(db *gorm.DB, trunkID uint64) error {
	if b.Clear != (b.AccountID == 0) {
		return validation.Error("请选择结算账户或明确解除绑定")
	}
	var accountID *uint64
	if !b.Clear {
		var account billing.CarrierAccount
		err := db.Select("id").Take(&account, b.AccountID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return validation.Error("结算账户不存在")
		}
		if err != nil {
			return err
		}
		accountID = &account.ID
	}
	result := db.Table("trunks").Where("id=? AND kind='carrier'", trunkID).Update("carrier_account_id", accountID)
	if result.Error == nil && result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}
