package account

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"openvos/internal/billing"
	"openvos/internal/validation"
)

type Account struct {
	ID          uint64        `json:"id,string"`
	Code        string        `json:"code"`
	Name        string        `json:"name"`
	BillingMode string        `json:"billingMode"`
	RateGroupID *uint64       `json:"rateGroupId,string" gorm:"->"`
	Balance     billing.Money `json:"balance" gorm:"->;not null;default:0"`
	Enabled     bool          `json:"enabled"`
}

var code = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

func (a *Account) Create(db *gorm.DB) error {
	if a.Balance != 0 {
		return validation.Error("新账户余额为零，请通过人工充值入账")
	}
	a.Name = strings.TrimSpace(a.Name)
	if !code.MatchString(a.Code) || a.Name == "" || utf8.RuneCountInString(a.Name) > 128 || (a.BillingMode != "prepaid" && a.BillingMode != "postpaid") {
		return validation.Error("请检查账户编码、名称和付费模式")
	}
	a.ID = 0
	return db.Create(a).Error
}
