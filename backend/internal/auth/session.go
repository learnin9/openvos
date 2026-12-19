package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"time"

	"gorm.io/gorm"
)

type PasswordVersion [sha256.Size]byte

type SessionState struct {
	MustChange      bool
	PasswordVersion PasswordVersion
}

// 用已存密码哈希的指纹识别改密，命令行重置后运行中的服务也能识别过期会话。
func CurrentPasswordVersion(db *gorm.DB) (PasswordVersion, error) {
	admin, err := readAdmin(db.Select("password_hash"))
	return sha256.Sum256(admin.PasswordHash), err
}

func (g *Guard) Issue(ip string, state SessionState) (string, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	g.sweep(now)
	if len(g.sessions) >= capacity {
		return "", 0
	}
	token := rand.Text()
	ttl := 8 * time.Hour
	if state.MustChange {
		ttl = 10 * time.Minute
	}
	g.sessions[sha256.Sum256([]byte(token))] = session{ip: ip, state: state, until: now.Add(ttl)}
	return token, ttl
}

func (g *Guard) Session(token, ip string) (SessionState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, ok := g.sessions[sha256.Sum256([]byte(token))]
	return s.state, ok && s.ip == ip && time.Now().Before(s.until)
}

func (g *Guard) Logout(token string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.sessions, sha256.Sum256([]byte(token)))
}

func (g *Guard) RevokeIP(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, s := range g.sessions {
		if s.ip == ip {
			delete(g.sessions, k)
		}
	}
}

func (g *Guard) RevokeInitial() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, s := range g.sessions {
		if s.state.MustChange {
			delete(g.sessions, k)
		}
	}
}
