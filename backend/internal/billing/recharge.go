package billing

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"openvos/internal/validation"
)

type Recharge struct {
	ID               uint64    `json:"id,string"`
	CreatedAt        time.Time `json:"createdAt" gorm:"not null"`
	AccountID        uint64    `json:"accountId,string,omitempty" gorm:"not null;index"`
	CarrierAccountID uint64    `json:"carrierAccountId,string,omitempty" gorm:"not null;default:0;index"`
	CarrierName      string    `json:"carrierName,omitempty" gorm:"size:64;not null;default:''"`
	AccountCode      string    `json:"accountCode" gorm:"size:64;not null"`
	Reference        string    `json:"reference" gorm:"size:64;not null;uniqueIndex"`
	Amount           Money     `json:"amount" gorm:"not null"`
	BalanceBefore    Money     `json:"balanceBefore" gorm:"not null"`
	BalanceAfter     Money     `json:"balanceAfter" gorm:"not null"`
	Operator         string    `json:"operator" gorm:"size:64;not null"`
	Note             string    `json:"note" gorm:"size:200;not null"`
}

type RechargeInput struct {
	AccountID        uint64 `json:"accountId,string"`
	CarrierAccountID uint64 `json:"carrierAccountId,string"`
	CarrierName      string `json:"carrierName"`
	CarrierNumber    string `json:"carrierNumber"`
	Reference        string `json:"reference"`
	Amount           Money  `json:"amount"`
	Note             string `json:"note"`
}

var reference = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
var ErrReferenceConflict = errors.New("充值单号已用于其他入账，请先核对流水")

func ValidRechargeReference(value string) bool { return reference.MatchString(value) }

func (p RechargeInput) Credit(db *gorm.DB, operator string) (Recharge, bool, error) {
	var entry Recharge
	p.Reference = strings.TrimSpace(p.Reference)
	p.Note = strings.TrimSpace(p.Note)
	if (p.CarrierName != "" || p.CarrierNumber != "") && (p.CarrierAccountID == 0 || !validCarrierLabel(p.CarrierName) || !validCarrierLabel(p.CarrierNumber)) {
		return entry, false, validation.Error("请核对运营商名称和结算账号")
	}
	if (p.AccountID == 0) == (p.CarrierAccountID == 0) || !ValidRechargeReference(p.Reference) || utf8.RuneCountInString(p.Note) > 200 {
		return entry, false, validation.Error("请选择账户，单号限 1 至 64 位字母、数字、点、横线或下划线，备注限 200 字")
	}
	if p.Amount <= 0 || p.Amount >= 1_000_000_000_000 {
		return entry, false, validation.Error("充值金额须大于 0 且小于 100 万元")
	}
	replay := false
	err := db.Transaction(func(tx *gorm.DB) error {
		// 先锁定账户，串行处理同一余额的变动。响应丢失时同一单号可安全重试。
		account, err := lockBalance(tx, p.AccountID, p.CarrierAccountID)
		if err != nil {
			return err
		}
		err = tx.Where("reference=?", p.Reference).Take(&entry).Error
		if err == nil {
			if entry.AccountID != p.AccountID || entry.CarrierAccountID != p.CarrierAccountID || entry.Amount != p.Amount || entry.Note != p.Note {
				return ErrReferenceConflict
			}
			replay = true
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if account.Closed {
			return validation.Error("账户已注销，请恢复账户后再充值")
		}
		// 在行锁内核对确认页展示的上家。重试已成功的单号仍返回原回执。
		if p.CarrierNumber != "" && (p.CarrierNumber != account.Code || p.CarrierName != account.CarrierName) {
			return validation.Error("运营商名称或结算账号已变更，请刷新后重新核实付款对象")
		}
		postedAt := time.Now().UTC().Truncate(time.Millisecond)
		if p.AccountID != 0 {
			if err := account.settleMinimum(tx, postedAt); err != nil {
				return err
			}
		}
		if account.Balance > math.MaxInt64-p.Amount {
			return validation.Error("充值后余额超出范围")
		}
		// 与 MariaDB DATETIME(3) 对齐，首次回执和重试读取的流水时间完全一致。
		entry = Recharge{CreatedAt: postedAt, AccountID: p.AccountID, CarrierAccountID: p.CarrierAccountID,
			CarrierName: account.CarrierName, AccountCode: account.Code, Reference: p.Reference,
			Amount: p.Amount, BalanceBefore: account.Balance, BalanceAfter: account.Balance + p.Amount, Operator: operator, Note: p.Note}
		if err := tx.Create(&entry).Error; err != nil {
			return err
		}
		if account.MonthlyMinimumHold && entry.BalanceAfter > 0 {
			return tx.Table("accounts").Where("id=?", p.AccountID).
				Updates(map[string]any{"balance": entry.BalanceAfter, "monthly_minimum_hold": false}).Error
		}
		return account.save(tx, entry.BalanceAfter)
	})
	return entry, replay, err
}
