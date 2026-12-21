// Package billing 管理呼出销售价和落地成本，两侧分别按整段取整。
package billing

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"openvos/internal/validation"
)

const (
	Sale = "sale"
	Cost = "cost"
)

type RateGroup struct {
	ID      uint64 `json:"id,string"`
	Name    string `json:"name" gorm:"size:64;not null;uniqueIndex:group_name,priority:2"`
	Kind    string `json:"kind" gorm:"size:8;not null;uniqueIndex:group_name,priority:1"`
	Enabled bool   `json:"enabled" gorm:"not null"`
}

func (g *RateGroup) validate() error {
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" || utf8.RuneCountInString(g.Name) > 64 || (g.Kind != Sale && g.Kind != Cost) {
		return validation.Error("请填写费率组名称并选择销售或成本类型")
	}
	return nil
}

func (g *RateGroup) Create(db *gorm.DB) error {
	if err := g.validate(); err != nil {
		return err
	}
	g.ID = 0
	return db.Create(g).Error
}

func (g *RateGroup) Update(db *gorm.DB, id uint64) error {
	if err := g.validate(); err != nil {
		return err
	}
	// 绑定后仍可改名和启停，不能互换销售价与成本价。
	return updated(db.Model(&RateGroup{}).Where("id=? AND kind=?", id, g.Kind).Select("Name", "Enabled").Updates(g))
}

func updated(tx *gorm.DB) error {
	if tx.Error == nil && tx.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return tx.Error
}

// Money 在库中用整数微元，接口用元的十进制字符串，避免浏览器浮点舍入。
type Money int64

var price = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6})?$`)

func (m *Money) UnmarshalText(b []byte) error {
	if !price.Match(b) {
		return validation.Error("每段费用应为非负金额，最多六位小数")
	}
	yuan, fraction, _ := strings.Cut(string(b), ".")
	micro, err := strconv.ParseInt(yuan+fraction+strings.Repeat("0", 6-len(fraction)), 10, 64)
	*m = Money(micro)
	return err
}

func (m Money) MarshalText() ([]byte, error) {
	sign := ""
	whole, fraction := m/1000000, m%1000000
	if m < 0 {
		sign = "-"
		whole, fraction = -whole, -fraction
	}
	s := fmt.Sprintf("%s%d.%06d", sign, whole, fraction)
	return []byte(strings.TrimRight(strings.TrimRight(s, "0"), ".")), nil
}

type Rate struct {
	ID           uint64 `json:"id,string"`
	GroupID      uint64 `json:"groupId,string" gorm:"not null;uniqueIndex:rate_prefix,priority:1"`
	CalledPrefix string `json:"calledPrefix" gorm:"size:64;not null;uniqueIndex:rate_prefix,priority:2"`
	CallerPrefix string `json:"callerPrefix" gorm:"size:64;not null;uniqueIndex:rate_prefix,priority:3"`
	FirstSeconds uint32 `json:"firstSeconds" gorm:"not null"`
	FirstPrice   *Money `json:"firstPrice" gorm:"not null"`
	NextSeconds  uint32 `json:"nextSeconds" gorm:"not null"`
	NextPrice    *Money `json:"nextPrice" gorm:"not null"`
	Enabled      bool   `json:"enabled" gorm:"not null"`
}

var digits = regexp.MustCompile(`^[0-9]{1,64}$`)

func (r *Rate) validate() error {
	if r.GroupID == 0 || (r.CalledPrefix != "" && !digits.MatchString(r.CalledPrefix)) || (r.CallerPrefix != "" && !digits.MatchString(r.CallerPrefix)) {
		return validation.Error("请选择费率组，号码前缀限 64 位数字，可留空")
	}
	return r.validateSegments()
}

func (r Rate) validateSegments() error {
	if r.FirstSeconds == 0 || r.NextSeconds == 0 || r.FirstPrice == nil || r.NextPrice == nil {
		return validation.Error("首段和续段秒数必须大于零，免费请明确填写 0 元")
	}
	if *r.FirstPrice < 0 || *r.NextPrice < 0 || *r.FirstPrice >= 1_000_000_000_000 || *r.NextPrice >= 1_000_000_000_000 {
		return validation.Error("每段费用应为非负金额且小于一百万元")
	}
	return nil
}

func (r *Rate) Create(db *gorm.DB) error {
	if err := r.validate(); err != nil {
		return err
	}
	var group RateGroup
	if err := db.Take(&group, r.GroupID).Error; err != nil {
		return err
	}
	r.ID = 0
	return db.Create(r).Error
}

func (r *Rate) Update(db *gorm.DB, id uint64) error {
	if err := r.validate(); err != nil {
		return err
	}
	return updated(db.Model(&Rate{}).Where("id=? AND group_id=?", id, r.GroupID).
		Select("CalledPrefix", "CallerPrefix", "FirstSeconds", "FirstPrice", "NextSeconds", "NextPrice", "Enabled").Updates(r))
}
