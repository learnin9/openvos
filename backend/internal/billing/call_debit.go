package billing

import (
	"errors"
	"math"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/notification"
)

// CallDebit 以话单主键为唯一键，记录一次余额变动。
type CallDebit struct {
	CallRecordID  uint64    `json:"callRecordId,string" gorm:"primaryKey;autoIncrement:false"`
	AccountID     uint64    `json:"accountId,string" gorm:"not null;index"`
	CreatedAt     time.Time `json:"createdAt" gorm:"not null"`
	Amount        Money     `json:"amount" gorm:"not null"`
	BalanceBefore Money     `json:"balanceBefore" gorm:"not null"`
	BalanceAfter  Money     `json:"balanceAfter" gorm:"not null"`
}

type accountBalance struct {
	Code    string
	Balance Money
}

func lockBalance(tx *gorm.DB, id uint64) (accountBalance, error) {
	var account accountBalance
	err := tx.Table("accounts").Select("code,balance").Where("id=?", id).
		Clauses(clause.Locking{Strength: "UPDATE"}).Take(&account).Error
	return account, err
}

func saveBalance(tx *gorm.DB, id uint64, balance Money) error {
	return updated(tx.Table("accounts").Where("id=?", id).Update("balance", balance))
}

// DebitCall 在调用方的话单事务内扣费。账户行锁串行化扣费与人工充值。
func DebitCall(tx *gorm.DB, recordID, accountID uint64, amount Money, at time.Time) error {
	if recordID == 0 || accountID == 0 || amount <= 0 {
		return errors.New("无效的通话扣费数据")
	}
	account, err := lockBalance(tx, accountID)
	if err != nil {
		return err
	}
	if account.Balance < math.MinInt64+amount {
		return errors.New("扣费后账户余额超出范围")
	}

	entry := CallDebit{CallRecordID: recordID, AccountID: accountID, CreatedAt: at,
		Amount: amount, BalanceBefore: account.Balance, BalanceAfter: account.Balance - amount}
	if err := tx.Create(&entry).Error; err != nil {
		return err
	}
	if entry.BalanceBefore >= 0 && entry.BalanceAfter < 0 {
		if err := notification.QueueDebt(tx, recordID, account.Code, int64(entry.BalanceAfter), at); err != nil {
			return err
		}
	}
	return saveBalance(tx, accountID, entry.BalanceAfter)
}
