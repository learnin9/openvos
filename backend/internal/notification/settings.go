// Package notification 保存通知配置，并在话单结算后处理欠费通知。
package notification

import (
	"errors"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/validation"
)

type SMTPConfig struct {
	Host     string `json:"host" gorm:"size:253;not null"`
	Port     uint16 `json:"port" gorm:"not null"`
	Mode     string `json:"mode" gorm:"size:8;not null"`
	Username string `json:"username" gorm:"size:254;not null"`
	From     string `json:"from" gorm:"size:254;not null"`
}

type Settings struct {
	ID           uint8      `gorm:"primaryKey;autoIncrement:false"`
	SMTP         SMTPConfig `gorm:"embedded;embeddedPrefix:smtp_"`
	SMTPPassword []byte     `gorm:"type:blob"`
	WeComEnabled bool       `gorm:"column:wecom_enabled;not null"`
	WeComKey     []byte     `gorm:"column:wecom_key;type:blob"`
}

type Store struct {
	KeyFile string
}

type SMTPInput struct {
	SMTPConfig
	Password      string `json:"password"`
	ClearPassword bool   `json:"clearPassword"`
}

type WeComInput struct {
	Webhook string `json:"webhook"`
	Enabled bool   `json:"enabled"`
	Clear   bool   `json:"clear"`
}

var (
	hostName = regexp.MustCompile(`^[[:alnum:]]([a-zA-Z0-9.-]*[[:alnum:]])?$`)
	robotKey = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,128}$`)
)

func Register(db *gorm.DB) error {
	if err := db.AutoMigrate(&Settings{}, &DebtNotice{}); err != nil {
		return err
	}
	defaults := Settings{ID: 1, SMTP: SMTPConfig{Port: 587, Mode: "starttls"}}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&defaults).Error
}

func Read(db *gorm.DB) (Settings, error) {
	var saved Settings
	err := db.Take(&saved, 1).Error
	return saved, err
}

func (s Store) SaveSMTP(db *gorm.DB, input SMTPInput) error {
	input.Host = strings.ToLower(strings.TrimSpace(input.Host))
	input.Username = strings.TrimSpace(input.Username)
	input.From = strings.TrimSpace(input.From)
	if ip, err := netip.ParseAddr(input.Host); len(input.Host) > 253 ||
		(err != nil && !hostName.MatchString(input.Host)) || (err == nil && ip.Zone() != "") {
		return validation.Error("请输入有效的 SMTP 主机名或 IP")
	}
	if input.Port == 0 || (input.Mode != "tls" && input.Mode != "starttls") || !ValidEmail(input.From) {
		return validation.Error("请检查 SMTP 端口、加密方式和发件邮箱")
	}
	if len(input.Username) > 254 || len(input.Password) > 1024 || strings.ContainsAny(input.Username, "\x00\r\n") ||
		strings.ContainsAny(input.Password, "\x00\r\n") || (input.Password != "" && input.ClearPassword) {
		return validation.Error("SMTP 用户名或密码不符合要求")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		saved, err := Read(tx.Clauses(clause.Locking{Strength: "UPDATE"}))
		if err != nil {
			return err
		}
		password := saved.SMTPPassword
		switch {
		case input.ClearPassword:
			password = nil
		case input.Password != "":
			password, err = s.seal("smtp-password", input.Password)
			if err != nil {
				return err
			}
		case len(password) > 0 && (input.Host != saved.SMTP.Host || input.Port != saved.SMTP.Port || input.Username != saved.SMTP.Username):
			return validation.Error("更换 SMTP 主机、端口或账号时，请填写新密码或清除原密码")
		}
		if (input.Username == "") != (len(password) == 0) {
			return validation.Error("SMTP 账号和密码须一起配置，或同时留空")
		}
		return tx.Model(&saved).Updates(map[string]any{"smtp_host": input.Host, "smtp_port": input.Port,
			"smtp_mode": input.Mode, "smtp_username": input.Username, "smtp_from": input.From, "smtp_password": password}).Error
	})
}

func (s Store) SaveWeCom(db *gorm.DB, input WeComInput) error {
	key, err := parseWebhook(strings.TrimSpace(input.Webhook))
	if err != nil || (input.Clear && key != "") {
		return validation.Error("请填写有效的企业微信机器人 Webhook 地址")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		saved, err := Read(tx.Clauses(clause.Locking{Strength: "UPDATE"}))
		if err != nil {
			return err
		}
		credential := saved.WeComKey
		if input.Clear {
			credential = nil
		}
		if key != "" {
			credential, err = s.seal("wecom-key", key)
			if err != nil {
				return err
			}
		}
		if input.Enabled && len(credential) == 0 {
			return validation.Error("启用欠费通知前请配置机器人地址")
		}
		return tx.Model(&saved).Updates(map[string]any{"wecom_enabled": input.Enabled, "wecom_key": credential}).Error
	})
}

func ValidEmail(value string) bool {
	addr, err := mail.ParseAddress(value)
	return err == nil && addr.Address == value && len(value) <= 254
}

func parseWebhook(webhook string) (string, error) {
	if webhook == "" {
		return "", nil
	}
	uri, err := url.Parse(webhook)
	if err != nil || uri.Scheme != "https" || uri.Host != "qyapi.weixin.qq.com" || uri.EscapedPath() != "/cgi-bin/webhook/send" ||
		uri.User != nil || uri.Fragment != "" {
		return "", errors.New("无效的机器人地址")
	}
	params, err := url.ParseQuery(uri.RawQuery)
	if err != nil || len(params) != 1 || len(params["key"]) != 1 || !robotKey.MatchString(params.Get("key")) {
		return "", errors.New("无效的机器人密钥")
	}
	return params.Get("key"), nil
}
