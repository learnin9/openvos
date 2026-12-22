package telephony

import (
	"errors"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/validation"
)

// 入口按客户中继隔离。出口按计费账户和话机号码定位，避免跨租户匹配。
type NumberMapping struct {
	ID          uint64 `json:"id,string"`
	CustomerID  uint64 `json:"customerId,string" gorm:"not null;uniqueIndex:map_source"`
	Caller      string `json:"caller" gorm:"size:64;not null;uniqueIndex:map_source"`
	ExtensionID uint64 `json:"extensionId,string" gorm:"not null;uniqueIndex"`
	AccountID   uint64 `json:"accountId,string" gorm:"not null;uniqueIndex:map_destination"`
	Username    string `json:"username" gorm:"size:64;not null;uniqueIndex:map_destination"`
	Called      string `json:"called" gorm:"size:64;not null"`
	Note        string `json:"note" gorm:"size:255"`
	Enabled     bool   `json:"enabled" gorm:"not null"`
	NeedsReview bool   `json:"needsReview,omitempty" gorm:"not null;default:false"`
}

type mappedNumber struct {
	Extension
	MappingID uint64
	Called    string
}

// 未命中时原号透传。用左连接区分已命中但话机停用或归属不符的情况，此时拒绝呼叫。
func lookupMapping(query *gorm.DB) (*mappedNumber, error) {
	var m mappedNumber
	err := query.Table("number_mappings AS m").
		Select("m.id AS mapping_id, m.called, e.id, e.account_id, e.username, e.max_calls, e.plan").
		Joins("LEFT JOIN extensions e ON e.id=m.extension_id AND e.account_id=m.account_id AND e.username=m.username AND e.enabled=1").
		Where("m.enabled=1").Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if m.ID == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &m, nil
}

func (m *NumberMapping) Create(db *gorm.DB) error            { return m.save(db, 0) }
func (m *NumberMapping) Update(db *gorm.DB, id uint64) error { return m.save(db, id) }

func (m *NumberMapping) save(db *gorm.DB, id uint64) error {
	m.Note = strings.TrimSpace(m.Note)
	if !digits.MatchString(m.Caller) || !digits.MatchString(m.Called) || m.ExtensionID == 0 || m.CustomerID == 0 || utf8.RuneCountInString(m.Note) > 255 {
		return validation.Error("请选择客户中继和话机，填写 1 至 64 位数字号码，备注最多 255 字")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var trunk Trunk
		var e Extension
		lock := clause.Locking{Strength: "UPDATE"}
		if err := tx.Clauses(lock).Where("kind='customer'").Take(&trunk, m.CustomerID).Error; err != nil {
			return err
		}
		if err := tx.Clauses(lock).Take(&e, m.ExtensionID).Error; err != nil {
			return err
		}
		m.ID, m.AccountID, m.Username = id, e.AccountID, e.Username
		m.NeedsReview = false
		if id == 0 {
			return tx.Create(m).Error
		}
		var old NumberMapping
		if err := tx.Clauses(lock).Take(&old, id).Error; err != nil {
			return err
		}
		return tx.Model(&old).Select("*").Updates(m).Error
	})
}

// 调用方已锁定设备。与启用操作串行，防止改号或转户时旧映射同时生效。
func reviewDeviceMappings(db *gorm.DB, column string, id uint64) error {
	var rows []NumberMapping
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Select("enabled").Where(column+"=?", id).Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if row.Enabled {
			return validation.Error("此设备有生效的号码变换，请先停用映射再修改号码、角色或归属")
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return db.Model(&NumberMapping{}).Where(column+"=?", id).Update("needs_review", true).Error
}

var ErrMappingNeedsReview = errors.New("关联设备已变更，请先编辑号码变换并核对中继、话机和计费账户")

func EnableMapping(db *gorm.DB, id uint64) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var m NumberMapping
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&m, id).Error; err != nil {
			return err
		}
		if m.NeedsReview {
			return ErrMappingNeedsReview
		}
		return tx.Model(&m).Update("enabled", true).Error
	})
}
