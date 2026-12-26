package api

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"openvos/internal/serviceconfig"
)

func (s serviceConfigAPI) memoryRoutes(g *gin.RouterGroup) {
	const path = "/system/opensips-memory"
	var memory *serviceconfig.OpenSIPSMemoryEditor
	var err error
	if s.editor != nil {
		memory, err = serviceconfig.NewOpenSIPSMemory(s.editor)
	}
	available := func(c *gin.Context) bool {
		if !s.available(c) {
			return false
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
			return false
		}
		return true
	}
	g.GET(path, func(c *gin.Context) {
		if !available(c) {
			return
		}
		settings, err := memory.Read()
		if err != nil {
			s.configError(c, err)
			return
		}
		c.JSON(http.StatusOK, settings)
	})
	g.PUT(path, func(c *gin.Context) {
		var body struct {
			serviceconfig.OpenSIPSMemory
			Confirmed bool `json:"confirmed"`
		}
		if !available(c) || !decodeLimited(c, &body, 1024) {
			return
		}
		if !body.Confirmed {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请先确认 OpenSIPS 启动内存变更的风险"})
			return
		}
		settings, err := memory.Save(c.Request.Context(), body.OpenSIPSMemory)
		if err != nil {
			s.configError(c, err)
			return
		}
		if entry := auditEntry(c); entry != nil {
			entry.Detail = fmt.Sprintf("保存 OpenSIPS 启动内存 S_MEMORY=%d MiB，P_MEMORY=%d MiB，下次重启生效",
				settings.SharedMB, settings.PackageMB)
		}
		c.JSON(http.StatusOK, settings)
	})
}
