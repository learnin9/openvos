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
	record := telephony.CallRecord{CreatedAt: time.Now().UTC(), Direction: "outbound",
		Caller: original.Caller, Called: original.Called, CallID: callID}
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
		record.Flow = target.Flow
		record.Account, record.Carrier, record.Target = target.Account, target.Code, target.Code
		if target.AccountID != 0 {
			record.AccountID = &target.AccountID
		}
		if target.CarrierID != 0 {
			record.CarrierID = &target.CarrierID
		}
		record.RouteCaller, record.RouteCalled = target.Route.Caller, target.Route.Called
		record.CarrierAccountID, record.CarrierAccountName = target.CarrierAccountID, target.CarrierAccountName
		record.CarrierAccountNumber = target.CarrierAccountNumber
		if err != nil {
			return err
		}
		if target.CarrierKey != "" {
			reg, err := telephony.RegisteredTarget(tx, s.opensipsDatabase, target.CarrierID, target.CarrierKey)
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					record.Flow.Stop("trunk_offline", "运营商中继 "+target.Code+" 缺少有效注册位置")
				}
				return err
			}
			record.Flow.Add("注册检查", "运营商中继 "+target.Code+" 已找到有效注册位置")
			target.GatewayIP, target.GatewayPort, target.GatewayProto = reg.IP, reg.Port, reg.Proto
			kind = "dynamic"
		}
		uri = target.URI()
		limits = target.CallLimits
		if uri == "" {
			record.Flow.Stop("bad_target", "运营商中继 "+target.Code+" 送话地址无效")
			return errors.New("无效运营商目标地址")
		}
		record.TrunkIP = &target.GatewayIP
		record.Flow.Gateway(target.Code, target.GatewayIP, target.GatewayPort, target.GatewayProto)
		record.SentCaller, record.SentCalled = target.Sent.Caller, target.Sent.Called
		if !supportsRoute(c, kind, limits, record) {
			record.Flow.Stop("node_version", "当前信令节点不支持所需的号码改写或动态中继")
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
		if !rates.Sale.CanStart(target.Balance, target.CreditLimit) {
			record.Flow.Stop("sale_credit", "客户账户 "+target.Account+" 可用额度不足")
			return errInsufficientBalance
		}
		record.Flow.Add("客户额度", "账户 "+target.Account+" 通过呼出额度校验")
		if target.CarrierCheckBalance {
			if !rates.Cost.CanStart(target.CarrierBalance, target.CarrierCreditLimit) {
				record.Flow.Stop("cost_credit", "运营商结算账户 "+target.CarrierAccountNumber+" 可用额度不足")
				return errInsufficientBalance
			}
			record.Flow.Add("运营商额度", "结算账户 "+target.CarrierAccountNumber+" 通过额度校验")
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
		s.rejectCall(c, record, http.StatusPaymentRequired)
	case errors.Is(err, errOutboundRate):
		s.rejectCall(c, record, http.StatusForbidden)
	case errors.Is(err, gorm.ErrRecordNotFound):
		s.rejectCall(c, record, http.StatusNotFound)
	case errors.As(err, &invalid):
		s.rejectCall(c, record, 484)
	case err != nil:
		s.log.Warn("呼出路由或话单写入失败")
		s.rejectCall(c, record, http.StatusServiceUnavailable)
	case c.Query("limits") == "1":
		writeNumberRoute(c, kind, uri, record.ID, limits, record)
	default:
		c.String(http.StatusOK, "%s|%s|%d", kind, uri, record.ID)
	}
}
