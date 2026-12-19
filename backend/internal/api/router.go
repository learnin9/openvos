package api

import (
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"openvos/internal/account"
	"openvos/internal/auth"
	"openvos/internal/billing"
	"openvos/internal/config"
	"openvos/internal/opensips"
	"openvos/internal/telephony"
	"openvos/internal/webui"
)

type server struct {
	db               *gorm.DB
	log              *zap.Logger
	guard            *auth.Guard
	secure           bool
	opensipsDatabase string
	trunkOptions     *trunkOptionResults
}

func New(db *gorm.DB, log *zap.Logger, cfg config.Config) http.Handler {
	s := server{db: db, log: log, guard: auth.NewGuard(), secure: cfg.Admin.SecureCookie}
	return s.router(cfg)
}

func (s server) router(cfg config.Config) http.Handler {
	s.opensipsDatabase = cfg.Database.OpenSIPSName
	s.trunkOptions = &trunkOptionResults{samples: make(map[trunkOptionKey]trunkOptionSample)}
	r := gin.New()
	r.RemoteIPHeaders = []string{"X-Forwarded-For"}
	if err := r.SetTrustedProxies(cfg.Admin.TrustedProxies); err != nil {
		panic("管理端代理地址无效")
	}
	r.Use(func(c *gin.Context) {
		start := time.Now()
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Cache-Control", "no-store")
		c.Next()
		if c.Writer.Status() < 500 && (c.FullPath() == "/internal/trunks/source/:proto/:ip/:port" ||
			(c.FullPath() == "/api/calls" && c.Writer.Status() == http.StatusOK) ||
			strings.HasPrefix(c.FullPath(), "/internal/trunks/options/")) {
			return
		}
		s.log.Info("HTTP", zap.String("method", c.Request.Method), zap.String("route", c.FullPath()), zap.Int("status", c.Writer.Status()), zap.Duration("elapsed", time.Since(start)))
	}, gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, _ any) {
		s.log.Error("请求处理异常", zap.String("route", c.FullPath()))
		c.AbortWithStatus(500)
	}))
	// 仅供同机 OpenSIPS 在 Digest 通过后查询，不返回账户或凭据。
	r.GET("/internal/register/:domain/:number", func(c *gin.Context) {
		if !isDirectLoopback(c.Request) {
			c.Status(http.StatusForbidden)
			return
		}
		ok, err := opensips.RegistrationAllowed(s.db.WithContext(c.Request.Context()), c.Param("number"), c.Param("domain"))
		if err != nil {
			c.Status(503)
			return
		}
		if !ok {
			c.Status(403)
			return
		}
		c.String(200, "ok")
	})
	trunks := r.Group("/internal/trunks", func(c *gin.Context) {
		if !isDirectLoopback(c.Request) {
			c.AbortWithStatus(http.StatusForbidden)
		}
	})
	trunks.GET("/source/:proto/:ip/:port", s.carrierSource)
	trunks.GET("/probes", s.carrierProbes)
	trunks.GET("/inbound/:proto/:ip/:port/:did", s.inboundCall)
	trunks.POST("/inbound/:proto/:ip/:port/:did", s.inboundCall)
	trunks.POST("/outbound/phone/:domain/:number/:called", s.outboundPhoneCall)
	trunks.POST("/calls/:id/:event", s.callEvent)
	trunks.POST("/options/inbound/:proto/:ip/:port", s.inboundTrunkOption)
	trunks.POST("/options/outbound/:state", s.outboundTrunkOption)
	g := r.Group("/api", func(c *gin.Context) {
		if c.Request.Method != "GET" && c.GetHeader("X-OpenVOS") != "1" {
			c.AbortWithStatusJSON(403, gin.H{"error": "请求来源无效"})
		}
	})
	g.GET("/auth/captcha", s.limit(true), s.captcha)
	g.POST("/auth/login", s.limit(false), s.login)
	g.POST("/auth/logout", s.logout)
	g.GET("/auth/session", s.requireSession(true), s.sessionInfo)
	g.POST("/auth/password", s.requireSession(true), s.limit(false), s.changePassword)
	g.Use(s.requireSession(false))
	g.GET("/access", s.snapshot)
	g.GET("/extensions/online", s.onlineExtensions)
	g.GET("/trunks/options", s.trunkOptionStatus)
	g.POST("/accounts", s.create(func() creator { return &account.Account{} }))
	g.POST("/extensions", s.create(func() creator {
		return &telephony.ExtensionInput{OpenSIPSDatabase: s.opensipsDatabase}
	}))
	g.PUT("/extensions/:id", s.update(func() updater {
		return &telephony.ExtensionInput{OpenSIPSDatabase: s.opensipsDatabase}
	}))
	g.POST("/trunks", s.create(func() creator { return &telephony.Trunk{} }))
	g.PUT("/trunks/:id", s.update(func() updater { return &telephony.Trunk{} }))
	g.POST("/inbound", s.create(func() creator { return &telephony.InboundRoute{} }))
	g.PUT("/inbound/:id", s.update(func() updater { return &telephony.InboundRoute{} }))
	g.POST("/outbound", s.create(func() creator { return &telephony.OutboundRoute{} }))
	g.PUT("/outbound/:id", s.update(func() updater { return &telephony.OutboundRoute{} }))
	g.PATCH("/:resource/:id", s.switchState)
	g.POST("/preview", s.preview)
	g.POST("/rateGroups", s.create(func() creator { return &billing.RateGroup{} }))
	g.PUT("/rateGroups/:id", s.update(func() updater { return &billing.RateGroup{} }))
	g.POST("/rates", s.create(func() creator { return &billing.Rate{} }))
	g.PUT("/rates/:id", s.update(func() updater { return &billing.Rate{} }))
	g.PUT("/rate-bindings/:id", s.update(func() updater { return &billing.Binding{} }))
	g.POST("/quote", s.quote)
	g.GET("/calls", s.calls)
	g.GET("/recharges", s.recharges)
	g.POST("/recharges", s.recharge)

	r.NoRoute(func(c *gin.Context) {
		if webui.Files == nil || c.Request.Method != "GET" || strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.Status(404)
			return
		}
		http.FileServer(http.FS(webui.Files)).ServeHTTP(c.Writer, c.Request)
	})
	return http.NewCrossOriginProtection().Handler(r)
}
