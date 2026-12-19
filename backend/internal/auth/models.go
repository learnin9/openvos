package auth

type Admin struct {
	Username     string `gorm:"primaryKey;size:64"`
	PasswordHash []byte `gorm:"type:varbinary(60)"`
	MustChange   bool   `gorm:"not null;default:true"`
}

func (Admin) TableName() string { return "admin_users" }

type LoginIP struct {
	IP           string `gorm:"primaryKey;size:45"`
	Failures     int    `gorm:"type:tinyint unsigned;not null;default:0"`
	BlockedUntil int64  `gorm:"not null;default:0"`
}

func (LoginIP) TableName() string { return "admin_login_ips" }
