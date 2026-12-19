package api

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"openvos/internal/telephony"
)

func (s server) serviceStatus(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	var status struct {
		OpenSIPS  bool `json:"opensips"`
		RTPengine bool `json:"rtpengine"`
		Database  bool `json:"database"`
	}
	var wait sync.WaitGroup
	wait.Go(func() { status.OpenSIPS = s.monitor.OpenSIPSReady(ctx) })
	wait.Go(func() { status.RTPengine = s.monitor.MediaReady(ctx) })
	if !c.GetBool("databaseUnavailable") {
		wait.Go(func() {
			pool, err := s.db.DB()
			status.Database = err == nil && pool.PingContext(ctx) == nil
		})
	}
	wait.Wait()
	c.JSON(200, status)
}

func (s server) liveCalls(c *gin.Context) {
	offset, err := strconv.ParseUint(c.DefaultQuery("offset", "0"), 10, 31)
	if err != nil || offset%telephony.LivePageSize != 0 {
		c.JSON(400, gin.H{"error": "无效的分页位置"})
		return
	}
	result, err := s.monitor.Calls(c.Request.Context(), int(offset))
	if err != nil {
		if c.Request.Context().Err() != nil {
			return
		}
		s.log.Warn("读取 OpenSIPS 实时对话失败", zap.Error(err))
		c.JSON(503, gin.H{"error": liveCallError(err)})
		return
	}
	c.JSON(200, result)
}

func liveCallError(err error) string {
	var networkErr net.Error
	var commandErr telephony.MICommandError
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ECONNREFUSED):
		return "OpenSIPS 管理套接字不可用"
	case errors.Is(err, os.ErrPermission):
		return "OpenVOS 无权访问 OpenSIPS 管理套接字"
	case errors.As(err, &networkErr) && networkErr.Timeout():
		return "OpenSIPS 响应超时"
	case errors.Is(err, telephony.ErrMIIncomplete):
		return "OpenSIPS 返回了不完整的对话数据"
	case errors.As(err, &commandErr):
		return "OpenSIPS 拒绝对话查询（MI " + strconv.Itoa(commandErr.Code) + "）"
	default:
		return "实时对话暂不可用"
	}
}
