package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"openvos/internal/serviceconfig"
	"openvos/internal/validation"
)

type serviceConfigAPI struct {
	editor         *serviceconfig.ConfigEditor
	err            error
	label, setting string
	log            *zap.Logger
}

func (s serviceConfigAPI) routes(g *gin.RouterGroup, path string) {
	g.GET(path, s.read)
	g.POST(path+"/test", s.test)
	g.POST(path+"/restart", s.publish)
}

func (s serviceConfigAPI) available(c *gin.Context) bool {
	if s.editor != nil {
		return true
	}
	if s.err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": s.err.Error()})
	} else {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": s.label + " 配置编辑尚未启用，请检查 openvos.toml 的 " + s.setting})
	}
	return false
}

func (s serviceConfigAPI) read(c *gin.Context) {
	if !s.available(c) {
		return
	}
	config, err := s.editor.Read()
	if err != nil {
		s.configError(c, err)
		return
	}
	c.JSON(http.StatusOK, config)
}

func (s serviceConfigAPI) test(c *gin.Context) {
	var draft serviceconfig.File
	if !s.available(c) || !decodeLimited(c, &draft, 6*serviceconfig.MaxMediaSize+1024) {
		return
	}
	session, _ := c.Cookie(cookieName)
	token, err := s.editor.Test(c.Request.Context(), session, draft)
	if err != nil {
		s.configError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token})
}

func (s serviceConfigAPI) publish(c *gin.Context) {
	var body struct {
		Token string `json:"token"`
	}
	if !s.available(c) || !decode(c, &body) {
		return
	}
	// 等待重启、健康检查和可能的回退，保留正常请求的全局写入超时。
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(140 * time.Second))
	session, _ := c.Cookie(cookieName)
	config, err := s.editor.Publish(c.Request.Context(), session, body.Token)
	if err != nil {
		s.configError(c, err)
		return
	}
	if entry := auditEntry(c); entry != nil {
		entry.Detail = "应用 " + s.label + " 配置 " + config.Revision[:12] + " 并通过重启后检查"
	}
	c.JSON(http.StatusOK, config)
}

func (s serviceConfigAPI) configError(c *gin.Context, err error) {
	var input validation.Error
	switch {
	case errors.As(err, &input):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, serviceconfig.ErrConfigBusy), errors.Is(err, serviceconfig.ErrRevision), errors.Is(err, serviceconfig.ErrTestNeeded):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, serviceconfig.ErrRestored), errors.Is(err, serviceconfig.ErrRestore), errors.Is(err, serviceconfig.ErrRecovery):
		if entry := auditEntry(c); entry != nil {
			entry.Detail = err.Error()
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
	default:
		s.log.Warn("服务配置管理失败", zap.String("service", s.label), zap.Error(err))
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": s.label + " 配置操作失败，请检查 OpenVOS 运行日志和节点部署"})
	}
}
