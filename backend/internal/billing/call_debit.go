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
	AccountID     uint64    `json:"accountId,string" gorm:"not null;index;index:,composite:account_posted,priority:1"`
	CreatedAt     time.Time `json:"createdAt" gorm:"not null;index:,composite:account_posted,priority:2"`
	Amount        Money     `json:"amount" gorm:"not null"`
	BalanceBefore Money     `json:"balanceBefore" gorm:"not null"`
	BalanceAfter  Money     `json:"balanceAfter" gorm:"not null"`
}

// 同一话单的应收与成本各有一个唯一主键，客户和运营商的账户 ID 可以相同。
type CarrierDebit CallDebit

type accountBalance struct {
	table          string
	id             uint64
	Code           string
	CarrierName    string
	Balance        Money
	Closed         bool
	AlertThreshold *Money
	MonthlyMinimumPlan
}

func lockBalance(tx *gorm.DB, customerID, carrierID uint64) (accountBalance, error) {
	if (customerID == 0) == (carrierID == 0) {
		return accountBalance{}, errors.New("余额变动须指定唯一的账户")
	}
	account := accountBalance{table: "accounts", id: customerID}
	columns := "code,balance,closed,monthly_minimum,monthly_minimum_active,monthly_minimum_due,monthly_minimum_hold"
	if carrierID != 0 {
		account.table, account.id = "carrier_accounts", carrierID
		columns = "number AS code,name AS carrier_name,balance,alert_threshold"
	}
	err := tx.Table(account.table).Select(columns).Where("id=?", account.id).
		Clauses(clause.Locking{Strength: "UPDATE"}).Take(&account).Error
	return account, err
}

func (a accountBalance) save(tx *gorm.DB, balance Money) error {
	return updated(tx.Table(a.table).Where("id=?", a.id).Update("balance", balance))
}

// DebitCall 在话单事务中固定先锁客户、再锁运营商，已接通的呼叫仍按原归属结算。
func DebitCall(tx *gorm.DB, recordID uint64, customerID, carrierID *uint64, sale, cost Money, at time.Time) error {
	if recordID == 0 || sale < 0 || cost < 0 || (sale > 0 && customerID == nil) || (cost > 0 && carrierID == nil) {
		return errors.New("无效的通话扣费数据")
	}
	notice := notification.DebtNotice{CallRecordID: recordID, CreatedAt: at, NextAttempt: at}
	if sale > 0 {
		if err := debit(tx, &notice, *customerID, 0, sale); err != nil {
			return err
		}
	}
	if cost > 0 {
		if err := debit(tx, &notice, 0, *carrierID, cost); err != nil {
			return err
		}
	}
	if notice.AccountCode != "" || notice.CarrierAccount != "" {
		return notification.QueueDebt(tx, notice)
	}
	return nil
}

func debit(tx *gorm.DB, notice *notification.DebtNotice, customerID, carrierID uint64, amount Money) error {
	account, err := lockBalance(tx, customerID, carrierID)
	if err != nil {
		return err
	}
	// 在账户行锁内确定入账时间，避免跨月等待行锁时回写已结算的账期。
	postedAt := time.Now().UTC().Truncate(time.Millisecond)
	if customerID != 0 {
		if err := account.settleMinimum(tx, postedAt); err != nil {
			return err
		}
	}
	if account.Balance < math.MinInt64+amount {
		return errors.New("扣费后账户余额超出范围")
	}

	entry := CallDebit{CallRecordID: notice.CallRecordID, AccountID: account.id, CreatedAt: postedAt,
		Amount: amount, BalanceBefore: account.Balance, BalanceAfter: account.Balance - amount}
	var ledger any = &entry
	if carrierID != 0 {
		ledger = (*CarrierDebit)(&entry)
		if limit := account.AlertThreshold; limit != nil && entry.BalanceBefore >= *limit && entry.BalanceAfter < *limit {
			notice.CarrierAccount = account.CarrierName + " · " + account.Code
			notice.CarrierBalance, notice.CarrierThreshold = int64(entry.BalanceAfter), int64(*limit)
		}
	} else if entry.BalanceBefore >= 0 && entry.BalanceAfter < 0 {
		notice.AccountCode, notice.Balance = account.Code, int64(entry.BalanceAfter)
	}
	if err := tx.Create(ledger).Error; err != nil {
		return err
	}
	return account.save(tx, entry.BalanceAfter)
}
