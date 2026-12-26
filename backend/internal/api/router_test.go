package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"openvos/internal/auth"
	"openvos/internal/config"
)

func TestManagementClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		name, header, peer, forwarded, real, want string
		trusted                                   []string
	}{
		{name: "默认回环直连", peer: "127.0.0.1:10000", forwarded: "192.0.2.20", real: "192.0.2.21", want: "127.0.0.1"},
		{name: "同机可信代理", peer: "127.0.0.1:10000", trusted: []string{"127.0.0.1"}, forwarded: "192.0.2.20", want: "192.0.2.20"},
		{name: "可信代理链", peer: "127.0.0.1:10000", trusted: []string{"127.0.0.1", "198.51.100.10"}, forwarded: "192.0.2.99, 192.0.2.20, 198.51.100.10", want: "192.0.2.20"},
		{name: "只使用配置的头", header: "X-Real-IP", peer: "[::1]:10000", trusted: []string{"::1"}, forwarded: "192.0.2.99", real: "2001:0DB8:0:0:0:0:0:20", want: "2001:db8::20"},
		{name: "外部直连", header: "X-Real-IP", peer: "192.0.2.20:10000", trusted: []string{"127.0.0.1"}, real: "192.0.2.99", want: "192.0.2.20"},
		{name: "未配置的头", peer: "127.0.0.1:10000", trusted: []string{"127.0.0.1"}, real: "192.0.2.99", want: "127.0.0.1"},
		{name: "无效地址", header: "X-Real-IP", peer: "127.0.0.1:10000", trusted: []string{"127.0.0.1"}, real: "invalid", want: "127.0.0.1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var cfg config.Config
			cfg.Admin.TrustedProxies = test.trusted
			cfg.Admin.ProxyIPHeader = test.header
			core, entries := observer.New(zap.InfoLevel)
			guard := auth.NewGuard()
			done := guard.Begin(test.want, false)
			defer done()
			r := (server{log: zap.New(core), guard: guard}).router(cfg)
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
			req.RemoteAddr = test.peer
			req.Header.Set("X-OpenVOS", "1")
			req.Header.Set("X-Forwarded-For", test.forwarded)
			req.Header.Set("X-Real-IP", test.real)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			limited := entries.FilterMessage("登录请求限流").All()
			if w.Code != http.StatusTooManyRequests || len(limited) != 1 || limited[0].ContextMap()["ip"] != test.want {
				t.Fatalf("预期按 %s 限流，实际 HTTP %d，日志 %v", test.want, w.Code, limited)
			}
		})
	}
}

func TestManagementBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var cfg config.Config
	db, err := gorm.Open(mysql.New(mysql.Config{SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing: true,
		DryRun:               true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	defer pool.Close()
	s := server{db: db, log: zap.NewNop(), guard: auth.NewGuard()}
	handler := s.router(cfg)
	version, err := auth.CurrentPasswordVersion(db)
	if err != nil {
		t.Fatal(err)
	}
	token, _ := s.guard.Issue("192.0.2.1", auth.SessionState{PasswordVersion: version})
	for _, test := range []struct {
		method, path, body string
		auth, foreign      bool
		want               int
	}{
		{"GET", "/api/access", "", false, false, 401},
		{"GET", "/api/accounts/1/delete-check", "", false, false, 401},
		{"DELETE", "/api/extensions/1", "", false, false, 401},
		{"DELETE", "/api/trunks/1", "", true, true, 403},
		{"DELETE", "/api/accounts/0", "", true, false, 404},
		{"DELETE", "/api/carrierAccounts/1", "", true, false, 404},
		{"DELETE", "/api/rates/1", "", true, false, 404},
		{"DELETE", "/api/recharges/1", "", true, false, 404},
		{"PUT", "/api/accounts/1/closed", "{}", true, false, 400},
		{"GET", "/api/system/status", "", false, false, 401},
		{"GET", "/api/system/opensips-memory", "", false, false, 401},
		{"GET", "/api/system/opensips-memory", "", true, false, 503},
		{"PUT", "/api/system/opensips-memory", "{}", true, true, 403},
		{"GET", "/api/system/notifications", "", false, false, 401},
		{"GET", "/api/system/sngrep", "", false, false, 401},
		{"PUT", "/api/system/sngrep", `{"enabled":true}`, true, true, 403},
		{"GET", "/api/system/sngrep/carrier/1", "", false, false, 401},
		{"GET", "/api/system/sngrep/carrier/1", "", true, false, 403},
		{"GET", "/api/system/logs", "", false, false, 401},
		{"GET", "/api/system/logs?ip=bad", "", true, false, 400},
		{"GET", "/api/system/logs?result=other", "", true, false, 400},
		{"PUT", "/api/system/wecom", "{}", true, true, 403},
		{"POST", "/api/system/smtp/test", "{}", false, false, 401},
		{"GET", "/api/calls/live", "", false, false, 401},
		{"GET", "/api/dashboard", "", false, false, 401},
		{"GET", "/api/dashboard/live", "", false, false, 401},
		{"GET", "/api/dashboard/access", "", false, false, 401},
		{"GET", "/api/dashboard/alerts", "", false, false, 401},
		{"GET", "/api/dashboard/system", "", false, false, 401},
		{"PUT", "/api/accounts/1", "{}", true, false, 400},
		{"PUT", "/api/accounts/1/credit-limit", `{"creditLimit":"2"}`, false, false, 401},
		{"PUT", "/api/accounts/1/credit-limit", `{"creditLimit":"2"}`, true, true, 403},
		{"PUT", "/api/accounts/1/credit-limit", `{}`, true, false, 400},
		{"GET", "/api/calls", "", false, false, 401},
		{"GET", "/api/reports/calls", "", false, false, 401},
		{"GET", "/api/reports/calls/records", "", false, false, 401},
		{"GET", "/api/reports/status", "", false, false, 401},
		{"POST", "/api/reports/rebuild", "{}", false, false, 401},
		{"GET", "/api/reports/calls?group=other", "", true, false, 400},
		{"GET", "/api/calls/exports", "", false, false, 401},
		{"GET", "/api/calls/exports/1/download", "", false, false, 401},
		{"POST", "/api/calls/exports?from=2026-12-01", `{"format":"csv"}`, true, false, 400},
		{"POST", "/api/calls/exports", `{"format":"pdf"}`, true, false, 400},
		{"GET", "/api/calls?month=2026-13", "", true, false, 400},
		{"GET", "/api/calls?size=21", "", true, false, 400},
		{"GET", "/api/calls?carrierAccount=-1", "", true, false, 400},
		{"GET", "/api/calls?direction=inbound&carrierAccount=1", "", true, false, 400},
		{"POST", "/api/carrierAccounts", `{"name":"上家"}`, true, false, 400},
		{"POST", "/api/carrierAccounts", `{"name":"上家","number":"01","balance":"0.000001"}`, true, false, 400},
		{"POST", "/api/carrierAccounts", `{"name":"上家","number":"01","billingMode":"invalid"}`, true, false, 400},
		{"PUT", "/api/carrierAccounts/1", `{"name":"上家","number":"01","alertThreshold":"-1"}`, true, false, 400},
		{"PUT", "/api/carrierAccounts/1", `{"name":"上家","number":"01","balance":"0"}`, true, false, 400},
		{"PUT", "/api/carrierAccounts/1/credit-limit", `{"creditLimit":"2"}`, false, false, 401},
		{"PUT", "/api/carrierAccounts/1/credit-limit", `{"creditLimit":"2"}`, true, true, 403},
		{"PUT", "/api/carrierAccounts/1/credit-limit", `{"creditLimit":null}`, true, false, 400},
		{"PUT", "/api/carrierAccounts/1/credit-limit", `{"creditLimit":"0.0000001"}`, true, false, 400},
		{"GET", "/api/recharges?carrierAccountId=0", "", true, false, 400},
		{"GET", "/api/recharges?carrierAccountId=1&accountId=1", "", true, false, 400},
		{"POST", "/api/recharges", `{"accountId":"1","carrierAccountId":"1","amount":"1","reference":"R1"}`, true, false, 400},
		{"POST", "/api/recharges", `{"carrierAccountId":"1","amount":"1000000","reference":"R1"}`, true, false, 400},
		{"PUT", "/api/trunks/1/carrier-account", `{}`, true, false, 400},
		{"GET", "/api/recharges", "", false, false, 401},
		{"GET", "/api/recharges?accountId=abc", "", true, false, 400},
		{"GET", "/api/recharges?before=0", "", true, false, 400},
		{"POST", "/api/recharges", "{}", false, false, 401},
		{"POST", "/api/recharges", "{}", true, true, 403},
		{"POST", "/api/recharges", `{"accountId":"1","amount":"0","reference":"R1"}`, true, false, 400},
		{"POST", "/api/accounts", `{"code":"test","name":"甲","billingMode":"prepaid","balance":"1"}`, true, false, 400},
		{"GET", "/api/calls?direction=other", "", true, false, 400},
		{"POST", "/api/quote", "{}", false, false, 401},
		{"POST", "/api/preview/dial", "{}", false, false, 401},
		{"POST", "/api/preview/dial", "{}", true, true, 403},
		{"POST", "/api/preview/dial", `{"rules":"9:","number":"9001"}`, true, false, 200},
		{"POST", "/api/preview/dial", `{"rules":"9:","number":"9"}`, true, false, 400},
		{"POST", "/api/preview/dial", `{"rules":"9:","number":100}`, true, false, 400},
		{"POST", "/api/preview/dial", `{"rules":null,"number":""}`, true, false, 400},
		{"POST", "/api/mappings", "{}", false, false, 401},
		{"PUT", "/api/mappings/1", "{}", false, false, 401},
		{"PATCH", "/api/mappings/1", "{}", false, false, 401},
		{"POST", "/api/quote", "{}", true, false, 400},
		{"POST", "/api/rates", "{}", true, false, 400},
		{"POST", "/api/rateGroups", "{}", true, false, 400},
		{"PUT", "/api/rate-bindings/1", `{"target":"account"}`, true, false, 400},
		{"GET", "/api/extensions/online", "", false, false, 401},
		{"GET", "/api/trunks/options", "", false, false, 401},
		{"PUT", "/api/trunks/1", "{}", false, false, 401},
		{"PUT", "/api/trunks/0", "{}", true, false, 404},
		{"PUT", "/api/inbound/1", "{}", false, false, 401},
		{"PUT", "/api/outbound/1", "{}", false, false, 401},
		{"PUT", "/api/inbound/0", "{}", true, false, 404},
		{"PUT", "/api/outbound/bad", "{}", true, false, 404},
		{"PUT", "/api/inbound/1", `{"accountId":"1","did":"001","extensionId":"1","targetTrunkId":"2"}`, true, false, 400},
		{"PUT", "/api/outbound/1", `{"accountId":"1","prefix":"01*"}`, true, false, 400},
		{"POST", "/api/accounts", "{}", true, true, 403},
		{"POST", "/api/accounts", `{"code":"test","name":"甲","billingMode":"other"}`, true, false, 400},
		{"POST", "/api/accounts", `{"ignored":1}`, true, false, 400},
		{"POST", "/api/accounts", `{}{}`, true, false, 400},
		{"POST", "/api/extensions", `{"password":"short"}`, true, false, 400},
		{"PATCH", "/accounts/1", `{"enabled":true}`, true, false, 404},
		{"PATCH", "/api/trunks/1", `{"enabled":true}`, true, false, 400},
		{"PATCH", "/api/unknown/1", `{"enabled":true}`, true, false, 404},
	} {
		req := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-OpenVOS", "1")
		if test.auth {
			req.Header.Set("Cookie", cookieName+"="+token)
		}
		if test.foreign {
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != test.want {
			t.Errorf("%s %s: got %d, want %d", test.method, test.path, w.Code, test.want)
		}
	}
}

func TestDialPreviewReadOnly(t *testing.T) {
	// 不提供数据库，确保试验和审计中间件都不会写入数据。
	s := server{log: zap.NewNop()}
	r := gin.New()
	r.POST("/api/preview/dial", s.auditRequest, s.previewDial)
	for _, tc := range []struct{ body, want string }{
		{`{"rules":"\n9:","number":"9001"}`, `{"number":"001","line":2,"rule":"9:"}`},
		{`{"rules":"9:","number":"001"}`, `{"number":"001","line":0,"rule":""}`},
		{`{"rules":"9:","number":""}`, `{"number":"","line":0,"rule":""}`},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/preview/dial", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Body.String() != tc.want {
			t.Errorf("试验 %s 返回 %d %s，预期 %s", tc.body, w.Code, w.Body, tc.want)
		}
	}
}

func TestSignalHandshake(t *testing.T) {
	const path = "/api/system/sngrep/carrier/1"
	r := gin.New()
	r.GET("/api/system/sngrep/:kind/:id", server{secure: true}.signalStream)
	for _, tc := range []struct {
		path, origin, protocol string
		want                   int
	}{
		{path, "https://other.test", signalProtocol, 403},
		{path, "http://manager.test", signalProtocol, 403},
		{path, "https://manager.test", "", 403},
		{path + "?filter=udp", "https://manager.test", signalProtocol, 403},
		{"/api/system/sngrep/all/1", "https://manager.test", signalProtocol, 400},
		{"/api/system/sngrep/customer/0", "https://manager.test", signalProtocol, 400},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "https://manager.test"+tc.path, nil)
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Sec-WebSocket-Protocol", tc.protocol)
		r.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("信令终端握手 %s，实际 %d，预期 %d", tc.path, w.Code, tc.want)
		}
	}
}

func TestInternalSIPRejectsNonlocalRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := server{log: zap.NewNop()}
	handler := s.router(config.Config{})
	for _, tc := range []struct {
		peer      string
		forwarded string
	}{
		{peer: "192.0.2.1:10000"},
		{peer: "192.0.2.1:10000", forwarded: "127.0.0.1"},
		{peer: "127.0.0.1:10000", forwarded: "192.0.2.1"},
	} {
		for _, endpoint := range []struct{ method, path string }{
			{"GET", "/internal/register/sip.test/1001"},
			{"GET", "/internal/trunks/register/udp/192.0.2.1/5060/sip.test/gw01"},
			{"GET", "/internal/trunks/source/udp/192.0.2.1/5060"},
			{"GET", "/internal/trunks/probes"},
			{"GET", "/internal/trunks/inbound/udp/192.0.2.1/5060/12345"},
			{"POST", "/internal/trunks/inbound/udp/192.0.2.1/5060/12345"},
			{"POST", "/internal/trunks/outbound/phone/sip.test/1000/2669"},
			{"POST", "/internal/trunks/calls/1/200"},
			{"POST", "/internal/trunks/options/inbound/udp/192.0.2.1/5060"},
			{"POST", "/internal/trunks/options/outbound/ok"},
		} {
			req := httptest.NewRequest(endpoint.method, endpoint.path, nil)
			req.RemoteAddr = tc.peer
			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-For", tc.forwarded)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != 403 {
				t.Errorf("内部接口 %s 对 %s 返回 %d，预期 403", endpoint.path, tc.peer, w.Code)
			}
		}
	}
}
