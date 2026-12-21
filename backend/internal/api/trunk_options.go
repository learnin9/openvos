package api

import (
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/telephony"
)

func trunkSource(c *gin.Context) (netip.AddrPort, string, bool) {
	ip, ipErr := netip.ParseAddr(c.Param("ip"))
	port, portErr := strconv.ParseUint(c.Param("port"), 10, 16)
	proto := c.Param("proto")
	valid := ipErr == nil && ip.Zone() == "" && portErr == nil && port != 0 && (proto == "udp" || proto == "tcp")
	return netip.AddrPortFrom(ip.Unmap(), uint16(port)), proto, valid
}

func (s server) carrierSource(c *gin.Context) {
	peer, proto, valid := trunkSource(c)
	if !valid {
		c.Status(http.StatusForbidden)
		return
	}
	t, err := telephony.SourceTrunk(s.db.WithContext(c.Request.Context()), peer, proto)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.Status(http.StatusForbidden)
	case err != nil:
		c.Status(http.StatusServiceUnavailable)
	case t.Kind == "carrier" && (t.AllowReceive || t.AllowSend):
		c.Status(http.StatusNoContent)
	case c.Query("customer") == "1" && t.AllowsOutbound():
		c.Status(http.StatusOK)
	default:
		c.Status(http.StatusForbidden)
	}
}

func (s server) carrierProbes(c *gin.Context) {
	targets, err := telephony.CarrierProbeTargets(s.db.WithContext(c.Request.Context()))
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	c.String(http.StatusOK, "%s", strings.Join(targets, "|"))
}
