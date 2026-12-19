package api

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/telephony"
)

// outboundPhoneCall 仅接受 OpenSIPS 在 INVITE 代理鉴权后从回环发来的请求。
func (s server) outboundPhoneCall(c *gin.Context) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 255))
	callID := string(body)
	if err != nil || callID == "" || strings.ContainsAny(callID, "\r\n") {
		c.Status(http.StatusBadRequest)
		return
	}
	call := telephony.OutboundPhoneCall{
		Number: c.Param("number"),
		Domain: c.Param("domain"),
		Called: c.Param("called"),
	}
	target, err := call.Lookup(s.db.WithContext(c.Request.Context()))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.Status(http.StatusNotFound)
		return
	}
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	uri := target.URI(call.Called)
	if uri == "" {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	record := telephony.CallRecord{Direction: "outbound", Account: target.Account, Carrier: target.Carrier,
		Caller: call.Number, Called: call.Called, Target: target.Carrier, CallID: callID}
	if err := s.recordCall(c, &record); err != nil {
		s.log.Warn("呼出记录写入失败")
		c.Status(http.StatusServiceUnavailable)
		return
	}
	c.String(http.StatusOK, "trunk|%s|%d", uri, record.ID)
}
