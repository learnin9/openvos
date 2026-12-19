package telephony

import (
	"net/netip"

	"gorm.io/gorm"
)

type InboundCall struct {
	Source netip.AddrPort
	Proto  string
	DID    string
}

// CallLimits 用业务主键关联两个方向的对话，改名或调整上限时仍计入已有通话。
type CallLimits struct {
	CarrierID     uint64
	CarrierLimit  uint16
	ExtensionID   uint64
	CustomerID    uint64
	EndpointLimit uint16
}

type InboundTarget struct {
	CallLimits
	Account      string
	Carrier      string
	Customer     string
	Username     string
	Domain       string
	GatewayIP    string
	GatewayPort  uint16
	GatewayProto string
}

func (c InboundCall) Lookup(db *gorm.DB) (InboundTarget, error) {
	var target InboundTarget
	if !digits.MatchString(c.DID) {
		return target, gorm.ErrRecordNotFound
	}
	err := db.Table("inbound_routes AS r").
		Select(`a.code AS account, src.code AS carrier, t.code AS customer, e.username, e.domain,
			t.gateway_ip, t.gateway_port, t.gateway_proto, src.id AS carrier_id, src.max_calls AS carrier_limit,
			e.id AS extension_id, t.id AS customer_id, COALESCE(e.max_calls, t.max_calls) AS endpoint_limit`).
		Joins("JOIN trunks AS src ON src.id=r.source_trunk_id AND src.kind='carrier' AND src.allow_receive=1").
		Joins("JOIN accounts AS a ON a.id=r.account_id AND a.enabled=1").
		Joins("LEFT JOIN extensions AS e ON e.id=r.extension_id AND e.account_id=r.account_id AND e.enabled=1").
		Joins("LEFT JOIN trunks AS t ON t.id=r.target_trunk_id AND t.account_id=r.account_id AND t.kind='customer' AND t.allow_send=1").
		Where("src.source_ip=? AND src.source_port=? AND src.source_proto=? AND r.did=? AND r.enabled=1",
			c.Source.Addr().Unmap().String(), c.Source.Port(), c.Proto, c.DID).
		Where("e.id IS NOT NULL OR t.id IS NOT NULL").
		Take(&target).Error
	return target, err
}

func (t InboundTarget) URI(did string) (string, string) {
	if t.Username != "" && digits.MatchString(t.Username) && len(t.Domain) <= 64 && domainPattern.MatchString(t.Domain) {
		return "phone", "sip:" + t.Username + "@" + t.Domain
	}
	if t.Username == "" {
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
