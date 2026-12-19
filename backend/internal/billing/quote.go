package billing

import (
	"errors"

	"gorm.io/gorm"

	"openvos/internal/validation"
)

type QuoteRequest struct {
	AccountID  uint64  `json:"accountId,string"`
	CustomerID *uint64 `json:"customerId,string"`
	CarrierID  uint64  `json:"carrierId,string"`
	Caller     string  `json:"caller"`
	Called     string  `json:"called"`
	DurationMS uint32  `json:"durationMs"`
}

type Charge struct {
	Group        string `json:"group"`
	CalledPrefix string `json:"calledPrefix"`
	CallerPrefix string `json:"callerPrefix"`
	Seconds      int64  `json:"seconds"`
	Amount       Money  `json:"amount"`
}

type Quote struct {
	Sale   Charge `json:"sale"`
	Cost   Charge `json:"cost"`
	Profit Money  `json:"profit"`
}

func (r Rate) calculate(ms uint32) Charge {
	c := Charge{CalledPrefix: r.CalledPrefix, CallerPrefix: r.CallerPrefix}
	if ms == 0 {
		return c
	}
	first, next := int64(r.FirstSeconds), int64(r.NextSeconds)
	remaining := max(int64(ms)-first*1000, 0)
	steps := (remaining + next*1000 - 1) / (next * 1000)
	c.Seconds = first + steps*next
	// 输入限制为 uint32 毫秒和每段不足一百万元，最短一秒一段也不会溢出。
	c.Amount = *r.FirstPrice + (*r.NextPrice)*Money(steps)
	return c
}

func (p QuoteRequest) charge(db *gorm.DB, groupID *uint64, kind, label string) (Charge, error) {
	if groupID == nil {
		return Charge{}, validation.Error("未配置" + label + "费率组")
	}
	var group RateGroup
	err := db.Where("id=? AND kind=? AND enabled=1", *groupID, kind).Take(&group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Charge{}, validation.Error(label + "费率组不可用")
	}
	if err != nil {
		return Charge{}, err
	}
	var rate Rate
	err = db.Where("group_id=? AND enabled=1 AND ? LIKE CONCAT(called_prefix,'%') AND ? LIKE CONCAT(caller_prefix,'%')", group.ID, p.Called, p.Caller).
		Order("CHAR_LENGTH(called_prefix) DESC, CHAR_LENGTH(caller_prefix) DESC").Take(&rate).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Charge{}, validation.Error(label + "费率组「" + group.Name + "」未匹配到启用的费率")
	}
	if err != nil {
		return Charge{}, err
	}
	c := rate.calculate(p.DurationMS)
	c.Group = group.Name
	return c, nil
}

// Preview 仅试算选定的呼出路径，不产生话单。显式指定的客户中继费率组优先于账户默认组。
func (p QuoteRequest) Preview(db *gorm.DB) (Quote, error) {
	var q Quote
	if p.AccountID == 0 || p.CarrierID == 0 || !digits.MatchString(p.Called) || (p.Caller != "" && !digits.MatchString(p.Caller)) {
		return q, validation.Error("请选择账户、落地中继并填写数字号码")
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		var account, customer, carrier struct{ RateGroupID *uint64 }
		if err := tx.Table("accounts").Select("rate_group_id").Where("id=?", p.AccountID).Take(&account).Error; err != nil {
			return err
		}
		if p.CustomerID != nil {
			err := tx.Table("trunks").Select("rate_group_id").Where("id=? AND account_id=? AND kind='customer'", *p.CustomerID, p.AccountID).Take(&customer).Error
			if err != nil {
				return err
			}
			if customer.RateGroupID != nil {
				account.RateGroupID = customer.RateGroupID
			}
		}
		if err := tx.Table("trunks").Select("rate_group_id").Where("id=? AND kind='carrier'", p.CarrierID).Take(&carrier).Error; err != nil {
			return err
		}
		var err error
		if q.Sale, err = p.charge(tx, account.RateGroupID, Sale, "客户销售"); err != nil {
			return err
		}
		if q.Cost, err = p.charge(tx, carrier.RateGroupID, Cost, "运营商成本"); err != nil {
			return err
		}
		q.Profit = q.Sale.Amount - q.Cost.Amount
		return nil
	})
	return q, err
}
