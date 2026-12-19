package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const (
	Username = "admin"
	cost     = 12
)

func readAdmin(db *gorm.DB) (Admin, error) {
	var a Admin
	err := db.Where("username = ?", Username).Take(&a).Error
	return a, err
}

// 仅在首次部署时生成随机盐，重启不能恢复已更改的密码。
func Initialize(db *gorm.DB) error {
	a, err := readAdmin(db)
	if err == nil && len(a.PasswordHash) > 0 {
		_, err := bcrypt.Cost(a.PasswordHash)
		return err
	}
	missing := errors.Is(err, gorm.ErrRecordNotFound)
	if err != nil && !missing {
		return err
	}
	if !missing && !a.MustChange {
		return errors.New("管理员密码哈希为空")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("openvos"), cost)
	if err != nil {
		return err
	}
	if missing {
		return db.Create(&Admin{Username: Username, PasswordHash: hash, MustChange: true}).Error
	}
	return db.Model(&a).Where("must_change=1 AND password_hash IS NULL").Update("password_hash", hash).Error
}

func validPassword(password []byte) bool {
	return len(password) <= 72 && utf8.RuneCount(bytes.TrimSpace(password)) >= 8
}

var (
	ErrWeak    = errors.New("新密码至少 8 个字符，最多 72 字节")
	ErrChanged = errors.New("初始密码已更改，请重新登录")
	ErrStale   = errors.New("管理员密码已更改，请重新登录")
)

func ChangePassword(db *gorm.DB, expected PasswordVersion, password string) (PasswordVersion, error) {
	admin, err := readAdmin(db)
	if err != nil {
		return PasswordVersion{}, err
	}
	if admin.MustChange || sha256.Sum256(admin.PasswordHash) != expected {
		return PasswordVersion{}, ErrStale
	}
	version, err := setPassword(db.Where("password_hash = ? AND must_change = ?", admin.PasswordHash, false), []byte(password))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return version, ErrStale
	}
	return version, err
}

func ChangeInitial(db *gorm.DB, password string) (PasswordVersion, error) {
	version, err := setPassword(db.Where("must_change = ?", true), []byte(password))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return version, ErrChanged
	}
	return version, err
}

func ResetPassword(db *gorm.DB, password []byte) error {
	_, err := setPassword(db, password)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errors.New("未找到 admin 账号，请先启动 OpenVOS 完成初始化")
	}
	return err
}

func setPassword(db *gorm.DB, password []byte) (PasswordVersion, error) {
	if !validPassword(password) {
		return PasswordVersion{}, ErrWeak
	}
	hash, err := bcrypt.GenerateFromPassword(password, cost)
	if err != nil {
		return PasswordVersion{}, err
	}
	result := db.Model(&Admin{}).Where("username = ?", Username).
		Updates(map[string]any{"password_hash": hash, "must_change": false})
	if result.Error != nil {
		return PasswordVersion{}, result.Error
	}
	if result.RowsAffected != 1 {
		return PasswordVersion{}, gorm.ErrRecordNotFound
	}
	return sha256.Sum256(hash), nil
}

type Result struct {
	Valid      bool
	Session    SessionState
	RetryAfter int64
}

// 登录一旦开始验证，即使客户端断开连接也要完成计数。限制数据库等待时间。
func Verify(db *gorm.DB, ip, user, password string) (Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var result Result
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 同一 IP 的并发请求串行更新，封禁期间的请求不会延长截止时间。
		if err := tx.Exec("INSERT INTO admin_login_ips (ip) VALUES (?) ON DUPLICATE KEY UPDATE ip=VALUES(ip)", ip).Error; err != nil {
			return err
		}
		var state LoginIP
		if err := tx.Raw("SELECT failures,blocked_until FROM admin_login_ips WHERE ip=? FOR UPDATE", ip).Scan(&state).Error; err != nil {
			return err
		}
		if wait := state.remaining(time.Now()); wait > 0 {
			result.RetryAfter = wait
			return nil
		}
		a, err := readAdmin(tx)
		if err != nil {
			return err
		}
		// 未知用户名也执行一次同成本比较，避免根据耗时区分账号。
		err = bcrypt.CompareHashAndPassword(a.PasswordHash, []byte(password))
		if err != nil && !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return err
		}
		result.Valid = err == nil && user == Username && len(password) <= 72
		if result.Valid {
			result.Session = SessionState{MustChange: a.MustChange, PasswordVersion: sha256.Sum256(a.PasswordHash)}
		}
		now := time.Now()
		state.record(now, result.Valid)
		result.RetryAfter = state.remaining(now)
		return tx.Exec("UPDATE admin_login_ips SET failures=?,blocked_until=? WHERE ip=?", state.Failures, state.BlockedUntil, ip).Error
	})
	return result, err
}
