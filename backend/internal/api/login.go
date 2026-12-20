package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	captcha "github.com/mojocn/base64Captcha"
	"go.uber.org/zap"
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
			if c.FullPath() == "/api/auth/login" {
				s.log.Info("登录请求限流", zap.String("ip", ip))
			}
			c.AbortWithStatusJSON(429, gin.H{"error": "请求过于频繁，请稍后再试"})
			return
		}
		defer done()
		if c.FullPath() == "/api/auth/login" {
			s.auditRequest(c)
			if c.IsAborted() {
				return
			}
		}
		wait, err := auth.RetryAfter(s.db.WithContext(c.Request.Context()), ip)
		if err != nil {
			s.failure(c, err)
			c.Abort()
			return
		}
		if wait > 0 {
			if entry := auditEntry(c); entry != nil {
				entry.Detail = "IP 已封禁"
			}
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
	entry := auditEntry(c)
	if entry != nil {
		entry.Operator = auditText(body.Username, 64)
	}
	ip := c.ClientIP()
	if !s.guard.Consume(body.Challenge, ip, body.Answer) {
		if entry != nil {
			entry.Detail = "验证码错误或过期"
		}
		c.JSON(400, gin.H{"error": "验证码错误或已过期，请重新输入"})
		return
	}
	result, err := auth.Verify(s.db, ip, body.Username, body.Password)
	if err != nil {
		s.failure(c, err)
		return
	}
	if result.RetryAfter > 0 {
		if entry != nil {
			entry.Detail = "IP 已封禁"
		}
		s.guard.RevokeIP(ip)
		blocked(c, result.RetryAfter)
		return
	}
	if !result.Valid {
		if entry != nil {
			entry.Detail = "账号或密码错误"
		}
		c.JSON(401, gin.H{"error": "账号或密码错误"})
		return
	}
	s.issue(c, result.Session)
}

func (s server) changePassword(c *gin.Context) {
	var body struct {
		Password        string `json:"password"`
		CurrentPassword string `json:"currentPassword"`
	}
	if !decode(c, &body) {
		return
	}
	db := s.db.WithContext(c.Request.Context())
	var version auth.PasswordVersion
	var err error
	if c.GetBool("mustChange") {
		version, err = auth.ChangeInitial(db, body.Password)
	} else {
		if body.CurrentPassword == "" || body.CurrentPassword == body.Password {
			c.JSON(400, gin.H{"error": "请填写当前密码，新密码须与当前密码不同"})
			return
		}
		result, verifyErr := auth.Verify(s.db, c.ClientIP(), auth.Username, body.CurrentPassword)
		if verifyErr != nil {
			s.failure(c, verifyErr)
			return
		}
		if result.RetryAfter > 0 {
			s.guard.RevokeIP(c.ClientIP())
			blocked(c, result.RetryAfter)
			return
		}
		if !result.Valid {
			c.JSON(400, gin.H{"error": "当前密码错误"})
			return
		}
		if c.MustGet("passwordVersion") != result.Session.PasswordVersion {
			c.JSON(401, gin.H{"error": auth.ErrStale.Error()})
			return
		}
		version, err = auth.ChangePassword(db, result.Session.PasswordVersion, body.Password)
	}
	switch {
	case errors.Is(err, auth.ErrWeak):
		c.JSON(400, gin.H{"error": err.Error()})
	case errors.Is(err, auth.ErrChanged) || errors.Is(err, auth.ErrStale):
		c.JSON(401, gin.H{"error": err.Error()})
	case err != nil:
		s.failure(c, err)
	default:
		s.guard.RevokeInitial()
		s.issue(c, auth.SessionState{PasswordVersion: version})
	}
}

func (s server) requireSession(allowInitial bool) gin.HandlerFunc {
	return s.sessionRequired(allowInitial, false)
}

func (s server) sessionRequired(allowInitial, allowStatusWhenOffline bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, _ := c.Cookie(cookieName)
		state, ok := s.guard.Session(token, c.ClientIP())
		if !ok {
			c.AbortWithStatusJSON(401, gin.H{"error": "请重新登录"})
			return
		}
		version, err := auth.CurrentPasswordVersion(s.db.WithContext(c.Request.Context()))
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			if allowStatusWhenOffline && !state.MustChange {
				c.Set("databaseUnavailable", true)
				return
			}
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
		c.Set("passwordVersion", state.PasswordVersion)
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
