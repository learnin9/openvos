package telephony

import (
	"database/sql"
	"errors"
	"net/netip"
	"regexp"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/account"
	"openvos/internal/validation"
)

type Trunk struct {
	Plan             *DialPlan `json:"plan,omitempty" gorm:"type:text;serializer:json"`
	ID               uint64    `json:"id,string"`
	Code             string    `json:"code"`
	Kind             string    `json:"kind"`
	AccountID        *uint64   `json:"accountId,string"`
	CarrierAccountID *uint64   `json:"carrierAccountId,string" gorm:"->"`
	RateGroupID      *uint64   `json:"rateGroupId,string" gorm:"->"`
	SourceIP         string    `json:"sourceIp" gorm:"type:inet6"`
	SourcePort       uint16    `json:"sourcePort"`
	SourceProto      string    `json:"sourceProto"`
	GatewayIP        string    `json:"gatewayIp" gorm:"type:inet6"`
	GatewayPort      uint16    `json:"gatewayPort"`
	GatewayProto     string    `json:"gatewayProto"`
	MaxCalls         uint16    `json:"maxCalls" gorm:"not null;default:0"`
	AllowReceive     bool      `json:"allowReceive"`
	AllowSend        bool      `json:"allowSend"`
}

var trunkCode = regexp.MustCompile(`^[\p{Han}A-Za-z0-9_.-]{1,32}$`)

var ErrTrunkInUse = errors.New("此中继仍被路由引用，请先调整相关路由再修改角色或所属账户")

func endpoint(ip string, port uint16, proto string) bool {
	addr, err := netip.ParseAddr(ip)
	addr = addr.Unmap()
	return err == nil && addr.Zone() == "" && !addr.IsUnspecified() && !addr.IsMulticast() &&
		port > 0 && (proto == "udp" || proto == "tcp")
}

func (t *Trunk) validate() error {
	if !trunkCode.MatchString(t.Code) {
		return validation.Error("中继编码须为 1 至 32 个字符，仅支持汉字、英文字母、数字、点、横线或下划线")
	}
	if err := t.Plan.validate(t.Kind); err != nil {
		return err
	}
	customer := t.Kind == "customer" && t.AccountID != nil && *t.AccountID > 0
	carrier := t.Kind == "carrier" && t.AccountID == nil
	if !(customer || carrier) {
		return validation.Error("请检查中继角色，只有客户中继需要绑定账户")
	}
	if !endpoint(t.SourceIP, t.SourcePort, t.SourceProto) || !endpoint(t.GatewayIP, t.GatewayPort, t.GatewayProto) {
		return validation.Error("请检查来源和送话的 IP、端口、协议")
	}
	return nil
}

func (t *Trunk) Create(db *gorm.DB) error {
	if err := t.validate(); err != nil {
		return err
	}
	t.ID = 0
	return db.Transaction(func(tx *gorm.DB) error {
		if t.AccountID != nil {
			if err := account.LockAssignable(tx, *t.AccountID); err != nil {
				return err
			}
		}
		if err := tx.Create(t).Error; err != nil {
			return err
		}
		return checkTrunkCode(tx, t.Code, t.ID)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
}

var ErrHistoricalCode = errors.New("此编码已有其他中继的历史话单，请使用新的中继编码")

func checkTrunkCode(tx *gorm.DB, code string, id uint64) error {
	used, err := HasCallHistory(tx, "carrier=? AND (carrier_id IS NULL OR carrier_id<>?)", code, id)
	if err != nil {
		return err
	}
	if used {
		return ErrHistoricalCode
	}
	return nil
}

func (t *Trunk) Update(db *gorm.DB, id uint64) error {
	if err := t.validate(); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if t.AccountID != nil {
			if err := account.LockAssignable(tx, *t.AccountID); err != nil {
				return err
			}
		}
		var current Trunk
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&current, id).Error; err != nil {
			return err
		}
		if current.Kind != t.Kind || accountID(current.AccountID) != accountID(t.AccountID) {
			if err := reviewDeviceMappings(tx, "customer_id", id); err != nil {
				return err
			}
			var referenced bool
			err := tx.Raw(`SELECT EXISTS(SELECT 1 FROM inbound_routes WHERE source_trunk_id=? OR target_trunk_id=?
 UNION ALL SELECT 1 FROM outbound_routes WHERE target_trunk_id=?)`, id, id, id).Scan(&referenced).Error
			if err != nil {
				return err
			}
			if referenced {
				return ErrTrunkInUse
			}
			// 更换角色或归属时，不能沿用原合同的费率。
			if current.RateGroupID != nil || current.CarrierAccountID != nil {
				if err := tx.Table("trunks").Where("id=?", id).Updates(map[string]any{
					"rate_group_id": nil, "carrier_account_id": nil,
				}).Error; err != nil {
					return err
				}
			}
		} else if t.Plan == nil {
			t.Plan = current.Plan
		}

		changedCode := current.Code != t.Code
		if err := tx.Model(&current).Select("Plan", "Code", "Kind", "AccountID", "SourceIP", "SourcePort", "SourceProto",
			"GatewayIP", "GatewayPort", "GatewayProto", "MaxCalls", "AllowReceive", "AllowSend").Updates(t).Error; err != nil {
			return err
		}
		if changedCode {
			return checkTrunkCode(tx, t.Code, id)
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
}

func accountID(id *uint64) uint64 {
	if id == nil {
		return 0
	}
	return *id
}

// MariaDB INET6 会把 IPv4 返回为 ::ffff: 前缀的映射地址。
func (t *Trunk) AfterFind(_ *gorm.DB) error {
	for _, field := range []*string{&t.SourceIP, &t.GatewayIP} {
		addr, err := netip.ParseAddr(*field)
		if err != nil {
			return err
		}
		*field = addr.Unmap().String()
	}
	return nil
}
