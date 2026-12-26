package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s server) dashboardSystem(c *gin.Context) {
	sample, ready := s.systemStats.Snapshot()
	if !ready {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "系统指标暂不可用"})
		return
	}
	c.JSON(http.StatusOK, sample)
}
