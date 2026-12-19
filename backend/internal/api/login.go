package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	captcha "github.com/mojocn/base64Captcha"
	"gorm.io/gorm"

	"openvos/internal/auth"
)

const cookieName = "openvos_session"

func blocked(c *gin.Context, seconds int64) {
	c.Header("Retry-After", strconv.FormatInt(seconds, 10))
	c.AbortWithStatusJSON(429, gin.H{"error": "连续 5 次登录失败，当前 IP 已封禁 24 小时", "retryAfter": seconds})
}

func (s server) limit(image bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		done := s.guard.Begin(ip, image)
		if done == nil {
			c.AbortWithStatusJSON(429, gin.H{"error": "请求过于频繁，请稍后再试"})
			return
		}
		defer done()
		wait, err := auth.RetryAfter(s.db.WithContext(c.Request.Context()), ip)
		if err != nil {
			s.failure(c, err)
			c.Abort()
			return
		}
		if wait > 0 {
			blocked(c, wait)
			return
		}
		c.Next()
	}
}

func (s server) captcha(c *gin.Context) {
	id, answer, err := s.guard.NewChallenge(c.ClientIP())
	if err != nil {
		c.JSON(503, gin.H{"error": "生成验证码失败"})
		return
	}
	item, err := captcha.NewDriverDigit(64, 200, 5, 0.5, 65).DrawCaptcha(answer)
	if err != nil {
		c.JSON(503, gin.H{"error": "生成验证码失败"})
		return
	}
	c.JSON(200, gin.H{"id": id, "image": item.EncodeB64string()})
}

func (s server) login(c *gin.Context) {
	var body struct {
		Username  string `json:"username"`
		Password  string `json:"password"`
		Challenge string `json:"challenge"`
		Answer    string `json:"answer"`
	}
	if !decode(c, &body) {
		return
	}
	ip := c.ClientIP()
	if !s.guard.Consume(body.Challenge, ip, body.Answer) {
		c.JSON(400, gin.H{"error": "验证码错误或已过期，请重新输入"})
		return
	}
	result, err := auth.Verify(s.db, ip, body.Username, body.Password)
	if err != nil {
		s.failure(c, err)
		return
	}
	if result.RetryAfter > 0 {
		s.guard.RevokeIP(ip)
		blocked(c, result.RetryAfter)
		return
	}
	if !result.Valid {
		c.JSON(401, gin.H{"error": "账号或密码错误"})
		return
	}
	s.issue(c, result.Session)
}

func (s server) changePassword(c *gin.Context) {
	if !c.GetBool("mustChange") {
		c.JSON(403, gin.H{"error": "仅首次登录可使用此接口"})
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !decode(c, &body) {
		return
	}
	version, err := auth.ChangeInitial(s.db.WithContext(c.Request.Context()), body.Password)
	switch {
	case errors.Is(err, auth.ErrWeak):
		c.JSON(400, gin.H{"error": err.Error()})
	case errors.Is(err, auth.ErrChanged):
		c.JSON(401, gin.H{"error": err.Error()})
	case err != nil:
		s.failure(c, err)
	default:
		s.guard.RevokeInitial()
		s.issue(c, auth.SessionState{PasswordVersion: version})
	}
}

func (s server) requireSession(allowInitial bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, _ := c.Cookie(cookieName)
		state, ok := s.guard.Session(token, c.ClientIP())
		if !ok {
			c.AbortWithStatusJSON(401, gin.H{"error": "请重新登录"})
			return
		}
		version, err := auth.CurrentPasswordVersion(s.db.WithContext(c.Request.Context()))
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			s.failure(c, err)
			c.Abort()
			return
		}
		if err != nil || version != state.PasswordVersion {
			s.guard.Logout(token)
			s.cookie(c, "", -time.Second)
			c.AbortWithStatusJSON(401, gin.H{"error": "请重新登录"})
			return
		}
		if state.MustChange && !allowInitial {
			c.AbortWithStatusJSON(403, gin.H{"error": "首次登录必须先修改密码"})
			return
		}
		c.Set("mustChange", state.MustChange)
	}
}

func (s server) sessionInfo(c *gin.Context) {
	c.JSON(200, gin.H{"username": auth.Username, "mustChange": c.GetBool("mustChange")})
}

func (s server) cookie(c *gin.Context, value string, ttl time.Duration) {
	http.SetCookie(c.Writer, &http.Cookie{Name: cookieName, Value: value, Path: "/api", MaxAge: int(ttl / time.Second), HttpOnly: true, Secure: s.secure || c.Request.TLS != nil, SameSite: http.SameSiteStrictMode})
}

func (s server) issue(c *gin.Context, state auth.SessionState) {
	old, _ := c.Cookie(cookieName)
	s.guard.Logout(old)
	token, ttl := s.guard.Issue(c.ClientIP(), state)
	if token == "" {
		c.JSON(503, gin.H{"error": "会话数量已达上限"})
		return
	}
	s.cookie(c, token, ttl)
	c.Set("mustChange", state.MustChange)
	s.sessionInfo(c)
}

func (s server) logout(c *gin.Context) {
	token, _ := c.Cookie(cookieName)
	s.guard.Logout(token)
	s.cookie(c, "", -time.Second)
	c.Status(204)
}
