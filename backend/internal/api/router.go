package api

import (
	"context"
	"io"
	"io/fs"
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
	"openvos/internal/notification"
	"openvos/internal/opensips"
	"openvos/internal/serviceconfig"
	"openvos/internal/systemstats"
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
	exports          *callExports
	reportSlots      chan struct{}
	monitor          telephony.Monitor
	notifications    notification.Store
	terminal         *signalTerminal
	systemStats      *systemstats.Monitor
}

func New(ctx context.Context, db *gorm.DB, log *zap.Logger, cfg config.Config) (http.Handler, func()) {
	ctx, cancel := context.WithCancel(ctx)
	s := server{db: db, log: log, guard: auth.NewGuard(), secure: cfg.Admin.SecureCookie, exports: newCallExports(ctx, db, log)}
	s.terminal = &signalTerminal{parent: ctx}
	s.systemStats = systemstats.Start(ctx)
	noticesDone := make(chan struct{})
	go func() {
		defer close(noticesDone)
		notification.Store{KeyFile: cfg.NotificationKeyFile}.RunDebtNotices(ctx, db, log)
	}()
	return s.router(cfg), func() { cancel(); <-s.exports.done; <-noticesDone }
}

func (s server) router(cfg config.Config) http.Handler {
	if s.terminal == nil {
		s.terminal = &signalTerminal{parent: context.Background()}
	}
	s.opensipsDatabase = cfg.Database.OpenSIPSName
	s.monitor = telephony.Monitor{OpenSIPSSocket: cfg.Monitor.OpenSIPSSocket, RTPengineNG: cfg.Monitor.RTPengineNG}
	s.notifications = notification.Store{KeyFile: cfg.NotificationKeyFile}
	s.trunkOptions = &trunkOptionResults{samples: make(map[trunkOptionKey]trunkOptionSample)}
	s.reportSlots = make(chan struct{}, 2)
	r := gin.New()
	ipHeader := cfg.Admin.ProxyIPHeader
	if ipHeader == "" {
		ipHeader = "X-Forwarded-For"
	}
	r.RemoteIPHeaders = []string{ipHeader}
	if err := r.SetTrustedProxies(cfg.Admin.TrustedProxies); err != nil {
		panic("管理端代理地址无效")
	}
	r.Use(func(c *gin.Context) {
		start := time.Now()
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Cache-Control", "no-store")
		c.Next()
		s.auditResult(c)
		if c.Writer.Status() < 500 && (c.FullPath() == "/internal/trunks/source/:proto/:ip/:port" ||
			(c.FullPath() == "/api/calls/exports" && c.Request.Method == "GET" && c.Writer.Status() == http.StatusOK) ||
			((c.FullPath() == "/api/calls" || c.FullPath() == "/api/calls/live" || c.FullPath() == "/api/system/status" ||
				strings.HasPrefix(c.FullPath(), "/api/dashboard")) && c.Writer.Status() == http.StatusOK) ||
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
	trunks.GET("/register/:proto/:ip/:port/:domain/:number", s.registerEndpoint)
	trunks.GET("/probes", s.carrierProbes)
	trunks.GET("/inbound/:proto/:ip/:port/:did", s.inboundCall)
	trunks.POST("/inbound/:proto/:ip/:port/:did", s.inboundCall)
	trunks.POST("/outbound/phone/:domain/:number/:called", s.outboundCall)
	trunks.POST("/outbound/customer/:proto/:ip/:port/:called", s.outboundCall)
	trunks.POST("/rejected/:kind/:proto/:ip/:port", s.earlyRejections())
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
	g.POST("/auth/password", s.requireSession(true), s.limit(false), s.auditRequest, s.changePassword)
	g.GET("/system/status", s.sessionRequired(false, true), s.serviceStatus)
	g.Use(s.requireSession(false), s.auditRequest)
	g.GET("/access", s.snapshot)
	g.GET("/system/logs", s.listAudit)
	g.GET("/system/log-settings", s.logSettings)
	g.PUT("/system/log-settings", s.saveLogSettings)
	g.GET("/system/sngrep", s.terminal.status)
	g.PUT("/system/sngrep", s.terminal.toggle)
	g.GET("/system/sngrep/:kind/:id", s.signalStream)
	sipConfig := serviceConfigAPI{label: "OpenSIPS", setting: "[opensips_config]", log: s.log}
	if cfg.OpenSIPSConfig.Enabled {
		sipConfig.editor, sipConfig.err = serviceconfig.NewOpenSIPS(s.monitor.OpenSIPSReady)
	}
	sipConfig.routes(g, "/system/opensips-config")
	sipConfig.memoryRoutes(g)
	mediaConfig := serviceConfigAPI{label: "RTPengine", setting: "[rtpengine_config]", log: s.log}
	if cfg.RTPengineConfig.Enabled {
		mediaConfig.editor, mediaConfig.err = serviceconfig.NewRTPengine(s.monitor.MediaReady, cfg.Monitor.RTPengineNG)
	}
	mediaConfig.routes(g, "/system/rtpengine-config")
	g.GET("/system/notifications", s.notificationSettings)
	g.PUT("/system/smtp", s.saveSMTP)
	g.POST("/system/smtp/test", s.limit(false), s.testSMTP)
	g.PUT("/system/wecom", s.saveWeCom)
	g.GET("/calls/live", s.liveCalls)
	g.GET("/dashboard", s.dashboard)
	g.GET("/dashboard/live", s.dashboardLive)
	g.GET("/dashboard/access", s.dashboardAccess)
	g.GET("/dashboard/alerts", s.dashboardAlerts)
	g.GET("/dashboard/system", s.dashboardSystem)
	g.GET("/reports/calls", s.callStatistics)
	g.GET("/reports/calls/records", s.reportRecords)
	g.GET("/reports/status", s.reportStatus)
	g.POST("/reports/rebuild", s.rebuildReports)
	g.GET("/extensions/online", s.onlineExtensions)
	g.GET("/trunks/options", s.trunkOptionStatus)
	g.POST("/accounts", s.create(func() creator { return &account.Account{} }))
	g.PUT("/accounts/:id", s.update(func() updater { return &account.Profile{} }))
	g.PUT("/accounts/:id/credit-limit", s.update(func() updater { return &account.CreditLimitInput{} }))
	g.GET("/accounts/:id/monthly-minimum", s.monthlyMinimum)
	g.PUT("/accounts/:id/monthly-minimum", s.update(func() updater { return &billing.MonthlyMinimumInput{} }))
	g.PUT("/accounts/:id/closed", s.accountClosure)
	g.GET("/:resource/:id/delete-check", s.removal("check"))
	g.DELETE("/:resource/:id", s.removal("delete"))
	g.POST("/extensions", s.create(func() creator {
		return &telephony.ExtensionInput{OpenSIPSDatabase: s.opensipsDatabase}
	}))
	g.PUT("/extensions/:id", s.update(func() updater {
		return &telephony.ExtensionInput{OpenSIPSDatabase: s.opensipsDatabase}
	}))
	g.POST("/trunks", s.create(func() creator { return &telephony.TrunkInput{OpenSIPSDatabase: s.opensipsDatabase} }))
	g.PUT("/trunks/:id", s.update(func() updater { return &telephony.TrunkInput{OpenSIPSDatabase: s.opensipsDatabase} }))
	g.PUT("/trunks/:id/carrier-account", s.update(func() updater { return &telephony.CarrierBinding{} }))
	g.POST("/carrierAccounts", s.create(func() creator { return &billing.CarrierAccount{} }))
	g.PUT("/carrierAccounts/:id", s.update(func() updater { return &billing.CarrierUpdate{} }))
	g.PUT("/carrierAccounts/:id/credit-limit", s.update(func() updater { return &billing.CreditLimitInput{} }))
	g.POST("/inbound", s.create(func() creator { return &telephony.InboundRoute{} }))
	g.PUT("/inbound/:id", s.update(func() updater { return &telephony.InboundRoute{} }))
	g.POST("/outbound", s.create(func() creator { return &telephony.OutboundRoute{} }))
	g.PUT("/outbound/:id", s.update(func() updater { return &telephony.OutboundRoute{} }))
	g.PATCH("/:resource/:id", s.switchState)
	g.POST("/preview", s.preview)
	g.POST("/preview/dial", s.previewDial)
	g.POST("/mappings", s.create(func() creator { return &telephony.NumberMapping{} }))
	g.PUT("/mappings/:id", s.update(func() updater { return &telephony.NumberMapping{} }))
	g.POST("/rateGroups", s.create(func() creator { return &billing.RateGroup{} }))
	g.PUT("/rateGroups/:id", s.update(func() updater { return &billing.RateGroup{} }))
	g.POST("/rates", s.create(func() creator { return &billing.Rate{} }))
	g.PUT("/rates/:id", s.update(func() updater { return &billing.Rate{} }))
	g.PUT("/rate-bindings/:id", s.update(func() updater { return &billing.Binding{} }))
	g.POST("/quote", s.quote)
	g.GET("/calls", s.calls)
	g.GET("/calls/:id/analysis", s.callAnalysis)
	g.POST("/calls/exports", s.createCallExport)
	g.GET("/calls/exports", s.listCallExports)
	g.GET("/calls/exports/:id/download", s.downloadCallExport)
	g.GET("/recharges", s.recharges)
	g.POST("/recharges", s.recharge)

	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		if webui.Files == nil || c.Request.Method != "GET" || strings.HasPrefix(path, "/api/") {
			c.Status(404)
			return
		}
		// 只缓存随构建生成、文件名带内容指纹的字体。页面、接口和不存在的文件仍禁止缓存。
		if strings.HasPrefix(path, "/_next/static/media/") && strings.HasSuffix(path, ".woff2") {
			if info, err := fs.Stat(webui.Files, path[1:]); err != nil || !info.Mode().IsRegular() {
				c.Status(http.StatusNotFound)
				return
			}
			c.Header("Content-Type", "font/woff2")
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.FileServer(http.FS(webui.Files)).ServeHTTP(c.Writer, c.Request)
	})
	return http.NewCrossOriginProtection().Handler(r)
}
