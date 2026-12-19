package api

import (
	"net/http"
	"net/netip"
)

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
