package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"openvos/internal/telephony"
)

// 仅记录已识别来源的实际呼叫。诊断写入失败仍返回原有路由结果。
func (s server) rejectCall(c *gin.Context, record telephony.CallRecord, code int) {
	s.saveRejection(c.Request.Context(), record, code)
	c.Status(code)
}

func (s server) saveRejection(ctx context.Context, record telephony.CallRecord, code int) {
	if record.Flow == nil || record.Flow.Reason == "" || record.CallID == "" {
		return
	}
	now := time.Now().UTC()
	record.Rejected, record.EndedBy, record.EndedAt = true, "failed", &now
	record.SIPCode, record.FailureReason = uint16(code), record.Flow.Reason
	record.RateSnapshot = nil
	// 选路阶段计算出的号码还没有交给信令节点。
	record.SentCaller, record.SentCalled = "", ""
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	db := s.db.WithContext(ctx)
	if record.Account == "" && record.AccountID != nil {
		db.Table("accounts").Select("code").Where("id=?", *record.AccountID).Scan(&record.Account)
	}
	if err := db.Create(&record).Error; err != nil {
		s.log.Warn("呼叫拒绝记录写入失败", zap.String("call_id", record.CallID), zap.String("reason", record.FailureReason))
	}
}

// 早期拒绝只接收同机节点的诊断上报，不能通过此接口获得路由或呼出权限。
func (s server) earlyRejections() gin.HandlerFunc {
	var dropped sync.Map
	return func(c *gin.Context) {
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
		fields := strings.Split(string(body), "\n")
		peer, proto, valid := trunkSource(c)
		if err != nil || !valid || !utf8.Valid(body) || len(fields) != 5 || fields[0] == "" || len(fields[0]) > 255 ||
			strings.ContainsAny(string(body), "\r\x00") || len(fields[4]) > 10 {
			c.Status(http.StatusBadRequest)
			return
		}
		kind := c.Param("kind")
		db := s.db.WithContext(c.Request.Context())
		r := telephony.CallRecord{CreatedAt: time.Now().UTC(), CallID: fields[0], Caller: fields[1], Called: fields[2],
			Direction: "outbound", Flow: &telephony.CallFlow{}}
		// 超长号码保留实际长度，避免截断后看起来像正常号码。
		if len(r.Caller) > 128 {
			r.Caller = "超长主叫（" + strconv.Itoa(len(r.Caller)) + " 字节）"
		}
		if len(r.Called) > 64 {
			r.Called = "超长被叫（" + strconv.Itoa(len(r.Called)) + " 字节）"
		}
		code := 484
		r.Flow.Stop("invalid_number", "被叫格式无效，未进入号码变换和选路")
		switch kind {
		case "phone":
			var phone telephony.Extension
			if err := db.Select("account_id").Where("username=? AND domain=?", r.Caller, fields[3]).Take(&phone).Error; err != nil {
				s.failure(c, err)
				return
			}
			r.AccountID = &phone.AccountID
			r.Flow.Add("话机接入", r.Caller+"@"+fields[3])
		case "customer", "inbound", "blocked":
			auth := telephony.TrunkAuth{Native: s.opensipsDatabase, Key: c.Query("registration")}
			t, err := auth.Source(db, peer, proto)
			if err != nil {
				s.failure(c, err)
				return
			}
			if kind == "blocked" {
				if t.AccessMode != "fixed" || t.AllowsOutbound() || t.Kind == "carrier" && (t.AllowReceive || t.AllowSend) {
					c.Status(http.StatusForbidden)
					return
				}
				// 静默丢弃没有 SIP 事务，按同一中继、Call-ID 和 CSeq 合并短时间重传。
				key := struct {
					trunk     uint64
					call, seq string
				}{t.ID, r.CallID, fields[4]}
				if _, duplicate := dropped.LoadOrStore(key, true); duplicate {
					c.Status(http.StatusNoContent)
					return
				}
				time.AfterFunc(time.Minute, func() { dropped.Delete(key) })
				code = 0
			} else if (kind == "inbound") != (t.Kind == "carrier") {
				c.Status(http.StatusForbidden)
				return
			}
			source := t.Code + " · " + peer.String() + " / " + proto
			if t.Kind == "carrier" {
				ip := peer.Addr().String()
				r.Direction, r.Carrier, r.CarrierID, r.TrunkIP = "inbound", t.Code, &t.ID, &ip
				r.Flow.Add("运营商接入", source)
				if kind == "blocked" {
					r.Flow.Stop("receive_off", "运营商中继 "+t.Code+" 未开启接收")
				} else {
					code = http.StatusNotFound
					r.Flow.Stop("invalid_number", "呼入 DID 格式无效，未进入呼入选路")
				}
			} else {
				r.AccountID = t.AccountID
				r.Flow.Add("客户中继接入", source)
				if kind == "blocked" {
					r.Flow.DenyCustomer(t)
				} else if fields[1] == "" || len(fields[1]) > 64 || strings.Trim(fields[1], "0123456789") != "" {
					r.Flow.Stop("invalid_number", "客户中继主叫格式无效，未进入号码变换和选路")
				}
			}
		default:
			c.Status(http.StatusBadRequest)
			return
		}
		s.saveRejection(c.Request.Context(), r, code)
		c.Status(http.StatusNoContent)
	}
}

// 在同一快照内查归档位置和话单，防止恰逢跨月搬迁时漏读。
func (s server) callAnalysis(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 || c.Query("accountId") != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择管理端的呼叫记录"})
		return
	}
	var record telephony.CallRecord
	err = s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		table := "call_records"
		var location telephony.CallArchiveLocation
		err := tx.Take(&location, id).Error
		if err == nil {
			table, err = telephony.CallMonthTable(location.Month)
			if err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Table(table).Omit("RateSnapshot").Preload("Debit").Preload("CarrierDebit").Take(&record, id).Error
	}, &callReadOnly)
	if err != nil {
		s.failure(c, err)
		return
	}
	result := gin.H{"record": record, "flow": record.Flow, "relayedAt": record.RelayedAt}
	if record.Direction == "inbound" && record.CarrierID != nil {
		result["sourceTrunkId"] = strconv.FormatUint(*record.CarrierID, 10)
	}
	c.JSON(http.StatusOK, result)
}
