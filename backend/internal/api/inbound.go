package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/telephony"
)

func (s server) inboundCall(c *gin.Context) {
	source, proto, valid := trunkSource(c)
	if !valid {
		c.Status(http.StatusNotFound)
		return
	}
	call := telephony.InboundCall{Source: source, Proto: proto, DID: c.Param("did")}
	target, err := call.Lookup(s.db.WithContext(c.Request.Context()))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.Status(http.StatusNotFound)
		return
	}
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	kind, uri := target.URI(call.DID)
	if uri == "" {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	c.String(http.StatusOK, "%s|%s", kind, uri)
}
