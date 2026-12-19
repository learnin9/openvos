package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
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
	// 兼容旧版节点的 GET 查询。只有新节点在初始 INVITE 提交呼叫信息。
	var recordID uint64
	if c.Request.Method == http.MethodPost {
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
		callID, caller, ok := strings.Cut(string(body), "\n")
		callID = strings.TrimSuffix(callID, "\r")
		if err == nil && ok && callID != "" && len(callID) <= 255 && len(caller) <= 128 {
			destination := target.Customer
			if kind == "phone" {
				destination = target.Username + "@" + target.Domain
			}
			trunkIP := source.Addr().String()
			record := telephony.CallRecord{Direction: "inbound", Account: target.Account, TrunkIP: &trunkIP,
				Carrier: target.Carrier, Caller: caller, Called: call.DID, Target: destination, CallID: callID}
			if err := s.recordCall(c, &record); err != nil {
				s.log.Warn("呼入记录写入失败", zap.Bool("timeout", errors.Is(err, context.DeadlineExceeded)))
			} else {
				recordID = record.ID
			}
		} else {
			s.log.Warn("呼入记录字段格式或长度不符合要求")
		}
	}
	if c.Query("limits") == "1" {
		writeLimitedRoute(c, kind, uri, recordID, target.CallLimits)
		return
	}
	if recordID != 0 && c.Query("events") == "1" {
		c.String(http.StatusOK, "%s|%s|%d", kind, uri, recordID)
		return
	}
	c.String(http.StatusOK, "%s|%s", kind, uri)
}

// 新节点即使没有呼入话单也要检查上限。t 和 e 区分主键可能相同的中继与话机。
func writeLimitedRoute(c *gin.Context, kind, uri string, recordID uint64, limits telephony.CallLimits) {
	prefix, id := "e", limits.ExtensionID
	if limits.CustomerID != 0 {
		prefix, id = "t", limits.CustomerID
	}
	c.String(http.StatusOK, "%s|%s|%d|t%d|%d|%s%d|%d", kind, uri, recordID,
		limits.CarrierID, limits.CarrierLimit, prefix, id, limits.EndpointLimit)
}

func (s server) recordCall(c *gin.Context, record *telephony.CallRecord) error {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 150*time.Millisecond)
	defer cancel()
	record.CreatedAt = time.Now().UTC()
	return s.db.Session(&gorm.Session{Context: ctx, SkipDefaultTransaction: true}).Create(record).Error
}

func (s server) callEvent(c *gin.Context) {
	at := time.Now().UTC()
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	raw, readErr := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 255))
	if err != nil || id == 0 || readErr != nil || len(raw) == 0 {
		c.Status(http.StatusBadRequest)
		return
	}
	event := c.Param("event")
	code, endedBy := 0, ""
	switch event {
	case "caller", "callee":
		endedBy = event
	case "cancelled":
		code, endedBy = 487, event
	default:
		code, err = strconv.Atoi(event)
		if err != nil || code < 200 || code > 699 {
			c.Status(http.StatusBadRequest)
			return
		}
		if code >= 300 {
			endedBy = "failed"
		}
	}
	if err := telephony.RecordEvent(s.db.WithContext(c.Request.Context()), id, string(raw), code, endedBy, c.Query("reason"), at); err != nil {
		s.failure(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
