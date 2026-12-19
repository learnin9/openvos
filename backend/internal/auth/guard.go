package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"math/big"
	"sync"
	"time"
)

const (
	maxParallel = 4
	maxLogins   = 10
	maxImages   = 20
	capacity    = 4096
)

type window struct {
	logins, images []time.Time
	busy           bool
}
type challenge struct {
	ip, answer string
	until      time.Time
}
type session struct {
	ip    string
	state SessionState
	until time.Time
}

// 单节点短期状态。重启后会话和验证码失效，失败次数及封禁由数据库维护。
type Guard struct {
	mu         sync.Mutex
	clients    map[string]*window
	challenges map[string]challenge
	sessions   map[[32]byte]session
	sweepAt    time.Time
	active     int
}

func NewGuard() *Guard {
	return &Guard{clients: make(map[string]*window), challenges: make(map[string]challenge), sessions: make(map[[32]byte]session)}
}

func recent(list []time.Time, now time.Time) []time.Time {
	for len(list) > 0 && now.Sub(list[0]) >= time.Minute {
		list = list[1:]
	}
	return list
}

func (g *Guard) sweep(now time.Time) {
	if now.Before(g.sweepAt) {
		return
	}
	g.sweepAt = now.Add(time.Minute)
	for k, w := range g.clients {
		if !w.busy && len(recent(w.logins, now)) == 0 && len(recent(w.images, now)) == 0 {
			delete(g.clients, k)
		}
	}
	for k, c := range g.challenges {
		if !now.Before(c.until) {
			delete(g.challenges, k)
		}
	}
	for k, s := range g.sessions {
		if !now.Before(s.until) {
			delete(g.sessions, k)
		}
	}
}

// Begin 在解析凭据和计算哈希前限流，拒绝请求时返回 nil，不排队等待。
func (g *Guard) Begin(ip string, image bool) func() {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	g.sweep(now)
	if g.active >= maxParallel {
		return nil
	}
	w := g.clients[ip]
	if w == nil {
		if len(g.clients) >= capacity {
			return nil
		}
		w = &window{}
		g.clients[ip] = w
	}
	if image {
		w.images = recent(w.images, now)
		if len(w.images) >= maxImages || len(g.challenges) >= capacity {
			return nil
		}
		w.images = append(w.images, now)
	} else {
		w.logins = recent(w.logins, now)
		if w.busy || len(w.logins) >= maxLogins {
			return nil
		}
		w.logins = append(w.logins, now)
		w.busy = true
	}
	g.active++
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.active--
		if !image {
			w.busy = false
		}
	}
}

func (g *Guard) NewChallenge(ip string) (string, string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(90000))
	if err != nil {
		return "", "", err
	}
	answer := n.Add(n, big.NewInt(10000)).String()
	id := rand.Text()
	g.mu.Lock()
	g.challenges[id] = challenge{ip, answer, time.Now().Add(2 * time.Minute)}
	g.mu.Unlock()
	return id, answer, nil
}

func (g *Guard) Consume(id, ip, answer string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.challenges[id]
	delete(g.challenges, id)
	return ok && c.ip == ip && time.Now().Before(c.until) && subtle.ConstantTimeCompare([]byte(answer), []byte(c.answer)) == 1
}
