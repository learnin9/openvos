package account

import (
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"openvos/internal/billing"
	"openvos/internal/validation"
)

type Account struct {
	ID   uint64 `json:"id,string"`
	Code string `json:"code"`
	Profile
	RateGroupID *uint64       `json:"rateGroupId,string" gorm:"->"`
	Balance     billing.Money `json:"balance" gorm:"->;not null;default:0"`
	CreditLimit billing.Money `json:"creditLimit" gorm:"not null;default:0"`
	Enabled     bool          `json:"enabled"`
}

type Profile struct {
	Name        string `json:"name"`
	BillingMode string `json:"billingMode"`
	Email       string `json:"email" gorm:"size:254;not null;default:''"`
	Mobile      string `json:"mobile" gorm:"size:21;not null;default:''"`
	Company     string `json:"company" gorm:"size:128;not null;default:''"`
}

var code = regexp.MustCompile(`^[\p{Han}a-zA-Z0-9_.-]{1,64}$`)
var mobile = regexp.MustCompile(`^\+?[0-9]{5,20}$`)

func (p *Profile) validate() error {
	p.Name = strings.TrimSpace(p.Name)
	p.Email = strings.TrimSpace(p.Email)
	p.Mobile = strings.TrimSpace(p.Mobile)
	p.Company = strings.TrimSpace(p.Company)
	if p.Name == "" || utf8.RuneCountInString(p.Name) > 128 || (p.BillingMode != "prepaid" && p.BillingMode != "postpaid") {
		return validation.Error("请检查账户名称和付费模式")
	}
	if p.Email != "" {
		addr, err := mail.ParseAddress(p.Email)
		if err != nil || addr.Address != p.Email || len(p.Email) > 254 {
			return validation.Error("请输入有效的邮箱地址")
		}
	}
	if p.Mobile != "" && !mobile.MatchString(p.Mobile) {
		return validation.Error("请输入有效的手机号码，可包含国际区号")
	}
	if utf8.RuneCountInString(p.Company) > 128 {
		return validation.Error("公司名称最多 128 个字符")
	}
	return nil
}

func (p *Profile) Update(db *gorm.DB, id uint64) error {
	if err := p.validate(); err != nil {
		return err
	}
	result := db.Model(&Account{}).Where("id=?", id).Updates(map[string]any{
		"name": p.Name, "billing_mode": p.BillingMode, "email": p.Email, "mobile": p.Mobile, "company": p.Company,
	})
	if result.Error == nil && result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}

func (a *Account) Create(db *gorm.DB) error {
	if a.Balance != 0 {
		return validation.Error("新账户余额为零，请通过人工充值入账")
	}
	if !validCreditLimit(a.CreditLimit) {
		return validation.Error("欠费额度须为非负金额且小于 100 万元")
	}
	if !code.MatchString(a.Code) {
		return validation.Error("账户编码须为 1 至 64 个字符，仅支持汉字、英文字母、数字、点、横线或下划线")
	}
	if err := a.Profile.validate(); err != nil {
		return err
	}
	a.ID = 0
	return db.Create(a).Error
}

type CreditLimitInput struct {
	Limit *billing.Money `json:"creditLimit"`
}

func (p *CreditLimitInput) Update(db *gorm.DB, id uint64) error {
	if p.Limit == nil || !validCreditLimit(*p.Limit) {
		return validation.Error("请填写非负的欠费额度，须小于 100 万元")
	}
	result := db.Model(&Account{}).Where("id=?", id).Update("credit_limit", *p.Limit)
	if result.Error == nil && result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}

func validCreditLimit(limit billing.Money) bool {
	return limit >= 0 && limit < 1_000_000_000_000
}
