package api

import (
	"strconv"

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
	c.JSON(200, gin.H{"entry": entry, "replayed": replayed})
}

func (s server) recharges(c *gin.Context) {
	query := s.db.WithContext(c.Request.Context()).Model(&billing.Recharge{})
	if account := c.Query("accountId"); account != "" {
		id, err := strconv.ParseUint(account, 10, 64)
		if err != nil || id == 0 {
			c.JSON(400, gin.H{"error": "账户参数错误"})
			return
		}
		query = query.Where("account_id=?", id)
	}
	if ref := c.Query("reference"); ref != "" {
		query = query.Where("reference=?", ref)
	}
	historyPage[billing.Recharge](s, c, query)
}
