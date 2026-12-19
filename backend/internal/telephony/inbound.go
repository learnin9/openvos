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

type InboundTarget struct {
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
		Select("e.username, e.domain, t.gateway_ip, t.gateway_port, t.gateway_proto").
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
	if t.Username == "" && endpoint(t.GatewayIP, t.GatewayPort, t.GatewayProto) {
		addr, _ := netip.ParseAddr(t.GatewayIP)
		peer := netip.AddrPortFrom(addr.Unmap(), t.GatewayPort)
		return "trunk", "sip:" + did + "@" + peer.String() + ";transport=" + t.GatewayProto
	}
	return "", ""
}
