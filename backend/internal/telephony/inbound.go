package telephony

import (
	"errors"
	"fmt"
	"net/netip"

	"gorm.io/gorm"

	"openvos/internal/billing"
)

type InboundCall struct {
	Auth   TrunkAuth
	Source netip.AddrPort
	Proto  string
	DID    string
}

// CallLimits 用业务主键关联两个方向的对话，改名或调整上限时仍计入已有通话。
type CallLimits struct {
	MappedID      uint64
	MappedLimit   uint16
	CarrierID     uint64
	CarrierLimit  uint16
	ExtensionID   uint64
	CustomerID    uint64
	EndpointLimit uint16
	CarrierKey    string
	CustomerKey   string
	// 选路时记录的关联只用于写话单前复核，不发给信令节点。
	RouteID           uint64
	customerAccountID uint64
	callerMapping     *mappedNumber
	calledMapping     *mappedNumber
}

type InboundTarget struct {
	Flow  *CallFlow `gorm:"-"`
	Plan  *DialPlan `gorm:"type:text;serializer:json"`
	Route Numbers   `gorm:"-"`
	Sent  Numbers   `gorm:"-"`
	CallLimits
	AccountID    uint64
	Account      string
	Carrier      string
	Customer     string
	Username     string
	Domain       string
	GatewayIP    string
	GatewayPort  uint16
	GatewayProto string
}

func (c InboundCall) Lookup(db *gorm.DB, caller string) (InboundTarget, error) {
	var target InboundTarget
	if !digits.MatchString(c.DID) {
		return target, gorm.ErrRecordNotFound
	}
	src, err := c.Auth.Source(db, c.Source, c.Proto)
	if err != nil {
		return target, err
	}
	if src.Kind != "carrier" {
		return target, gorm.ErrRecordNotFound
	}
	target.Carrier, target.CarrierID, target.CarrierLimit = src.Code, src.ID, src.MaxCalls
	target.CarrierKey = src.RegistrationKey
	target.Flow = &CallFlow{}
	target.Flow.Add("运营商接入", src.Code+" · "+c.Source.String()+" / "+c.Proto)
	if !src.AllowReceive {
		target.Flow.Stop("receive_off", "运营商中继 "+src.Code+" 未开启接收")
		return target, gorm.ErrRecordNotFound
	}
	n, err := (Numbers{Caller: caller, Called: c.DID}).receive(src.Plan, "中继接收", target.Flow)
	if err != nil {
		return target, err
	}
	target.Route = n
	err = db.Table("inbound_routes AS r").
		Select(`r.id AS route_id, a.id AS account_id, a.code AS account, t.code AS customer, t.plan, e.username, e.domain,
			t.gateway_ip, t.gateway_port, t.gateway_proto, t.registration_key AS customer_key,
			e.id AS extension_id, t.id AS customer_id, COALESCE(e.max_calls, t.max_calls) AS endpoint_limit`).
		Joins("JOIN accounts AS a ON a.id=r.account_id AND a.enabled=1 AND a.closed=0").
		Joins("LEFT JOIN extensions AS e ON e.id=r.extension_id AND e.account_id=r.account_id AND e.enabled=1").
		Joins("LEFT JOIN trunks AS t ON t.id=r.target_trunk_id AND t.account_id=r.account_id AND t.kind='customer' AND t.allow_send=1").
		Where("r.source_trunk_id=? AND r.did=? AND r.enabled=1", src.ID, n.Called).
		Where(billing.MonthlyMinimumAllowsService("a")).
		Where("e.id IS NOT NULL OR t.id IS NOT NULL").
		Take(&target).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			target.explainRouteMiss(db)
		}
		return target, err
	}
	destination := "客户中继 " + target.Customer
	if target.Username != "" {
		destination = "话机 " + target.Username + "@" + target.Domain
	}
	target.Flow.Add("呼入选路", fmt.Sprintf("DID %s · 路由 #%d · 账户 %s → %s", n.Called, target.RouteID, target.Account, destination))
	if target.CustomerKey != "" {
		reg, err := RegisteredTarget(db, c.Auth.Native, target.CustomerID, target.CustomerKey)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				target.Flow.Stop("trunk_offline", destination+" 缺少有效注册位置")
			}
			return target, err
		}
		target.GatewayIP, target.GatewayPort, target.GatewayProto = reg.IP, reg.Port, reg.Proto
		target.Flow.Add("注册检查", destination+" 已找到有效注册位置")
	}
	target.Sent, err = n.send(target.Plan, target.Flow)
	if target.Username != "" {
		target.Sent.Called = target.Username
	}
	return target, err
}

func (t InboundTarget) URI(did string) (string, string) {
	if t.Username != "" && digits.MatchString(t.Username) && len(t.Domain) <= 64 && domainPattern.MatchString(t.Domain) {
		return "phone", "sip:" + t.Username + "@" + t.Domain
	}
	if t.Username == "" {
		if t.CustomerKey != "" {
			return "dynamic", trunkURI(did, t.GatewayIP, t.GatewayPort, t.GatewayProto)
		}
		return "trunk", trunkURI(did, t.GatewayIP, t.GatewayPort, t.GatewayProto)
	}
	return "", ""
}

func trunkURI(number, ip string, port uint16, proto string) string {
	if !digits.MatchString(number) || !endpoint(ip, port, proto) {
		return ""
	}
	addr, _ := netip.ParseAddr(ip)
	peer := netip.AddrPortFrom(addr.Unmap(), port)
	return "sip:" + number + "@" + peer.String() + ";transport=" + proto
}
