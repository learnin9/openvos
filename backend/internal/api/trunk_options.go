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

func (s server) registerEndpoint(c *gin.Context) {
	peer, proto, valid := trunkSource(c)
	if !valid {
		c.Status(http.StatusForbidden)
		return
	}
	key, err := telephony.RegistrationKey(s.db.WithContext(c.Request.Context()), s.opensipsDatabase, c.Param("number"), c.Param("domain"), peer, proto)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.Status(http.StatusForbidden)
	case err != nil || key == "":
		c.Status(http.StatusServiceUnavailable)
	default:
		c.String(http.StatusOK, "%s", key)
	}
}

func (s server) carrierSource(c *gin.Context) {
	peer, proto, valid := trunkSource(c)
	if !valid {
		c.Status(http.StatusForbidden)
		return
	}
	db := s.db.WithContext(c.Request.Context())
	t, err := telephony.SourceTrunk(db, peer, proto)
	if errors.Is(err, gorm.ErrRecordNotFound) && c.Query("dynamic") == "1" {
		t, err = telephony.RegisteredSource(db, s.opensipsDatabase, peer, proto)
	}
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.Status(http.StatusForbidden)
	case err != nil:
		c.Status(http.StatusServiceUnavailable)
	case t.AccessMode == "dynamic":
		if !t.AllowReceive && !t.AllowSend {
			c.Status(http.StatusForbidden)
			return
		}
		c.String(http.StatusAccepted, "%s|%s|%s|%s", t.Kind, t.RegisterUser, t.RegisterDomain, t.RegistrationKey)
	case t.Kind == "carrier" && (t.AllowReceive || t.AllowSend):
		c.Status(http.StatusNoContent)
	case c.Query("customer") == "1" && t.AllowsOutbound():
		c.Status(http.StatusOK)
	case c.Query("customer") == "1" && t.AccessMode == "fixed":
		// 仍走原有话机鉴权回退。仅在未匹配到注册话机时记录固定中继的权限问题。
		c.String(http.StatusForbidden, "blocked_fixed")
	default:
		c.Status(http.StatusForbidden)
	}
}

func (s server) carrierProbes(c *gin.Context) {
	targets, err := telephony.CarrierProbeTargets(s.db.WithContext(c.Request.Context()), c.Query("source") == "1")
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	c.String(http.StatusOK, "%s", strings.Join(targets, "|"))
}
