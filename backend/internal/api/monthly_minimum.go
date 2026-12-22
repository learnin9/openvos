package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"openvos/internal/billing"
)

func (s server) monthlyMinimum(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "账户参数错误"})
		return
	}
	entries := []billing.MonthlyMinimumSettlement{}
	if err := s.db.WithContext(c.Request.Context()).Where("account_id=?", id).
		Order("month DESC").Limit(12).Find(&entries).Error; err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(http.StatusOK, entries)
}
