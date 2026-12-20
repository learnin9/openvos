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
		log.Detail = fmt.Sprintf("账户 #%d，单号 %s，金额 %s 元", entry.AccountID, entry.Reference, amount)
		if replayed {
			log.Detail += "（重复提交，未再次入账）"
		}
	}
	c.JSON(200, gin.H{"entry": entry, "replayed": replayed})
}

func (s server) recharges(c *gin.Context) {
	query := s.db.WithContext(c.Request.Context()).Model(&billing.Recharge{})
	var filters []string
	if account := c.Query("accountId"); account != "" {
		id, err := strconv.ParseUint(account, 10, 64)
		if err != nil || id == 0 {
			c.JSON(400, gin.H{"error": "账户参数错误"})
			return
		}
		query = query.Where("account_id=?", id)
		filters = append(filters, fmt.Sprintf("账户 #%d", id))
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
