package billing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"openvos/internal/validation"
)

var BusinessTimeZone = time.FixedZone("UTC+08:00", 8*60*60)

type MonthlyMinimumPlan struct {
	MonthlyMinimum       Money      `json:"monthlyMinimum" gorm:"<-:false;not null;default:0"`
	MonthlyMinimumActive Money      `json:"monthlyMinimumActive" gorm:"<-:false;not null;default:0"`
	MonthlyMinimumDue    *time.Time `json:"monthlyMinimumDue" gorm:"<-:false"`
	MonthlyMinimumHold   bool       `json:"monthlyMinimumHold" gorm:"<-:false;not null;default:false"`
}

type MonthlyMinimumSettlement struct {
	AccountID     uint64    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	Month         string    `json:"month" gorm:"primaryKey;size:7"`
	CreatedAt     time.Time `json:"createdAt" gorm:"not null"`
	Minimum       Money     `json:"minimum" gorm:"not null"`
	Consumption   Money     `json:"consumption" gorm:"not null"`
	Amount        Money     `json:"amount" gorm:"not null"`
	BalanceBefore Money     `json:"balanceBefore" gorm:"not null"`
	BalanceAfter  Money     `json:"balanceAfter" gorm:"not null"`
}

// MonthlyMinimumAllowsService 用于注册、呼入和呼出准入。到期未结算时等待月结完成。
func MonthlyMinimumAllowsService(alias string) string {
	return fmt.Sprintf(`((%[1]s.monthly_minimum_due IS NULL OR %[1]s.monthly_minimum_due > UTC_TIMESTAMP(3))
		AND (%[1]s.balance > 0 OR (%[1]s.monthly_minimum_due IS NULL AND %[1]s.monthly_minimum_hold=0)))`, alias)
}

type MonthlyMinimumInput struct {
	Amount *Money `json:"monthlyMinimum"`
}

func (p *MonthlyMinimumInput) Update(db *gorm.DB, id uint64) error {
	if p.Amount == nil || !ValidCreditLimit(*p.Amount) {
		return validation.Error("月最低消费须为非负金额且小于 100 万元")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		account, err := lockBalance(tx, id, 0)
		if err != nil {
			return err
		}
		if account.Closed {
			return gorm.ErrRecordNotFound
		}
		now := time.Now().UTC()
		if err := account.settleMinimum(tx, now); err != nil {
			return err
		}
		updates := map[string]any{"monthly_minimum": *p.Amount}
		if account.MonthlyMinimumDue == nil && *p.Amount > 0 {
			updates["monthly_minimum_active"] = *p.Amount
			updates["monthly_minimum_due"] = monthStart(now).AddDate(0, 1, 0).UTC()
		}
		return tx.Table("accounts").Where("id=?", id).Updates(updates).Error
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
}

// StopMonthlyMinimum 在注销事务内结清已到期的周期，并保留当前周期的承诺。
func StopMonthlyMinimum(tx *gorm.DB, id uint64) error {
	account, err := lockBalance(tx, id, 0)
	if err != nil {
		return err
	}
	if err := account.settleMinimum(tx, time.Now().UTC()); err != nil {
		return err
	}
	return tx.Table("accounts").Where("id=?", id).Update("monthly_minimum", 0).Error
}

func monthStart(now time.Time) time.Time {
	local := now.In(BusinessTimeZone)
	return time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, BusinessTimeZone)
}

func (a *accountBalance) settleMinimum(tx *gorm.DB, now time.Time) error {
	for a.MonthlyMinimumDue != nil && !a.MonthlyMinimumDue.After(now) {
		due := a.MonthlyMinimumDue.In(BusinessTimeZone)
		start := due.AddDate(0, -1, 0)
		entry := MonthlyMinimumSettlement{AccountID: a.id, Month: start.Format("2006-01"),
			CreatedAt: now, Minimum: a.MonthlyMinimumActive, BalanceBefore: a.Balance}
		if err := tx.Model(&CallDebit{}).Select("COALESCE(SUM(amount), 0)").
			Where("account_id=? AND created_at>=? AND created_at<?", a.id, start.UTC(), due.UTC()).
			Scan(&entry.Consumption).Error; err != nil {
			return err
		}
		entry.Amount = max(entry.Minimum-entry.Consumption, 0)
		if a.Balance < math.MinInt64+entry.Amount {
			return errors.New("月最低消费补扣后余额超出范围")
		}
		entry.BalanceAfter = a.Balance - entry.Amount
		if err := tx.Create(&entry).Error; err != nil {
			return err
		}
		a.Balance = entry.BalanceAfter
		a.MonthlyMinimumHold = a.Balance <= 0
		a.MonthlyMinimumActive = a.MonthlyMinimum
		a.MonthlyMinimumDue = nil
		if a.MonthlyMinimumActive > 0 {
			next := due.AddDate(0, 1, 0).UTC()
			a.MonthlyMinimumDue = &next
		}
		if err := tx.Table("accounts").Where("id=?", a.id).Updates(map[string]any{
			"balance": a.Balance, "monthly_minimum_hold": a.MonthlyMinimumHold,
			"monthly_minimum_active": a.MonthlyMinimumActive, "monthly_minimum_due": a.MonthlyMinimumDue,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

func SettleMonthlyMinimums(db *gorm.DB, now time.Time) error {
	var ids []uint64
	if err := db.Table("accounts").Where("monthly_minimum_due<=?", now.UTC()).Pluck("id", &ids).Error; err != nil {
		return err
	}
	var result error
	for _, id := range ids {
		err := db.Transaction(func(tx *gorm.DB) error {
			account, err := lockBalance(tx, id, 0)
			if err != nil {
				return err
			}
			return account.settleMinimum(tx, now.UTC())
		}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			result = errors.Join(result, fmt.Errorf("账户 %d 月结失败，%w", id, err))
		}
	}
	return result
}

func RunMonthlyMinimums(ctx context.Context, db *gorm.DB, log *zap.Logger) {
	for ctx.Err() == nil {
		now := time.Now()
		if err := SettleMonthlyMinimums(db.WithContext(ctx), now); err != nil && ctx.Err() == nil {
			log.Error("月最低消费结算失败", zap.Error(err))
		}
		timer := time.NewTimer(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
