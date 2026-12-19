package telephony

import (
	"gorm.io/gorm"

	"openvos/internal/billing"
)

type OutboundPhoneCall struct {
	Number string
	Domain string
	Called string
}

type OutboundTarget struct {
	CallLimits
	AccountID            uint64
	Balance              billing.Money
	CreditLimit          billing.Money
	Account              string
	Carrier              string
	CarrierAccountID     *uint64
	CarrierAccountName   string
	CarrierAccountNumber string
	GatewayIP            string
	GatewayPort          uint16
	GatewayProto         string
	SaleGroupID          *uint64
	CostGroupID          *uint64
}

func (c OutboundPhoneCall) Lookup(db *gorm.DB) (OutboundTarget, error) {
	var target OutboundTarget
	if !digits.MatchString(c.Number) || !digits.MatchString(c.Called) ||
		len(c.Domain) > 64 || !domainPattern.MatchString(c.Domain) {
		return target, gorm.ErrRecordNotFound
	}
	err := outboundRoutes(db, c.Called).
		Select(`a.id AS account_id, a.code AS account, a.balance, a.credit_limit, t.code AS carrier,
			t.id AS carrier_id, t.max_calls AS carrier_limit, e.id AS extension_id, e.max_calls AS endpoint_limit,
			ca.id AS carrier_account_id, ca.name AS carrier_account_name, ca.number AS carrier_account_number,
			t.gateway_ip, t.gateway_port, t.gateway_proto, a.rate_group_id AS sale_group_id,
			COALESCE(t.rate_group_id, ca.rate_group_id) AS cost_group_id`).
		Joins("LEFT JOIN carrier_accounts ca ON ca.id=t.carrier_account_id").
		Joins("JOIN extensions e ON e.account_id=a.id AND e.enabled=1").
		Where("e.username=? AND e.domain=?", c.Number, c.Domain).Take(&target).Error
	return target, err
}

func (t OutboundTarget) URI(number string) string {
	return trunkURI(number, t.GatewayIP, t.GatewayPort, t.GatewayProto)
}
