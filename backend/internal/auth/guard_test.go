package auth

import (
	"testing"
	"time"
)

func TestConsecutiveFailures(t *testing.T) {
	now := time.Unix(1700000000, 0)
	var f LoginIP
	for range 4 {
		f.record(now, false)
	}
	f.record(now, true)
	if f.Failures != 0 {
		t.Fatal("成功后未清零")
	}
	for range 4 {
		f.record(now, false)
	}
	if f.remaining(now) != 0 {
		t.Fatal("提前封禁")
	}
	f.record(now, false)
	if f.remaining(now) != 86400 {
		t.Fatal("第五次失败应封禁一天")
	}
	f.record(now.Add(time.Hour), true)
	if f.remaining(now.Add(24*time.Hour-time.Second)) != 1 {
		t.Fatal("封禁期限变化")
	}
	f.record(now.Add(24*time.Hour), false)
	if f.Failures != 1 || f.BlockedUntil != 0 {
		t.Fatal("到期后未自动解除")
	}
}

func TestGuard(t *testing.T) {
	g := NewGuard()
	id, answer, err := g.NewChallenge("a")
	if err != nil || len(answer) != 5 || !g.Consume(id, "a", answer) || g.Consume(id, "a", answer) {
		t.Fatal("验证码必须只能使用一次")
	}
	id, answer, _ = g.NewChallenge("a")
	if g.Consume(id, "b", answer) {
		t.Fatal("验证码必须绑定 IP")
	}
	id, answer, _ = g.NewChallenge("a")
	if g.Consume(id, "a", "") || g.Consume(id, "a", answer) {
		t.Fatal("答错也必须消耗验证码")
	}
	token, _ := g.Issue("a", SessionState{MustChange: true})
	if _, ok := g.Session(token, "b"); ok {
		t.Fatal("会话必须绑定 IP")
	}
	g.RevokeIP("a")
	if _, ok := g.Session(token, "a"); ok {
		t.Fatal("封禁应撤销该 IP 的会话")
	}
}

func TestThrottle(t *testing.T) {
	g := NewGuard()
	for _, ip := range []string{"a", "b", "c", "d"} {
		done := g.Begin(ip, false)
		if done == nil || g.Begin(ip, false) != nil {
			t.Fatal("同一 IP 不允许并发校验")
		}
		defer done()
	}
	if g.Begin("e", false) != nil {
		t.Fatal("并发上限未生效")
	}
	g = NewGuard()
	for range maxLogins {
		g.Begin("a", false)()
	}
	if g.Begin("a", false) != nil {
		t.Fatal("登录频次未限制")
	}
	for range maxImages {
		g.Begin("a", true)()
	}
	if g.Begin("a", true) != nil {
		t.Fatal("验证码频次未限制")
	}
}
