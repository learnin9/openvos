package telephony

import (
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
	src, err := c.Auth.source(db, c.Source, c.Proto)
	if err == nil && (src.Kind != "carrier" || !src.AllowReceive) {
		return target, gorm.ErrRecordNotFound
	}
	if err != nil {
		return target, err
	}
	n, err := (Numbers{Caller: caller, Called: c.DID}).receive(src.Plan)
	if err != nil {
		return target, err
	}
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
	if err == nil {
		target.Carrier, target.CarrierID, target.CarrierLimit = src.Code, src.ID, src.MaxCalls
		target.CarrierKey = src.RegistrationKey
		if target.CustomerKey != "" {
			reg, err := RegisteredTarget(db, c.Auth.Native, target.CustomerID, target.CustomerKey)
			if err != nil {
				return target, err
			}
			target.GatewayIP, target.GatewayPort, target.GatewayProto = reg.IP, reg.Port, reg.Proto
		}
		target.Route = n
		target.Sent, err = n.send(target.Plan)
		if target.Username != "" {
			target.Sent.Called = target.Username
		}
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
