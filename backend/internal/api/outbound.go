package api

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/telephony"
	"openvos/internal/validation"
)

var (
	errInsufficientBalance = errors.New("账户可用额度不足")
	errOutboundRate        = errors.New("呼出缺少有效费率")
)

// outboundCall 由 OpenSIPS 通过回环提交，分别核对话机和客户中继身份。
func (s server) outboundCall(c *gin.Context) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 321))
	callID, caller, hasCaller := strings.Cut(string(body), "\n")
	customer := c.Param("proto") != ""
	peer, proto, valid := trunkSource(c)
	if err != nil || callID == "" || len(callID) > 255 || strings.ContainsAny(callID, "\r\n") || customer != hasCaller || customer && (!valid || caller == "") {
		c.Status(http.StatusBadRequest)
		return
	}
	if !customer {
		caller = c.Param("number")
	}
	original := telephony.Numbers{Caller: caller, Called: c.Param("called")}
	var uri string
	kind := "trunk"
	var limits telephony.CallLimits
	var record telephony.CallRecord
	db := s.db.WithContext(c.Request.Context())
	err = db.Transaction(func(tx *gorm.DB) error {
		var target telephony.OutboundTarget
		var err error
		if customer {
			auth := telephony.TrunkAuth{Native: s.opensipsDatabase, Key: c.Query("registration")}
			target, err = auth.CustomerOutbound(tx, peer, proto, original)
		} else {
			target, err = telephony.PhoneOutbound(tx, c.Param("domain"), original)
		}
		if err != nil {
			return err
		}
		if target.CarrierKey != "" {
			reg, err := telephony.RegisteredTarget(tx, s.opensipsDatabase, target.CarrierID, target.CarrierKey)
			if err != nil {
				return err
			}
			target.GatewayIP, target.GatewayPort, target.GatewayProto = reg.IP, reg.Port, reg.Proto
			kind = "dynamic"
		}
		uri = target.URI()
		limits = target.CallLimits
		if uri == "" {
			return errors.New("无效运营商目标地址")
		}
		record = telephony.CallRecord{CreatedAt: time.Now().UTC(), Direction: "outbound",
			Account: target.Account, AccountID: &target.AccountID, Carrier: target.Code, CarrierID: &target.CarrierID, TrunkIP: &target.GatewayIP,
			Caller: original.Caller, Called: original.Called, Target: target.Code, CallID: callID,
			RouteCaller: target.Route.Caller, RouteCalled: target.Route.Called,
			SentCaller: target.Sent.Caller, SentCalled: target.Sent.Called,
			CarrierAccountID: target.CarrierAccountID, CarrierAccountName: target.CarrierAccountName,
			CarrierAccountNumber: target.CarrierAccountNumber}
		if !supportsRoute(c, kind, limits, record) {
			return errors.New("当前信令节点未启用号码变换协议")
		}
		rates, err := target.Rates(tx)
		if err != nil {
			var rateIssue validation.Error
			if errors.As(err, &rateIssue) {
				return errOutboundRate
			}
			return err
		}
		if !rates.Sale.CanStart(target.Balance, target.CreditLimit) ||
			(target.CarrierCheckBalance && !rates.Cost.CanStart(target.CarrierBalance, target.CarrierCreditLimit)) {
			return errInsufficientBalance
		}
		rates.DebitCarrier = target.CarrierAccountID != nil
		record.RateSnapshot = &rates
		return nil
	}, &callReadOnly)
	if err == nil {
		err = record.CreateAuthorized(db, limits)
	}
	var invalid validation.Error
	switch {
	case errors.Is(err, errInsufficientBalance), errors.Is(err, telephony.ErrMonthlyMinimum):
		c.Status(http.StatusPaymentRequired)
	case errors.Is(err, errOutboundRate):
		c.Status(http.StatusForbidden)
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.Status(http.StatusNotFound)
	case errors.As(err, &invalid):
		c.Status(484)
	case err != nil:
		s.log.Warn("呼出路由或话单写入失败")
		c.Status(http.StatusServiceUnavailable)
	case c.Query("limits") == "1":
		writeNumberRoute(c, kind, uri, record.ID, limits, record)
	default:
		c.String(http.StatusOK, "%s|%s|%d", kind, uri, record.ID)
	}
}
