package telephony

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/account"
	"openvos/internal/billing"
	"openvos/internal/opensips"
)

type RemovalBlocker struct {
	Message    string `json:"message"`
	Resource   string `json:"resource,omitempty"`
	Count      int64  `json:"count,omitempty"`
	DeleteOnly bool   `json:"deleteOnly,omitempty"`
}

type RemovalCheck struct {
	Label       string           `json:"label"`
	Revision    string           `json:"revision"`
	Blockers    []RemovalBlocker `json:"blockers"`
	CanClose    bool             `json:"canClose,omitempty"`
	Closed      bool             `json:"closed,omitempty"`
	Balance     string           `json:"balance,omitempty"`
	Unavailable bool             `json:"unavailable,omitempty"`
}

func (p *RemovalCheck) block(message string) {
	p.Blockers = append(p.Blockers, RemovalBlocker{Message: message})
}

type reference struct {
	resource, label, table, where string
	args                          []any
}

// 停用的路由和待核对的映射仍占用唯一键，也必须先改绑或删除。
func (p *RemovalCheck) references(tx *gorm.DB, checks ...reference) error {
	for _, check := range checks {
		var count int64
		if err := tx.Table(check.table).Where(check.where, check.args...).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			p.Blockers = append(p.Blockers, RemovalBlocker{Message: check.label, Resource: check.resource, Count: count})
		}
	}
	return nil
}

func (p *RemovalCheck) inspectAccount(tx *gorm.DB, a *account.Account) error {
	p.Label = a.Code + " · " + a.Name
	p.Closed = a.Closed
	amount, _ := a.Balance.MarshalText()
	p.Balance = string(amount)
	if a.Closed {
		p.block("账户已注销，请先恢复到停用状态")
	}
	if a.Enabled {
		p.block("请先停用账户")
	}
	id := a.ID
	err := p.references(tx,
		reference{"extensions", "话机", "extensions", "account_id=?", []any{id}},
		reference{"trunks", "客户中继", "trunks", "account_id=?", []any{id}},
		reference{"inbound", "呼入路由", "inbound_routes", "account_id=?", []any{id}},
		reference{"outbound", "呼出路由", "outbound_routes", "account_id=?", []any{id}},
		reference{"mappings", "号码变换", "number_mappings",
			"account_id=? OR customer_id IN (SELECT id FROM trunks WHERE account_id=?) OR extension_id IN (SELECT id FROM extensions WHERE account_id=?)",
			[]any{id, id, id}},
	)
	if err != nil {
		return err
	}
	// 注销保留账户以及历史账务，迟到的挂断仍可按原账户扣费。
	p.CanClose = len(p.Blockers) == 0
	return nil
}

func (p *RemovalCheck) inspectBilling(tx *gorm.DB, a *account.Account) error {
	id := a.ID
	financial := len(p.Blockers)
	if a.Balance != 0 {
		p.block("账户余额为 " + p.Balance + " 元")
	}
	if a.MonthlyMinimumDue != nil {
		p.block("存在待结算的月最低消费")
	}
	if err := p.references(tx,
		reference{"", "充值流水", "recharges", "account_id=?", []any{id}},
		reference{"", "通话扣费流水", "call_debits", "account_id=?", []any{id}},
		reference{"", "月最低消费流水", "monthly_minimum_settlements", "account_id=?", []any{id}},
	); err != nil {
		return err
	}
	// 旧话单和部分呼入只保存编码。所有话单均阻止删除，包括未接通、未结算和已归档的记录。
	used, err := HasCallHistory(tx, "account_id=? OR account=?", id, a.Code)
	if err != nil {
		return err
	}
	if used {
		p.block("存在呼叫记录（含在途及归档话单）")
	}
	for i := financial; i < len(p.Blockers); i++ {
		p.Blockers[i].DeleteOnly = true
	}
	return nil
}

func (p *RemovalCheck) inspectDevice(tx *gorm.DB, m Monitor, key string) {
	n, err := m.DeviceCalls(tx.Statement.Context, key)
	if err != nil {
		p.Unavailable = true
		p.block("无法核实 OpenSIPS 通话状态，请检查管理接口后重试")
	} else if n > 0 {
		p.block(fmt.Sprintf("有 %d 路通话正在振铃或通话中", n))
	}
}

func (p *RemovalCheck) inspect(tx *gorm.DB, row any, database string, m Monitor) error {
	switch item := row.(type) {
	case *account.Account:
		return p.inspectAccount(tx, item)
	case *Extension:
		p.Label = item.Username + "@" + item.Domain
		if item.Enabled {
			p.block("请先停用话机")
		}
		exists, err := opensips.SubscriberExists(tx, database, item.Username, item.Domain)
		if err != nil {
			return err
		}
		if !exists {
			p.block(opensips.ErrSubscriberMismatch.Error())
		}
		err = opensips.CheckUnregistered(tx, database, item.Username, item.Domain)
		if errors.Is(err, opensips.ErrRegistered) {
			p.block(err.Error())
		} else if err != nil {
			return err
		}
		p.inspectDevice(tx, m, fmt.Sprintf("e%d", item.ID))
		return p.references(tx,
			reference{"inbound", "呼入路由", "inbound_routes", "extension_id=?", []any{item.ID}},
			reference{"mappings", "号码变换", "number_mappings", "extension_id=?", []any{item.ID}},
		)
	case *Trunk:
		p.Label = item.Code
		if item.AllowReceive || item.AllowSend {
			p.block("请先关闭中继接收和送话")
		}
		if item.AccessMode == "dynamic" {
			err := opensips.CheckUnregistered(tx, database, item.RegisterUser, item.RegisterDomain)
			if errors.Is(err, opensips.ErrRegistered) {
				p.block("动态中继仍有有效注册，请等待过期后重试")
			} else if err != nil {
				return err
			}
		}
		p.inspectDevice(tx, m, fmt.Sprintf("t%d", item.ID))
		return p.references(tx,
			reference{"inbound", "呼入路由", "inbound_routes", "source_trunk_id=? OR target_trunk_id=?", []any{item.ID, item.ID}},
			reference{"outbound", "呼出路由", "outbound_routes", "target_trunk_id=?", []any{item.ID}},
			reference{"mappings", "号码变换", "number_mappings", "customer_id=?", []any{item.ID}},
		)
	case *InboundRoute:
		p.Label = fmt.Sprintf("DID %s · 来源中继 #%d", item.DID, item.SourceTrunkID)
		if item.Enabled {
			p.block("请先停用呼入路由")
		}
	case *OutboundRoute:
		p.Label = fmt.Sprintf("前缀 %s · 优先级 %d · 账户 #%d", item.Prefix, item.Priority, item.AccountID)
		if item.Enabled {
			p.block("请先停用呼出路由，核对其他前缀和优先级的选路结果")
		}
	case *NumberMapping:
		p.Label = fmt.Sprintf("客户中继 #%d · %s → %s", item.CustomerID, item.Caller, item.Username)
		if item.Enabled {
			p.block("请先停用号码变换，核对送出号码及计费账户")
		}
	}
	return nil
}

// 仅允许显式列出的六种配置。预检和提交各自读取一致性快照，提交时先锁目标行。
func CheckRemoval(db *gorm.DB, resource string, id uint64, database string, monitor Monitor, action, revision string) (RemovalCheck, error) {
	check := RemovalCheck{Blockers: []RemovalBlocker{}}
	var row any
	switch resource {
	case "accounts":
		row = &account.Account{}
	case "extensions":
		row = &Extension{}
	case "trunks":
		row = &Trunk{}
	case "inbound":
		row = &InboundRoute{}
	case "outbound":
		row = &OutboundRoute{}
	case "mappings":
		row = &NumberMapping{}
	default:
		return check, gorm.ErrRecordNotFound
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		query := tx
		if action != "check" {
			query = tx.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := query.Take(row, id).Error; err != nil {
			return err
		}
		data, err := json.Marshal(row)
		if err != nil {
			return err
		}
		check.Revision = fmt.Sprintf("%x", sha256.Sum256(data))
		if err := check.inspect(tx, row, database, monitor); err != nil {
			return err
		}
		if a, ok := row.(*account.Account); ok && (action == "check" || action == "delete") {
			if err := check.inspectBilling(tx, a); err != nil {
				return err
			}
		}
		if action != "check" && revision != "" && revision != check.Revision {
			check.Blockers = nil
			check.block("记录已变更，请刷新后重新确认")
			return nil
		}
		switch action {
		case "check":
			return nil
		case "close", "restore":
			a, ok := row.(*account.Account)
			if !ok {
				return gorm.ErrRecordNotFound
			}
			if action == "close" && !check.CanClose {
				return nil
			}
			if action == "restore" && !a.Closed {
				check.Blockers = nil
				check.block("账户尚未注销")
				return nil
			}
			check.Blockers = nil
			if action == "close" {
				if err := billing.StopMonthlyMinimum(tx, id); err != nil {
					return err
				}
			}
			return tx.Table("accounts").Where("id=?", id).Updates(map[string]any{"closed": action == "close", "enabled": false}).Error
		case "delete":
			if len(check.Blockers) != 0 {
				return nil
			}
			if e, ok := row.(*Extension); ok {
				if err := opensips.RemoveSubscriber(tx, database, e.Username, e.Domain); err != nil {
					return err
				}
			}
			if t, ok := row.(*Trunk); ok && t.AccessMode == "dynamic" {
				if err := opensips.RemoveSubscriber(tx, database, t.RegisterUser, t.RegisterDomain); err != nil {
					return err
				}
			}
			result := tx.Delete(row)
			if result.Error == nil && result.RowsAffected != 1 {
				return gorm.ErrRecordNotFound
			}
			return result.Error
		default:
			return gorm.ErrRecordNotFound
		}
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: action == "check"})
	return check, err
}
