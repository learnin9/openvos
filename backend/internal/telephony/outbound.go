package telephony

import (
	"errors"
	"fmt"
	"net/netip"

	"gorm.io/gorm"

	"openvos/internal/billing"
	"openvos/internal/validation"
)

// Preview 的来源由管理端显式选择。实际通话只接受鉴权后的话机或精确匹配的中继。
type Preview struct {
	AccountID   uint64 `json:"accountId,string"`
	Number      string `json:"number"`
	Caller      string `json:"caller"`
	ExtensionID uint64 `json:"extensionId,string"`
	CustomerID  uint64 `json:"customerId,string"`
}

type Match struct {
	Code      string          `json:"code"`
	Prefix    string          `json:"prefix"`
	Priority  uint32          `json:"priority"`
	Account   string          `json:"account"`
	Original  Numbers         `json:"original" gorm:"-"`
	Route     Numbers         `json:"route" gorm:"-"`
	Sent      Numbers         `json:"sent" gorm:"-"`
	CostAfter bool            `json:"costAfter" gorm:"-"`
	Details   *PreviewDetails `json:"details,omitempty" gorm:"-"`
}

// PreviewDetails 只在号码预览时记录实际经过的步骤。入口、出口按各自的条件独立匹配。
type PreviewDetails struct {
	Received        *Numbers `json:"received,omitempty"`
	MapCaller       bool     `json:"mapCaller,omitempty"`
	CallerMappingID uint64   `json:"callerMappingId,string,omitempty"`
	MappedCaller    string   `json:"mappedCaller,omitempty"`
	BillExtension   bool     `json:"billExtension,omitempty"`
	UseExtension    bool     `json:"useExtension,omitempty"`
	MapCalled       bool     `json:"mapCalled,omitempty"`
	CalledMappingID uint64   `json:"calledMappingId,string,omitempty"`
	MappedCalled    string   `json:"mappedCalled,omitempty"`
}

// PreviewMiss 仅向管理端提供已知的未命中原因，数据库错误仍由上层统一处理。
type PreviewMiss string

func (m PreviewMiss) Error() string { return string(m) }
func (m PreviewMiss) Unwrap() error { return gorm.ErrRecordNotFound }

func (d *PreviewDetails) explain(err error, message PreviewMiss) error {
	if d != nil && errors.Is(err, gorm.ErrRecordNotFound) {
		return message
	}
	return err
}

func (d *PreviewDetails) callerSummary() string {
	switch {
	case d.Received == nil:
		return ""
	case !d.MapCaller:
		return "客户中继未开启主叫号码变换，按中继账户选路。"
	case d.MappedCaller == "":
		return "接收后主叫 " + d.Received.Caller + " 未命中映射，按中继账户选路。"
	case d.BillExtension:
		return "主叫映射命中话机 " + d.MappedCaller + "，按话机账户选路。"
	default:
		return "主叫映射命中话机 " + d.MappedCaller + "，按中继账户选路。"
	}
}

type OutboundTarget struct {
	Match
	CallLimits
	Flow                 *CallFlow `gorm:"-"`
	AccountID            uint64
	Balance              billing.Money
	CreditLimit          billing.Money
	CarrierAccountID     *uint64
	CarrierAccountName   string
	CarrierAccountNumber string
	CarrierBalance       billing.Money
	CarrierCreditLimit   billing.Money
	CarrierCheckBalance  bool
	GatewayIP            string
	GatewayPort          uint16
	GatewayProto         string
	SaleGroupID          *uint64
	CostGroupID          *uint64
	Plan                 *DialPlan `gorm:"type:text;serializer:json"`
}

func (t OutboundTarget) Rates(db *gorm.DB) (billing.RatePair, error) {
	cost := t.Route
	if t.CostAfter {
		cost = t.Sent
	}
	rates, err := billing.MatchRates(db, t.SaleGroupID, t.CostGroupID, t.Route.Called, t.Route.Caller, cost.Called, cost.Caller)
	if t.Flow != nil {
		t.Flow.rate("销售费率", rates.Sale)
		if rates.Sale.ID != 0 {
			t.Flow.Add("成本计费号码", "主叫 "+cost.Caller+" · 被叫 "+cost.Called)
			t.Flow.rate("成本费率", rates.Cost)
		}
		var issue validation.Error
		if errors.As(err, &issue) {
			side, group := "sale", t.SaleGroupID
			if rates.Sale.ID != 0 {
				side, group = "cost", t.CostGroupID
			}
			if group == nil {
				t.Flow.Stop(side+"_group", issue.Error())
			} else {
				t.Flow.Stop(side+"_rate", fmt.Sprintf("%s · 费率组 #%d", issue.Error(), *group))
			}
		}
	}
	return rates, err
}

func (p Preview) Lookup(db *gorm.DB) (Match, error) {
	var t OutboundTarget
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		t, err = p.resolve(tx, 0, &PreviewDetails{})
		return err
	})
	return t.Match, err
}

func PhoneOutbound(db *gorm.DB, domain string, n Numbers) (OutboundTarget, error) {
	if !digits.MatchString(n.Caller) || !digits.MatchString(n.Called) || len(domain) > 64 || !domainPattern.MatchString(domain) {
		return OutboundTarget{}, gorm.ErrRecordNotFound
	}
	var e Extension
	if err := db.Where("username=? AND domain=?", n.Caller, domain).Take(&e).Error; err != nil {
		return OutboundTarget{}, err
	}
	flow := &CallFlow{}
	flow.Add("话机接入", e.Username+"@"+e.Domain)
	if !e.Enabled {
		flow.Stop("phone_off", "来源话机 "+e.Username+" 已停用")
		return OutboundTarget{Flow: flow, AccountID: e.AccountID}, gorm.ErrRecordNotFound
	}
	return fromPhone(db, e, n.Called, 0, nil, flow)
}

func CustomerOutbound(db *gorm.DB, peer netip.AddrPort, proto string, n Numbers) (OutboundTarget, error) {
	return (TrunkAuth{}).CustomerOutbound(db, peer, proto, n)
}

func (a TrunkAuth) CustomerOutbound(db *gorm.DB, peer netip.AddrPort, proto string, n Numbers) (OutboundTarget, error) {
	if !digits.MatchString(n.Caller) || !digits.MatchString(n.Called) {
		return OutboundTarget{}, validation.Error("客户中继的主被叫必须是 1 至 64 位数字")
	}
	t, err := a.Source(db, peer, proto)
	if err != nil {
		return OutboundTarget{}, err
	}
	if t.Kind != "customer" || t.AccountID == nil {
		return OutboundTarget{}, gorm.ErrRecordNotFound
	}
	flow := &CallFlow{}
	flow.Add("客户中继接入", t.Code+" · "+peer.String()+" / "+proto)
	if !t.AllowsOutbound() {
		flow.DenyCustomer(t)
		return OutboundTarget{Flow: flow, AccountID: *t.AccountID}, gorm.ErrRecordNotFound
	}
	return fromCustomer(db, t, n, 0, nil, flow)
}

func fromPhone(db *gorm.DB, e Extension, called string, carrierID uint64, details *PreviewDetails, flow *CallFlow) (OutboundTarget, error) {
	t := OutboundTarget{Flow: flow, AccountID: e.AccountID, CallLimits: CallLimits{ExtensionID: e.ID, EndpointLimit: e.MaxCalls}}
	t.Details = details
	t.Original = Numbers{Caller: e.Username, Called: called}
	var err error
	t.Route, err = t.Original.receive(e.Plan, "话机接收", flow)
	if err != nil {
		return t, err
	}
	return t.chooseCarrier(db, carrierID)
}

func fromCustomer(db *gorm.DB, c Trunk, n Numbers, carrierID uint64, details *PreviewDetails, flow *CallFlow) (OutboundTarget, error) {
	t := OutboundTarget{Flow: flow}
	t.Details = details
	if carrierID == 0 && (!c.AllowsOutbound() || n.Caller == "") {
		return t, validation.Error("请选择已开放呼出的客户中继并填写主叫")
	}
	t.AccountID = *c.AccountID
	t.Original = n
	if err := t.receiveCustomer(db, c); err != nil {
		return t, err
	}
	// 切换计费主体时，还须校验中继账户本身没有停用。
	if t.AccountID != *c.AccountID {
		var active bool
		if err := db.Table("accounts").Select("enabled").Where("id=?", *c.AccountID).Scan(&active).Error; err != nil {
			return t, err
		}
		if !active {
			flow.Stop("account_off", "客户中继 "+c.Code+" 所属账户已停用")
			return t, details.explain(gorm.ErrRecordNotFound, "客户中继所属账户不可用，按话机账户计费时两个账户都须启用")
		}
	}
	return t.chooseCarrier(db, carrierID)
}

// 话机计费只能由管理员显式建立的映射触发，不能按客户提供的主叫直接切换账户。
func (t *OutboundTarget) receiveCustomer(db *gorm.DB, c Trunk) error {
	t.CustomerKey = c.RegistrationKey
	t.CustomerID, t.EndpointLimit = c.ID, c.MaxCalls
	t.customerAccountID = *c.AccountID
	t.SaleGroupID = c.RateGroupID
	n, err := t.Original.receive(c.Plan, "中继接收", t.Flow)
	if err != nil {
		return err
	}
	t.Route = n
	if t.Details != nil {
		t.Details.Received = new(n)
		t.Details.MapCaller = c.Plan != nil && c.Plan.MapCaller
	}
	if c.Plan == nil || !c.Plan.MapCaller || n.Caller == "" {
		return nil
	}
	e, err := lookupMapping(db.Where("m.customer_id=? AND m.caller=?", c.ID, n.Caller))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			t.Flow.Stop("mapping", "主叫 "+n.Caller+" 命中映射，但关联话机不可用")
		}
		return t.Details.explain(err, "主叫映射已命中，但关联话机不可用，请检查话机启停、号码和所属账户")
	}
	if e == nil {
		t.Flow.Add("主叫映射", n.Caller+" 未命中映射，使用客户中继账户")
		return nil
	}
	t.Flow.Add("主叫映射", fmt.Sprintf("映射 #%d · %s → 话机 %s", e.MappingID, n.Caller, e.Username))
	t.Route.Caller = e.Username
	t.callerMapping = e
	if t.Details != nil {
		t.Details.CallerMappingID = e.MappingID
		t.Details.MappedCaller = e.Username
		t.Details.BillExtension = c.Plan.BillExtension
		t.Details.UseExtension = c.Plan.UseExtension
	}
	if c.Plan.BillExtension {
		t.AccountID, t.SaleGroupID = e.AccountID, nil
		t.Flow.Add("计费归属", "按映射话机所属账户选路和计费")
	} else {
		t.Flow.Add("计费归属", "按客户中继所属账户选路和计费")
	}
	if c.Plan.UseExtension {
		t.MappedID, t.MappedLimit = e.ID, e.MaxCalls
		t.Route, err = t.Route.receive(e.Plan, "映射话机接收", t.Flow)
	}
	return err
}

func (t *OutboundTarget) send(db *gorm.DB) error {
	n := t.Route
	if t.Plan != nil && t.Plan.MapCalled {
		if t.Details != nil {
			t.Details.MapCalled = true
		}
		m, err := lookupMapping(db.Where("m.account_id=? AND m.username=?", t.AccountID, n.Called))
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				t.Flow.Stop("mapping", "被叫 "+n.Called+" 命中映射，但关联话机不可用")
			}
			return t.Details.explain(err, "被叫映射已命中，但关联话机不可用，请检查话机启停、号码和所属账户")
		}
		if m != nil {
			t.Flow.Add("被叫映射", fmt.Sprintf("映射 #%d · %s → %s", m.MappingID, n.Called, m.Called))
			t.calledMapping = m
			n.Called = m.Called
			if t.Details != nil {
				t.Details.CalledMappingID = m.MappingID
				t.Details.MappedCalled = m.Called
			}
		} else {
			t.Flow.Add("被叫映射", n.Called+" 未命中映射，沿用路由被叫")
		}
	}
	var err error
	t.Sent, err = n.send(t.Plan, t.Flow)
	t.CostAfter = t.Plan != nil && t.Plan.CostAfter
	return err
}

// 实呼、路由预览、指定出口的费率试算共用同一处理顺序。
func (p Preview) resolve(db *gorm.DB, carrierID uint64, details *PreviewDetails) (OutboundTarget, error) {
	var t OutboundTarget
	if p.AccountID == 0 || !digits.MatchString(p.Number) || p.Caller != "" && !digits.MatchString(p.Caller) || p.ExtensionID != 0 && p.CustomerID != 0 {
		return t, validation.Error("请选择账户和单一来源，号码须为 1 至 64 位数字")
	}
	t.AccountID = p.AccountID
	t.Details = details
	t.Original = Numbers{Caller: p.Caller, Called: p.Number}
	t.Route = t.Original
	switch {
	case p.ExtensionID != 0:
		var e Extension
		if err := db.Where("id=? AND account_id=? AND enabled=1", p.ExtensionID, p.AccountID).Take(&e).Error; err != nil {
			return t, details.explain(err, "来源话机不可用，请检查话机是否启用且属于所选账户")
		}
		return fromPhone(db, e, p.Number, carrierID, details, nil)
	case p.CustomerID != 0:
		var c Trunk
		if err := db.Where("id=? AND kind='customer' AND account_id=?", p.CustomerID, p.AccountID).Take(&c).Error; err != nil {
			return t, details.explain(err, "来源中继不可用，请检查客户中继及其所属账户")
		}
		return fromCustomer(db, c, t.Original, carrierID, details, nil)
	}
	return t.chooseCarrier(db, carrierID)
}

// 试算可指定运营商，实呼和路由预览必须按规整后的被叫选择启用的出口。
func (t OutboundTarget) chooseCarrier(db *gorm.DB, carrierID uint64) (OutboundTarget, error) {
	t.Flow.Add("路由号码", "主叫 "+t.Route.Caller+" · 被叫 "+t.Route.Called)
	query := outboundRoutes(db, t.Route.Called).Where("r.account_id=?", t.AccountID)
	routeColumns := "r.id AS route_id,r.prefix,r.priority,"
	if carrierID != 0 {
		query = db.Table("accounts AS a").Joins("JOIN trunks t ON t.id=? AND t.kind='carrier'", carrierID).Where("a.id=?", t.AccountID)
		routeColumns = ""
	} else {
		// 未绑定的中继仍可按专用成本价送话，已绑定但失效的结算账户不能绕过校验。
		query = query.Where("(t.carrier_account_id IS NULL OR ca.enabled=1)")
	}
	sale := t.SaleGroupID
	err := query.Select(routeColumns + `a.code AS account,a.balance,a.credit_limit,t.code,t.plan,
 t.id AS carrier_id,t.max_calls AS carrier_limit,t.registration_key AS carrier_key,
 ca.id AS carrier_account_id,ca.name AS carrier_account_name,ca.number AS carrier_account_number,
 ca.balance AS carrier_balance,ca.credit_limit AS carrier_credit_limit,ca.check_balance AS carrier_check_balance,
 t.gateway_ip,t.gateway_port,t.gateway_proto,a.rate_group_id AS sale_group_id,
 COALESCE(t.rate_group_id,ca.rate_group_id) AS cost_group_id`).
		Joins("LEFT JOIN carrier_accounts ca ON ca.id=t.carrier_account_id").Take(&t).Error
	if err != nil {
		if t.Flow != nil && errors.Is(err, gorm.ErrRecordNotFound) {
			t.explainRouteMiss(db)
		}
		if t.Details != nil && errors.Is(err, gorm.ErrRecordNotFound) {
			return t, PreviewMiss(t.Details.callerSummary() + "路由被叫 " + t.Route.Called + " 未匹配可用出口，请检查计费账户、呼出前缀和运营商送话权限")
		}
		return t, err
	}
	if sale != nil {
		t.SaleGroupID = sale
	}
	t.Flow.Add("呼出选路", fmt.Sprintf("账户 %s · 路由 #%d · 前缀 %s · 优先级 %d → 运营商中继 %s", t.Account, t.RouteID, t.Prefix, t.Priority, t.Code))
	err = t.send(db)
	return t, err
}

type QuoteRequest struct {
	AccountID   uint64 `json:"accountId,string"`
	CustomerID  uint64 `json:"customerId,string"`
	ExtensionID uint64 `json:"extensionId,string"`
	CarrierID   uint64 `json:"carrierId,string"`
	Caller      string `json:"caller"`
	Called      string `json:"called"`
	DurationMS  uint32 `json:"durationMs"`
}

func (q QuoteRequest) Preview(db *gorm.DB) (billing.Quote, error) {
	var result billing.Quote
	if q.CarrierID == 0 {
		return result, validation.Error("请选择落地中继")
	}
	p := Preview{AccountID: q.AccountID, Number: q.Called, Caller: q.Caller, CustomerID: q.CustomerID, ExtensionID: q.ExtensionID}
	err := db.Transaction(func(tx *gorm.DB) error {
		t, err := p.resolve(tx, q.CarrierID, nil)
		if err != nil {
			return err
		}
		rates, err := t.Rates(tx)
		if err == nil {
			result = rates.Calculate(q.DurationMS)
		}
		return err
	})
	return result, err
}

func (t OutboundTarget) URI() string {
	return trunkURI(t.Sent.Called, t.GatewayIP, t.GatewayPort, t.GatewayProto)
}
