package billing

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/validation"
)

type Recharge struct {
	ID            uint64    `json:"id,string"`
	CreatedAt     time.Time `json:"createdAt" gorm:"not null"`
	AccountID     uint64    `json:"accountId,string" gorm:"not null;index"`
	AccountCode   string    `json:"accountCode" gorm:"size:64;not null"`
	Reference     string    `json:"reference" gorm:"size:64;not null;uniqueIndex"`
	Amount        Money     `json:"amount" gorm:"not null"`
	BalanceBefore Money     `json:"balanceBefore" gorm:"not null"`
	BalanceAfter  Money     `json:"balanceAfter" gorm:"not null"`
	Operator      string    `json:"operator" gorm:"size:64;not null"`
	Note          string    `json:"note" gorm:"size:200;not null"`
}

type RechargeInput struct {
	AccountID uint64 `json:"accountId,string"`
	Reference string `json:"reference"`
	Amount    Money  `json:"amount"`
	Note      string `json:"note"`
}

var reference = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
var ErrReferenceConflict = errors.New("充值单号已用于其他入账，请先核对流水")

func (p RechargeInput) Credit(db *gorm.DB, operator string) (Recharge, bool, error) {
	var entry Recharge
	p.Reference = strings.TrimSpace(p.Reference)
	p.Note = strings.TrimSpace(p.Note)
	if p.AccountID == 0 || !reference.MatchString(p.Reference) || utf8.RuneCountInString(p.Note) > 200 {
		return entry, false, validation.Error("请选择账户，单号限 1 至 64 位字母、数字、点、横线或下划线，备注限 200 字")
	}
	if p.Amount <= 0 || p.Amount >= 1_000_000_000_000 {
		return entry, false, validation.Error("充值金额须大于 0 且小于 100 万元")
	}
	replay := false
	err := db.Transaction(func(tx *gorm.DB) error {
		// 先锁定账户，串行处理同一余额的变动。响应丢失时同一单号可安全重试。
		var account struct {
			Code    string
			Balance Money
		}
		if err := tx.Table("accounts").Select("code,balance").Where("id=?", p.AccountID).
			Clauses(clause.Locking{Strength: "UPDATE"}).Take(&account).Error; err != nil {
			return err
		}
		err := tx.Where("reference=?", p.Reference).Take(&entry).Error
		if err == nil {
			if entry.AccountID != p.AccountID || entry.Amount != p.Amount || entry.Note != p.Note {
				return ErrReferenceConflict
			}
			replay = true
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if account.Balance > math.MaxInt64-p.Amount {
			return validation.Error("充值后余额超出范围")
		}
		entry = Recharge{CreatedAt: time.Now().UTC(), AccountID: p.AccountID, AccountCode: account.Code, Reference: p.Reference,
			Amount: p.Amount, BalanceBefore: account.Balance, BalanceAfter: account.Balance + p.Amount, Operator: operator, Note: p.Note}
		if err := tx.Create(&entry).Error; err != nil {
			return err
		}
		return updated(tx.Table("accounts").Where("id=?", p.AccountID).Update("balance", entry.BalanceAfter))
	})
	return entry, replay, err
}
