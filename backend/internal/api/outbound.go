package api

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/billing"
	"openvos/internal/telephony"
	"openvos/internal/validation"
)

var (
	errInsufficientBalance = errors.New("预付费余额不足")
	errOutboundRate        = errors.New("呼出缺少有效费率")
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
	var uri string
	var limits telephony.CallLimits
	var record telephony.CallRecord
	err = s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		target, err := call.Lookup(tx)
		if err != nil {
			return err
		}
		uri = target.URI(call.Called)
		limits = target.CallLimits
		if uri == "" {
			return errors.New("无效运营商目标地址")
		}
		record = telephony.CallRecord{CreatedAt: time.Now().UTC(), Direction: "outbound",
			Account: target.Account, AccountID: &target.AccountID, Carrier: target.Carrier, Caller: call.Number,
			TrunkIP: &target.GatewayIP,
			Called:  call.Called, SentCalled: call.Called, Target: target.Carrier, CallID: callID,
			CarrierAccountID: target.CarrierAccountID, CarrierAccountName: target.CarrierAccountName,
			CarrierAccountNumber: target.CarrierAccountNumber}
		rates, err := billing.MatchRates(tx, target.SaleGroupID, target.CostGroupID, call.Called, call.Number)
		if err != nil {
			var rateIssue validation.Error
			if errors.As(err, &rateIssue) {
				return errOutboundRate
			}
			return err
		}
		if !rates.CanStart(target.Balance, target.CreditLimit) {
			return errInsufficientBalance
		}
		record.RateSnapshot = &rates
		return tx.Create(&record).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	switch {
	case errors.Is(err, errInsufficientBalance):
		c.Status(http.StatusPaymentRequired)
	case errors.Is(err, errOutboundRate):
		c.Status(http.StatusForbidden)
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.Status(http.StatusNotFound)
	case err != nil:
		s.log.Warn("呼出路由或话单写入失败")
		c.Status(http.StatusServiceUnavailable)
	case c.Query("limits") == "1":
		writeLimitedRoute(c, "trunk", uri, record.ID, limits)
	default:
		c.String(http.StatusOK, "trunk|%s|%d", uri, record.ID)
	}
}
