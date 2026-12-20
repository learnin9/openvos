package api

import (
	"net/http"
	"net/netip"

	"github.com/gin-gonic/gin"
)

// 管理端会话、限流和审计共用同一种 IP 格式。
func clientIP(c *gin.Context) string {
	ip, err := netip.ParseAddr(c.ClientIP())
	if err != nil || ip.Zone() != "" {
		return ""
	}
	return ip.Unmap().String()
}

// OpenSIPS 内部接口以实际连接来源为准，只接受直连回环地址。
func isDirectLoopback(r *http.Request) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !peer.Addr().Unmap().IsLoopback() {
		return false
	}
	return len(r.Header.Values("Forwarded")) == 0 &&
		len(r.Header.Values("X-Forwarded-For")) == 0 &&
		len(r.Header.Values("X-Real-IP")) == 0
}
