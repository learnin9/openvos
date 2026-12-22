package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"openvos/internal/telephony"
)

func (s server) accountClosure(c *gin.Context) {
	var req struct {
		Closed *bool `json:"closed"`
	}
	if !decode(c, &req) {
		return
	}
	if req.Closed == nil {
		c.JSON(400, gin.H{"error": "请指定注销或恢复账户"})
		return
	}
	action := "restore"
	if *req.Closed {
		action = "close"
	}
	s.applyRemoval(c, "accounts", action)
}

func (s server) removal(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		s.applyRemoval(c, c.Param("resource"), action)
	}
}

func (s server) applyRemoval(c *gin.Context, resource, action string) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.Status(http.StatusNotFound)
		return
	}
	check, err := telephony.CheckRemoval(s.db.WithContext(c.Request.Context()), resource, id,
		s.opensipsDatabase, s.monitor, action, c.Query("revision"))
	if entry := auditEntry(c); entry != nil {
		verb := map[string]string{"delete": "删除", "close": "注销", "restore": "恢复"}[action]
		entry.Detail = auditText(verb+" "+check.Label, 240)
	}
	if err != nil {
		s.failure(c, err)
		return
	}
	if action == "check" {
		c.JSON(http.StatusOK, check)
		return
	}
	if len(check.Blockers) != 0 {
		reasons := make([]string, 0, len(check.Blockers))
		for _, item := range check.Blockers {
			message := item.Message
			if item.Count > 0 {
				message = "关联" + message + " " + strconv.FormatInt(item.Count, 10) + " 条"
			}
			reasons = append(reasons, message)
		}
		status := http.StatusConflict
		if check.Unavailable {
			status = http.StatusServiceUnavailable
		}
		c.JSON(status, gin.H{"error": strings.Join(reasons, "，"), "blockers": check.Blockers})
		return
	}
	c.Status(http.StatusNoContent)
}
