package billing

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"

	"openvos/internal/validation"
)

// CarrierAccount 对应上游运营商的一个账单账号，可关联多个落地中继。
type CarrierAccount struct {
	CarrierProfile
	AlertThreshold *Money `json:"alertThreshold"`
	Balance        Money  `json:"balance" gorm:"->;not null;default:0"`
	CreditLimit    Money  `json:"creditLimit" gorm:"not null;default:0"`
	Enabled        *bool  `json:"enabled" gorm:"not null;default:true"`
}

type CarrierProfile struct {
	ID           uint64  `json:"id,string"`
	Name         string  `json:"name" gorm:"size:64;not null;uniqueIndex:carrier_account,priority:1"`
	Number       string  `json:"number" gorm:"size:64;not null;uniqueIndex:carrier_account,priority:2"`
	RateGroupID  *uint64 `json:"rateGroupId,string"`
	BillingMode  string  `json:"billingMode" gorm:"size:8;not null;default:postpaid"`
	CheckBalance *bool   `json:"checkBalance" gorm:"not null;default:false"`
}

// 编辑时未传阈值保留原配置，显式 null 关闭告警，"0" 在欠费时告警。
type CarrierUpdate struct {
	CarrierProfile
	AlertThreshold json.RawMessage `json:"alertThreshold"`
}

func (a *CarrierAccount) validate(db *gorm.DB) error {
	a.Name, a.Number = strings.TrimSpace(a.Name), strings.TrimSpace(a.Number)
	if !validCarrierLabel(a.Name) || !validCarrierLabel(a.Number) {
		return validation.Error("请输入运营商名称和结算账号，每项限 64 字，不能包含控制字符")
	}
	if a.BillingMode != "" && a.BillingMode != "prepaid" && a.BillingMode != "postpaid" {
		return validation.Error("请选择预付费或后付费")
	}
	if a.AlertThreshold != nil && !ValidCreditLimit(*a.AlertThreshold) {
		return validation.Error("余额告警阈值须为非负金额且小于 100 万元")
	}
	return checkRateGroup(db, a.RateGroupID, Cost)
}

func validCarrierLabel(value string) bool {
	return value != "" && utf8.RuneCountInString(value) <= 64 && strings.IndexFunc(value, unicode.IsControl) < 0
}

func (a *CarrierAccount) Create(db *gorm.DB) error {
	if a.Balance != 0 {
		return validation.Error("新结算账户余额为零，请通过人工充值入账")
	}
	if !ValidCreditLimit(a.CreditLimit) {
		return validation.Error("欠费额度须为非负金额且小于 100 万元")
	}
	if a.BillingMode == "" {
		a.BillingMode = "postpaid"
	}
	if err := a.validate(db); err != nil {
		return err
	}
	a.ID = 0
	return db.Create(a).Error
}

func (p *CarrierUpdate) Update(db *gorm.DB, id uint64) error {
	a := &CarrierAccount{CarrierProfile: p.CarrierProfile}
	if a.ID != 0 && a.ID != id {
		return validation.Error("结算账户与修改目标不一致")
	}
	// 旧版管理端只提交名称、账号和费率组，不能因此关闭已有的校验或告警。
	fields := []string{"Name", "Number", "RateGroupID"}
	if a.BillingMode != "" {
		fields = append(fields, "BillingMode")
	}
	if a.CheckBalance != nil {
		fields = append(fields, "CheckBalance")
	}
	if p.AlertThreshold != nil {
		if err := json.Unmarshal(p.AlertThreshold, &a.AlertThreshold); err != nil {
			return validation.Error("告警阈值须为非负金额，最多六位小数")
		}
		fields = append(fields, "AlertThreshold")
	}
	if err := a.validate(db); err != nil {
		return err
	}
	return updated(db.Model(&CarrierAccount{}).Where("id=?", id).Select(fields).Updates(a))
}

func ValidCreditLimit(limit Money) bool {
	return limit >= 0 && limit < 1_000_000_000_000
}

type CreditLimitInput struct {
	Limit *Money `json:"creditLimit"`
}

func (p *CreditLimitInput) Update(db *gorm.DB, id uint64) error {
	return p.SetLimit(db.Model(&CarrierAccount{}), id)
}

func (p *CreditLimitInput) SetLimit(query *gorm.DB, id uint64) error {
	if p.Limit == nil || !ValidCreditLimit(*p.Limit) {
		return validation.Error("请填写非负的欠费额度，须小于 100 万元")
	}
	return updated(query.Where("id=?", id).Update("credit_limit", *p.Limit))
}
