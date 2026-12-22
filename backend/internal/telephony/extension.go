package telephony

import (
	"regexp"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/account"
	"openvos/internal/opensips"
	"openvos/internal/validation"
)

var digits = regexp.MustCompile(`^[0-9]{1,64}$`)
var domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

type Extension struct {
	Plan      *DialPlan `json:"plan,omitempty" gorm:"type:text;serializer:json"`
	ID        uint64    `json:"id,string"`
	AccountID uint64    `json:"accountId,string"`
	Username  string    `json:"username"`
	Domain    string    `json:"domain"`
	MaxCalls  uint16    `json:"maxCalls" gorm:"not null;default:0"`
	Enabled   bool      `json:"enabled"`
	Online    bool      `json:"online" gorm:"->;-:migration"`
}

type ExtensionInput struct {
	Extension
	Password         string `json:"password"`
	OpenSIPSDatabase string `json:"-"`
}

func (e *ExtensionInput) validate() error {
	if err := e.Plan.validate("phone"); err != nil {
		return err
	}
	e.Domain = strings.ToLower(strings.TrimSpace(e.Domain))
	if !digits.MatchString(e.Username) || len(e.Domain) > 64 || !domainPattern.MatchString(e.Domain) || e.AccountID == 0 {
		return validation.Error("请检查话机号码、域名及所属账户")
	}
	if e.Password != "" && (len(strings.TrimSpace(e.Password)) < 12 || len(e.Password) > 128) {
		return validation.Error("话机密码长度应为 12 至 128 字节")
	}
	return nil
}

func (e *ExtensionInput) Create(db *gorm.DB) error {
	if err := e.validate(); err != nil {
		return err
	}
	if e.Password == "" {
		return validation.Error("请填写话机注册密码")
	}
	e.ID = 0
	return db.Transaction(func(tx *gorm.DB) error {
		if err := account.LockAssignable(tx, e.AccountID); err != nil {
			return err
		}
		if err := tx.Create(&e.Extension).Error; err != nil {
			return err
		}
		if err := opensips.CheckUnregistered(tx, e.OpenSIPSDatabase, e.Username, e.Domain); err != nil {
			return err
		}
		return opensips.AddSubscriber(tx, e.OpenSIPSDatabase, e.Username, e.Domain, e.Password)
	})
}

const registeredExtension = `EXISTS(SELECT 1 FROM ? AS l
 WHERE l.username=e.username AND l.domain=e.domain AND l.expires>UNIX_TIMESTAMP())`

func Extensions(db *gorm.DB, opensipsDatabase string, rows *[]Extension) error {
	table := clause.Table{Name: opensipsDatabase + ".location"}
	return db.Raw("SELECT e.*, "+registeredExtension+" AS online FROM extensions e ORDER BY e.id DESC", table).Scan(rows).Error
}

func OnlineExtensionIDs(db *gorm.DB, opensipsDatabase string) ([]string, error) {
	table := clause.Table{Name: opensipsDatabase + ".location"}
	ids := []string{}
	err := db.Raw("SELECT e.id FROM extensions e WHERE "+registeredExtension, table).Scan(&ids).Error
	return ids, err
}
