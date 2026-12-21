package api

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"openvos/internal/auth"
	"openvos/internal/billing"
)

func (s server) recharge(c *gin.Context) {
	var input billing.RechargeInput
	if !decode(c, &input) {
		return
	}
	entry, replayed, err := input.Credit(s.db.WithContext(c.Request.Context()), auth.Username)
	if err != nil {
		s.failure(c, err)
		return
	}
	if log := auditEntry(c); log != nil {
		log.TargetID = entry.ID
		amount, _ := entry.Amount.MarshalText()
		target := fmt.Sprintf("账户 #%d", entry.AccountID)
		if entry.CarrierAccountID != 0 {
			target = fmt.Sprintf("运营商结算账户 #%d", entry.CarrierAccountID)
		}
		log.Detail = fmt.Sprintf("%s，单号 %s，金额 %s 元", target, entry.Reference, amount)
		if replayed {
			log.Detail += "（重复提交，未再次入账）"
		}
	}
	c.JSON(200, gin.H{"entry": entry, "replayed": replayed})
}

func (s server) recharges(c *gin.Context) {
	query := s.db.WithContext(c.Request.Context()).Model(&billing.Recharge{})
	var filters []string
	account, carrier := c.Query("accountId"), c.Query("carrierAccountId")
	if account != "" && carrier != "" {
		c.JSON(400, gin.H{"error": "请选择一种充值账户"})
		return
	}
	column, label := "account_id", "账户"
	if carrier != "" {
		account, column, label = carrier, "carrier_account_id", "运营商结算账户"
	}
	if account == "all" {
		query = query.Where(column + "<>0")
		if carrier == "" {
			label = "客户账户"
		}
		filters = append(filters, "全部"+label)
	} else if account != "" {
		id, err := strconv.ParseUint(account, 10, 64)
		if err != nil || id == 0 {
			c.JSON(400, gin.H{"error": "账户参数错误"})
			return
		}
		query = query.Where(column+"=?", id)
		filters = append(filters, fmt.Sprintf("%s #%d", label, id))
	}
	if ref := c.Query("reference"); ref != "" {
		query = query.Where("reference=?", ref)
		if billing.ValidRechargeReference(ref) {
			filters = append(filters, "单号 "+ref)
		}
	}
	if log := auditEntry(c); log != nil {
		log.Detail = strings.Join(filters, "，")
	}
	historyPage[billing.Recharge](s, c, query)
}
