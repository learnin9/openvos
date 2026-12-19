package telephony

import "gorm.io/gorm"

type OutboundPhoneCall struct {
	Number string
	Domain string
	Called string
}

type OutboundTarget struct {
	Account      string
	Carrier      string
	GatewayIP    string
	GatewayPort  uint16
	GatewayProto string
}

func (c OutboundPhoneCall) Lookup(db *gorm.DB) (OutboundTarget, error) {
	var target OutboundTarget
	if !digits.MatchString(c.Number) || !digits.MatchString(c.Called) ||
		len(c.Domain) > 64 || !domainPattern.MatchString(c.Domain) {
		return target, gorm.ErrRecordNotFound
	}
	err := outboundRoutes(db, c.Called).
		Select("a.code AS account, t.code AS carrier, t.gateway_ip, t.gateway_port, t.gateway_proto").
		Joins("JOIN extensions e ON e.account_id=a.id AND e.enabled=1").
		Where("e.username=? AND e.domain=?", c.Number, c.Domain).Take(&target).Error
	return target, err
}

func (t OutboundTarget) URI(number string) string {
	return trunkURI(number, t.GatewayIP, t.GatewayPort, t.GatewayProto)
}
