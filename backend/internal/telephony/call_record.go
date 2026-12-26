package telephony

import (
	"database/sql"
	"errors"
	"math"
	"net/netip"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/billing"
)

// CallRecord 保存呼叫请求和同机信令事件。未收到的事件保留空时间。
type CallRecord struct {
	ID                   uint64             `json:"id,string"`
	CreatedAt            time.Time          `json:"createdAt" gorm:"not null;index;index:call_carrier_period,priority:2;index:call_customer_period,priority:2;index:call_caller_period,priority:2;index:call_called_period,priority:2;index:call_trunk_ip_period,priority:2;index:call_connected_period,priority:2"`
	Direction            string             `json:"direction" gorm:"size:8;not null;index"`
	Account              string             `json:"account" gorm:"size:64;not null;index:call_account_code"`
	AccountID            *uint64            `json:"accountId,string" gorm:"index:call_customer_period,priority:1"`
	Carrier              string             `json:"carrier" gorm:"size:32;not null;index:call_carrier_code"`
	CarrierID            *uint64            `json:"-"`
	TrunkIP              *string            `json:"trunkIp,omitempty" gorm:"type:inet6;index:call_trunk_ip_period,priority:1"`
	CarrierAccountID     *uint64            `json:"carrierAccountId,string" gorm:"index:call_carrier_period,priority:1"`
	CarrierAccountName   string             `json:"carrierAccountName,omitempty" gorm:"size:64;not null;default:''"`
	CarrierAccountNumber string             `json:"carrierAccountNumber,omitempty" gorm:"size:64;not null;default:''"`
	Caller               string             `json:"caller" gorm:"size:128;not null;index:call_caller_period,priority:1"`
	Called               string             `json:"called" gorm:"size:64;not null;index:call_called_period,priority:1"`
	SentCalled           string             `json:"sentCalled,omitempty" gorm:"size:64;not null;default:''"`
	RouteCaller          string             `json:"routeCaller,omitempty" gorm:"size:128;not null;default:''"`
	RouteCalled          string             `json:"routeCalled,omitempty" gorm:"size:64;not null;default:''"`
	SentCaller           string             `json:"sentCaller,omitempty" gorm:"size:128;not null;default:''"`
	Target               string             `json:"target" gorm:"size:160;not null"`
	CallID               string             `json:"callId" gorm:"size:255;not null"`
	AnsweredAt           *time.Time         `json:"answeredAt"`
	EndedAt              *time.Time         `json:"endedAt"`
	ConnectedSeconds     *int64             `json:"-" gorm:"->;type:bigint GENERATED ALWAYS AS (CASE WHEN ended_at >= answered_at THEN TIMESTAMPDIFF(SECOND, answered_at, ended_at) END) PERSISTENT;index:call_connected_period,priority:1"`
	EndedBy              string             `json:"endedBy" gorm:"size:12;not null;default:''"`
	SIPCode              uint16             `json:"sipCode" gorm:"column:sip_code;not null;default:0"`
	FailureReason        string             `json:"failureReason,omitempty" gorm:"size:16;not null;default:''"`
	Rejected             bool               `json:"rejected,omitempty" gorm:"not null;default:false"`
	Flow                 *CallFlow          `json:"-" gorm:"type:longtext;serializer:json"`
	RelayedAt            *time.Time         `json:"-"`
	RateSnapshot         *billing.RatePair  `json:"-" gorm:"type:longtext;serializer:json"`
	PricingIssue         string             `json:"pricingIssue,omitempty" gorm:"size:255;not null;default:''"`
	RatedAt              *time.Time         `json:"ratedAt,omitempty"`
	Charges              *CallCharges       `json:"charges,omitempty" gorm:"embedded;embeddedPrefix:charge_"`
	Debit                *billing.CallDebit `json:"debit,omitempty" gorm:"foreignKey:CallRecordID;references:ID;-:migration"`
	// 客户对账视图不加载运营商流水。
	CarrierDebit *billing.CarrierDebit `json:"carrierDebit,omitempty" gorm:"foreignKey:CallRecordID;references:ID;-:migration"`
}

type CallCharges struct {
	SaleSeconds int64         `json:"saleSeconds"`
	CostSeconds int64         `json:"costSeconds"`
	Sale        billing.Money `json:"sale"`
	Cost        billing.Money `json:"cost"`
	Profit      billing.Money `json:"profit"`
}

var ErrMonthlyMinimum = errors.New("月最低消费账户当前不可用")

// 结束选路快照后另开短事务，避免 MariaDB 在旧快照上加锁时报 1020。
// 复核最新归属，持有共享锁直到话单提交，防止并发删除或注销。
func (r *CallRecord) CreateAuthorized(db *gorm.DB, limits CallLimits) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := r.lockRoute(tx, limits); err != nil {
			return err
		}
		return tx.Create(r).Error
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
}

func (r *CallRecord) lockRoute(tx *gorm.DB, limits CallLimits) error {
	query := ` FROM accounts a
 JOIN trunks c ON c.id=? AND c.code=? AND c.kind='carrier' AND COALESCE(c.registration_key,'')=?`
	allowsService := billing.MonthlyMinimumAllowsService("a")
	args := []any{r.CarrierID, r.Carrier, limits.CarrierKey, limits.RouteID}
	inbound := r.Direction == "inbound"
	if inbound {
		query += " JOIN inbound_routes r ON r.id=? AND r.source_trunk_id=c.id AND c.allow_receive=1"
	} else {
		query += " JOIN outbound_routes r ON r.id=? AND r.target_trunk_id=c.id AND c.allow_send=1"
	}
	if limits.ExtensionID != 0 {
		query += " JOIN extensions e ON e.id=? AND e.enabled=1 AND e.account_id=a.id"
		args = append(args, limits.ExtensionID)
		if inbound {
			query += " AND r.extension_id=e.id"
		}
	}
	if limits.CustomerID != 0 {
		query += " JOIN trunks t ON t.id=? AND t.kind='customer' AND COALESCE(t.registration_key,'')=?"
		args = append(args, limits.CustomerID, limits.CustomerKey)
		if inbound {
			query += " AND r.target_trunk_id=t.id AND t.allow_send=1 AND t.account_id=a.id"
		} else {
			query += " AND t.allow_receive=1 JOIN accounts owner ON owner.id=t.account_id AND owner.id=? AND owner.enabled=1 AND owner.closed=0"
			allowsService += " AND " + billing.MonthlyMinimumAllowsService("owner")
			args = append(args, limits.customerAccountID)
		}
	}
	// 话机参与计费时未必占用并发，不能仅按 MappedID 判断是否命中了映射。
	if m := limits.callerMapping; m != nil {
		query += ` JOIN number_mappings src ON src.id=? AND src.customer_id=t.id AND src.enabled=1
 JOIN extensions se ON se.id=src.extension_id AND se.id=? AND se.account_id=? AND se.enabled=1`
		args = append(args, m.MappingID, m.ID, m.AccountID)
	}
	if m := limits.calledMapping; m != nil {
		query += ` JOIN number_mappings dst ON dst.id=? AND dst.account_id=a.id AND dst.enabled=1
 JOIN extensions de ON de.id=dst.extension_id AND de.id=? AND de.account_id=a.id AND de.enabled=1`
		args = append(args, m.MappingID, m.ID)
	}
	query += " WHERE a.id=? AND a.enabled=1 AND a.closed=0 AND r.enabled=1 AND r.account_id=a.id"
	var state struct {
		ID      uint64
		Allowed bool
	}
	result := tx.Raw("SELECT a.id, ("+allowsService+") AS allowed"+query+" LOCK IN SHARE MODE", append(args, r.AccountID)...).Scan(&state)
	if result.Error != nil {
		return result.Error
	}
	if state.ID == 0 {
		r.Flow.Stop("route_changed", "写入话单前复核失败，路由、设备、映射或账户已变更")
		return gorm.ErrRecordNotFound
	}
	if !state.Allowed {
		r.Flow.Stop("monthly_hold", "关联账户因月最低消费暂停服务，请核对余额和月结进度")
		if inbound {
			return gorm.ErrRecordNotFound
		}
		return ErrMonthlyMinimum
	}
	return nil
}

func (r *CallRecord) AfterFind(*gorm.DB) error {
	if r.RatedAt == nil {
		r.Charges = nil
	}
	if r.TrunkIP != nil {
		if addr, err := netip.ParseAddr(*r.TrunkIP); err == nil {
			*r.TrunkIP = addr.Unmap().String()
		}
	}
	return nil
}

// RecordEvent 以记录 ID 和 Call-ID 关联信令，在同一事务保存事件、话单金额和余额扣费。
// 已处理的事件不会覆盖时间，收到迟到的应答后可为先到达的 BYE 补齐核算。
func RecordEvent(db *gorm.DB, id uint64, callID string, code int, endedBy, reason string, at time.Time) error {
	at = at.Truncate(time.Millisecond)
	return db.Transaction(func(tx *gorm.DB) error {
		var call CallRecord
		table := "call_records"
		fetch := func(table string) error {
			return tx.Table(table).Omit("Flow").Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id=? AND BINARY call_id=?", id, callID).Take(&call).Error
		}
		err := fetch(table)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			var location CallArchiveLocation
			err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&location, id).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			table, err = CallMonthTable(location.Month)
			if err != nil {
				return err
			}
			err = fetch(table)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
		}
		if err != nil {
			return err
		}

		// 前置拒绝已终结。异步转发回执可晚于应答或挂断，只补记提交转发的事实。
		if call.Rejected {
			return nil
		}
		if endedBy == "relayed" {
			if call.RelayedAt != nil {
				return nil
			}
			return tx.Table(table).Where("id=?", id).Update("relayed_at", at).Error
		}
		fields := make(map[string]any)
		if code >= 200 && code < 300 {
			if call.AnsweredAt != nil || call.SIPCode != 0 {
				return nil
			}
			call.AnsweredAt = &at
			fields["answered_at"], fields["sip_code"] = at, code
		} else {
			if call.EndedAt != nil || (code >= 300 && call.AnsweredAt != nil) {
				return nil
			}
			call.EndedAt, call.EndedBy = &at, endedBy
			fields["ended_at"], fields["ended_by"] = at, endedBy
			if code >= 300 {
				fields["sip_code"] = code
				if localFailure[reason] == code {
					fields["failure_reason"] = reason
				}
			}
		}
		if call.Direction == "outbound" && call.EndedAt != nil && call.RatedAt == nil {
			ratedAt := time.Now().UTC()
			charges := call.rateCall(fields)
			if charges != nil {
				var cost billing.Money
				if call.RateSnapshot != nil && call.RateSnapshot.DebitCarrier {
					cost = charges.Cost
				}
				if err := billing.DebitCall(tx, call.ID, call.AccountID, call.CarrierAccountID, charges.Sale, cost, ratedAt); err != nil {
					return err
				}
				fields["rated_at"] = ratedAt
			}
		}
		if err := tx.Table(table).Model(&call).Updates(fields).Error; err != nil {
			return err
		}
		return call.markReport(tx)
	})
}

func (r CallRecord) rateCall(fields map[string]any) *CallCharges {
	var charges CallCharges
	if r.EndedBy != "failed" && r.EndedBy != "cancelled" {
		if r.AnsweredAt == nil {
			return nil
		}
		if r.RateSnapshot == nil {
			if r.PricingIssue == "" {
				fields["pricing_issue"] = "这通呼叫缺少发起时的费率"
			}
			return nil
		}
		if !r.RateSnapshot.ValidSnapshot() {
			fields["pricing_issue"] = "通话费率快照无效，需核对计费段和金额"
			return nil
		}
		ms := r.EndedAt.Sub(*r.AnsweredAt).Milliseconds()
		if ms < 0 || ms > math.MaxUint32 {
			fields["pricing_issue"] = "应答和结束时间异常，需核对信令"
			return nil
		}
		// 接通与结束在同一毫秒时仍计首段。
		quote := r.RateSnapshot.Calculate(uint32(max(ms, 1)))
		charges = CallCharges{SaleSeconds: quote.Sale.Seconds, CostSeconds: quote.Cost.Seconds,
			Sale: quote.Sale.Amount, Cost: quote.Cost.Amount, Profit: quote.Profit}
	}
	fields["charge_sale_seconds"], fields["charge_cost_seconds"] = charges.SaleSeconds, charges.CostSeconds
	fields["charge_sale"], fields["charge_cost"], fields["charge_profit"] = charges.Sale, charges.Cost, charges.Profit
	fields["pricing_issue"] = ""
	return &charges
}
