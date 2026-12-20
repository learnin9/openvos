package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"openvos/internal/auth"
	"openvos/internal/config"
)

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
		{"GET", "/api/system/status", "", false, false, 401},
		{"GET", "/api/system/notifications", "", false, false, 401},
		{"GET", "/api/system/logs", "", false, false, 401},
		{"GET", "/api/system/logs?ip=bad", "", true, false, 400},
		{"GET", "/api/system/logs?result=other", "", true, false, 400},
		{"PUT", "/api/system/wecom", "{}", true, true, 403},
		{"POST", "/api/system/smtp/test", "{}", false, false, 401},
		{"GET", "/api/calls/live", "", false, false, 401},
		{"PUT", "/api/accounts/1", "{}", true, false, 400},
		{"PUT", "/api/accounts/1/credit-limit", `{"creditLimit":"2"}`, false, false, 401},
		{"PUT", "/api/accounts/1/credit-limit", `{"creditLimit":"2"}`, true, true, 403},
		{"PUT", "/api/accounts/1/credit-limit", `{}`, true, false, 400},
		{"GET", "/api/calls", "", false, false, 401},
		{"GET", "/api/calls/exports", "", false, false, 401},
		{"GET", "/api/calls/exports/1/download", "", false, false, 401},
		{"POST", "/api/calls/exports?from=2026-12-01", `{"format":"csv"}`, true, false, 400},
		{"POST", "/api/calls/exports", `{"format":"pdf"}`, true, false, 400},
		{"GET", "/api/calls?month=2026-13", "", true, false, 400},
		{"GET", "/api/calls?size=21", "", true, false, 400},
		{"GET", "/api/calls?carrierAccount=-1", "", true, false, 400},
		{"GET", "/api/calls?direction=inbound&carrierAccount=1", "", true, false, 400},
		{"POST", "/api/carrierAccounts", `{"name":"上家"}`, true, false, 400},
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
