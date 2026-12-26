package telephony

import (
	"errors"
	"fmt"

	"gorm.io/gorm"

	"openvos/internal/billing"
)

// CallFlow 只保存实呼当时的业务判断。不要序列化设备、鉴权信息或数据库错误。
type CallFlow struct {
	Steps   []CallStep `json:"steps"`
	Problem string     `json:"problem,omitempty"`
	Reason  string     `json:"-"` // 写入话单的 failure_reason，供列表直接筛选。
}

type CallStep struct {
	Stage  string `json:"stage"`
	Detail string `json:"detail"`
}

// 只有本机路由明确上报且响应码相符时才归因，避免把对端同码响应当成本机错误。
var localFailure = map[string]int{
	"over_limit": 480, "offline": 480, "dialog": 500, "rewrite": 500,
	"no_sdp": 488, "media": 503, "relay": 503, "bad_route": 503,
}

func (f *CallFlow) Add(stage, detail string) {
	if f != nil {
		f.Steps = append(f.Steps, CallStep{Stage: stage, Detail: detail})
	}
}

func (f *CallFlow) Stop(reason, detail string) {
	if f != nil {
		f.Reason, f.Problem = reason, detail
	}
}

// 固定中继可能在进入选路前被拒绝，动态中继在鉴权后检查同一组权限。
func (f *CallFlow) DenyCustomer(t Trunk) {
	if !t.AllowReceive {
		f.Stop("outbound_off", "客户中继 "+t.Code+" 未开启「允许接收」")
	} else {
		f.Stop("outbound_off", "客户中继 "+t.Code+" 未开启「允许客户中继发起呼出」")
	}
}

func (f *CallFlow) Gateway(code, ip string, port uint16, proto string) {
	f.Add("目标地址", fmt.Sprintf("中继 %s · %s · 端口 %d / %s", code, ip, port, proto))
}

func (f *CallFlow) rate(stage string, match billing.MatchedRate) {
	if match.ID == 0 {
		return
	}
	prefix := func(s string) string {
		if s == "" {
			return "不限"
		}
		return s
	}
	f.Add(stage, fmt.Sprintf("费率组「%s」 · 条目 #%d · 被叫前缀 %s · 主叫前缀 %s",
		match.Group, match.ID, prefix(match.CalledPrefix), prefix(match.CallerPrefix)))
}

// 仅在选路失败后用原只读事务区分未配置、停用和禁止送话。
// 多个出口可能被不同条件排除，不能只拿第一条候选解释全部原因。
func (t *OutboundTarget) explainRouteMiss(db *gorm.DB) {
	t.Flow.Stop("out_route", "路由被叫 "+t.Route.Called+" 未匹配可用出口")
	var state struct {
		Code                                          string
		Active, Configured, Matched, Enabled, CanSend bool
	}
	err := db.Raw(`SELECT a.code, a.enabled AND NOT a.closed AS active,
 EXISTS(SELECT 1 FROM outbound_routes x WHERE x.account_id=a.id) AS configured,
 COUNT(r.id)>0 AS matched, COALESCE(MAX(r.enabled),0) AS enabled,
 COALESCE(MAX(r.enabled AND t.allow_send AND t.kind='carrier'),0) AS can_send
 FROM accounts a LEFT JOIN outbound_routes r ON r.account_id=a.id AND ? LIKE CONCAT(r.prefix,'%')
 LEFT JOIN trunks t ON t.id=r.target_trunk_id
 WHERE a.id=? GROUP BY a.id,a.code,a.enabled,a.closed`, t.Route.Called, t.AccountID).Scan(&state).Error
	if err != nil || state.Code == "" {
		return
	}
	t.Account = state.Code
	switch {
	case !state.Active:
		t.Flow.Stop("account_off", "计费账户 "+t.Account+" 已停用或注销")
	case !state.Configured:
		t.Flow.Stop("out_route", "账户 "+t.Account+" 尚未配置呼出路由，路由被叫为 "+t.Route.Called)
	case !state.Matched:
		t.Flow.Stop("out_route", "账户 "+t.Account+" 的呼出路由没有匹配被叫 "+t.Route.Called+" 的前缀")
	case !state.Enabled:
		t.Flow.Stop("route_off", "匹配被叫 "+t.Route.Called+" 的呼出路由均已停用")
	case !state.CanSend:
		t.Flow.Stop("send_off", "匹配到的启用路由没有可送话的运营商中继")
	default:
		t.Flow.Stop("carrier_off", "候选出口所绑定的运营商结算账户均不可用")
	}
}

func (t *InboundTarget) explainRouteMiss(db *gorm.DB) {
	t.Flow.Stop("in_route", "中继 "+t.Carrier+" 未匹配可用的呼入路由，DID "+t.Route.Called)
	var state struct {
		ID, AccountID                   uint64
		Code                            string
		Enabled, Active, Allowed, Phone bool
	}
	err := db.Table("inbound_routes r").
		Select(`r.id,r.account_id,r.enabled,a.code,a.enabled AND NOT a.closed AS active,
 r.extension_id IS NOT NULL AS phone, (`+billing.MonthlyMinimumAllowsService("a")+`) AS allowed`).
		Joins("JOIN accounts a ON a.id=r.account_id").
		Where("r.source_trunk_id=? AND r.did=?", t.CarrierID, t.Route.Called).Take(&state).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		t.Flow.Stop("in_route", "中继 "+t.Carrier+" 未配置 DID "+t.Route.Called+" 的呼入路由")
	}
	if err != nil {
		return
	}
	t.AccountID, t.Account = state.AccountID, state.Code
	ref := fmt.Sprintf("呼入路由 #%d · DID %s", state.ID, t.Route.Called)
	switch {
	case !state.Enabled:
		t.Flow.Stop("route_off", ref+" 已停用")
	case !state.Active:
		t.Flow.Stop("account_off", ref+" 所属账户 "+t.Account+" 已停用或注销")
	case !state.Allowed:
		t.Flow.Stop("monthly_hold", "账户 "+t.Account+" 因月最低消费暂停服务")
	case state.Phone:
		t.Flow.Stop("phone_off", ref+" 关联的话机不可用")
	default:
		t.Flow.Stop("send_off", ref+" 关联的客户中继不可用或未开启送话")
	}
}
