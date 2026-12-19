package auth

import (
	"time"

	"gorm.io/gorm"
)

func (f LoginIP) remaining(now time.Time) int64 {
	return max(0, f.BlockedUntil-now.Unix())
}

func (f *LoginIP) record(now time.Time, valid bool) {
	if f.remaining(now) > 0 {
		return
	}
	if valid || f.BlockedUntil != 0 {
		f.Failures = 0
		f.BlockedUntil = 0
	}
	if valid {
		return
	}
	f.Failures++
	if f.Failures >= 5 {
		f.BlockedUntil = now.Add(24 * time.Hour).Unix()
	}
}

func RetryAfter(db *gorm.DB, ip string) (int64, error) {
	var state LoginIP
	err := db.Raw("SELECT blocked_until FROM admin_login_ips WHERE ip=?", ip).Scan(&state).Error
	return state.remaining(time.Now()), err
}
