package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"openvos/internal/telephony"
	"openvos/internal/validation"
)

func (s server) inboundCall(c *gin.Context) {
	source, proto, valid := trunkSource(c)
	if !valid {
		c.Status(http.StatusNotFound)
		return
	}
	call := telephony.InboundCall{Source: source, Proto: proto, DID: c.Param("did")}
	call.Auth = telephony.TrunkAuth{Native: s.opensipsDatabase, Key: c.Query("registration")}
	var callID, caller string
	validBody := false
	if c.Request.Method == http.MethodPost {
		body, readErr := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
		var ok bool
		callID, caller, ok = strings.Cut(string(body), "\n")
		callID = strings.TrimSuffix(callID, "\r")
		validBody = readErr == nil && ok && callID != "" && len(callID) <= 255 && len(caller) <= 128 && !strings.ContainsAny(caller, "\r\n")
		if !validBody {
			caller = ""
		}
	}
	created := time.Now().UTC()
	var target telephony.InboundTarget
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var err error
		target, err = call.Lookup(tx, caller)
		return err
	}, &callReadOnly)
	trunkIP := source.Addr().String()
	record := telephony.CallRecord{CreatedAt: created, Direction: "inbound", CallID: callID,
		Caller: caller, Called: call.DID, Account: target.Account, Carrier: target.Carrier,
		TrunkIP: &trunkIP, Flow: target.Flow, Target: target.Customer,
		RouteCaller: target.Route.Caller, RouteCalled: target.Route.Called,
		SentCaller: target.Sent.Caller, SentCalled: target.Sent.Called}
	if !validBody {
		record.CallID = ""
	}
	if target.AccountID != 0 {
		record.AccountID = &target.AccountID
	}
	if target.CarrierID != 0 {
		record.CarrierID = &target.CarrierID
	}
	if target.Username != "" {
		record.Target = target.Username + "@" + target.Domain
	}
	var invalid validation.Error
	if errors.As(err, &invalid) {
		s.rejectCall(c, record, 484)
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		s.rejectCall(c, record, http.StatusNotFound)
		return
	}
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	kind, uri := target.URI(target.Sent.Called)
	if uri == "" {
		record.Flow.Stop("bad_target", "呼入路由目标地址无效")
		s.rejectCall(c, record, http.StatusServiceUnavailable)
		return
	}
	if kind != "phone" {
		record.Flow.Gateway(target.Customer, target.GatewayIP, target.GatewayPort, target.GatewayProto)
	}
	// 兼容旧版节点的 GET 查询。只有新节点在初始 INVITE 提交呼叫信息。
	var recordID uint64
	if !supportsRoute(c, kind, target.CallLimits, record) {
		record.Flow.Stop("node_version", "当前信令节点不支持所需的号码改写或动态中继")
		s.rejectCall(c, record, http.StatusServiceUnavailable)
		return
	}
	if c.Request.Method == http.MethodPost {
		if validBody {
			if err := s.recordCall(c, &record, target.CallLimits); errors.Is(err, gorm.ErrRecordNotFound) {
				s.rejectCall(c, record, http.StatusNotFound)
				return
			} else if err != nil {
				s.log.Warn("呼入路由复核或记录写入失败", zap.Bool("timeout", errors.Is(err, context.DeadlineExceeded)))
				c.Status(http.StatusServiceUnavailable)
				return
			} else {
				recordID = record.ID
			}
		} else {
			s.log.Warn("呼入记录字段格式或长度不符合要求")
		}
	}
	if c.Query("limits") == "1" {
		writeNumberRoute(c, kind, uri, recordID, target.CallLimits, record)
		return
	}
	if recordID != 0 && c.Query("events") == "1" {
		c.String(http.StatusOK, "%s|%s|%d", kind, uri, recordID)
		return
	}
	c.String(http.StatusOK, "%s|%s", kind, uri)
}

// 在写入话单前拒绝旧节点无法执行的改写，避免留下没有结束事件的记录。
func supportsRoute(c *gin.Context, kind string, limits telephony.CallLimits, r telephony.CallRecord) bool {
	if kind == "dynamic" && c.Query("dynamic") != "1" {
		return false
	}
	if c.Request.Method == http.MethodGet || c.Query("limits") == "1" && c.Query("rewrite") == "1" {
		return true
	}
	return r.SentCaller == r.Caller && (kind == "phone" || r.SentCalled == r.Called) && limits.MappedID == 0
}

// 旧节点继续接收七段响应。只有显式声明支持号码改写的节点才接收附加字段。
func writeNumberRoute(c *gin.Context, kind, uri string, id uint64, limits telephony.CallLimits, r telephony.CallRecord) {
	writeLimitedRoute(c, kind, uri, id, limits)
	if c.Query("rewrite") != "1" {
		return
	}
	caller, called := "-", "-"
	if r.SentCaller != r.Caller {
		caller = r.SentCaller
	}
	if kind != "phone" && r.SentCalled != r.Called {
		called = r.SentCalled
	}
	fmt.Fprintf(c.Writer, "|%s|%s|e%d|%d", caller, called, limits.MappedID, limits.MappedLimit)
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

func (s server) recordCall(c *gin.Context, record *telephony.CallRecord, limits telephony.CallLimits) error {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 150*time.Millisecond)
	defer cancel()
	return record.CreateAuthorized(s.db.WithContext(ctx), limits)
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
	case "caller", "callee", "relayed":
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
		s.log.Error("话单事件入账失败，需核对通话与流水", zap.Uint64("record_id", id), zap.String("event", event), zap.Time("received_at", at))
		s.failure(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
