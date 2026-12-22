package telephony

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/account"
	"openvos/internal/opensips"
	"openvos/internal/validation"
)

func (e *ExtensionInput) Update(db *gorm.DB, id uint64) error {
	if err := e.validate(); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := account.LockAssignable(tx, e.AccountID); err != nil {
			return err
		}
		var current Extension
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&current, id).Error; err != nil {
			return err
		}
		if (current.Username != e.Username || current.Domain != e.Domain) && e.Password == "" {
			return validation.Error("修改话机号码或 SIP 域名时，请填写注册密码")
		}
		if current.AccountID != e.AccountID || current.Username != e.Username {
			if err := reviewDeviceMappings(tx, "extension_id", id); err != nil {
				return err
			}
		}
		if e.Password != "" {
			err := opensips.UpdateSubscriber(tx, e.OpenSIPSDatabase, current.Username, current.Domain, e.Username, e.Domain, e.Password)
			if err != nil {
				return err
			}
		}
		if e.Plan == nil {
			e.Plan = current.Plan
		}
		return tx.Model(&current).Select("Username", "Domain", "AccountID", "MaxCalls", "Enabled", "Plan").Updates(&e.Extension).Error
	})
}
