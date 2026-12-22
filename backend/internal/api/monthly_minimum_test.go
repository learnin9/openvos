package api

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"openvos/internal/account"
	"openvos/internal/billing"
	"openvos/internal/config"
	"openvos/internal/schema"
)

func TestMonthlyMinimum(t *testing.T) {
	if !*integration {
		t.Skip("需要隔离的 MariaDB")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Load("/tmp/openvos.toml")
	must(err)
	db, err := cfg.Connect()
	must(err)
	pool, err := db.DB()
	must(err)
	defer pool.Close()

	var phoneAccount account.Account
	must(db.Where("code=?", "A01").Take(&phoneAccount).Error)
	must(db.Table("extensions").Where("account_id=? AND username=?", phoneAccount.ID, "1001").Update("enabled", true).Error)
	now := time.Now().In(billing.BusinessTimeZone)
	due := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, billing.BusinessTimeZone)
	const yuan billing.Money = 1_000_000
	minimum, next := 100*yuan, 120*yuan
	gin.SetMode(gin.TestMode)
	handler := (server{db: db, log: zap.NewNop()}).router(cfg)
	assertStatus := func(method, path, body string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s，状态 %d，预期 %d，%s", method, path, res.Code, want, res.Body.String())
		}
	}
	steps := func(register, inbound, outbound int) {
		t.Helper()
		assertStatus("GET", "/internal/register/new.sip.test/1001", "", register)
		assertStatus("GET", "/internal/trunks/register/udp/127.0.0.1/5998/sip.test/6001", "", register)
		assertStatus("GET", "/internal/trunks/inbound/udp/127.0.0.3/5075/8010124", "", inbound)
		assertStatus("POST", "/internal/trunks/outbound/phone/new.sip.test/1001/010123?limits=1&rewrite=1", "monthly-minimum-phone", outbound)
		assertStatus("POST", "/internal/trunks/outbound/customer/udp/127.0.0.7/5070/991001?limits=1&rewrite=1", "monthly-minimum-trunk\n88001", outbound)
	}
	tests := []struct {
		code                     string
		balance, consumed, after billing.Money
	}{
		{"A01", 100 * yuan, 0, 0},
		{"minimum-test-90", 90 * yuan, 0, -10 * yuan},
		{"minimum-test-partial", 90 * yuan, 30 * yuan, 20 * yuan},
		{"minimum-test-met", 90 * yuan, 100 * yuan, 90 * yuan},
	}
	for i, tc := range tests {
		item := phoneAccount
		if i != 0 {
			item = account.Account{Code: tc.code, Profile: account.Profile{Name: tc.code, BillingMode: "prepaid"}, Enabled: true}
			must(item.Create(db))
		}
		must((&billing.MonthlyMinimumInput{Amount: &minimum}).Update(db, item.ID))
		must((&billing.MonthlyMinimumInput{Amount: &next}).Update(db, item.ID))
		must(db.Take(&item, item.ID).Error)
		if item.MonthlyMinimumActive != minimum || item.MonthlyMinimum != next || item.MonthlyMinimumDue == nil ||
			!item.MonthlyMinimumDue.Equal(due.AddDate(0, 1, 0)) {
			t.Fatalf("首次开通或下期修改金额错误，%+v", item.MonthlyMinimumPlan)
		}
		must(db.Table("accounts").Where("id=?", item.ID).Updates(map[string]any{
			"monthly_minimum_due": due.UTC(), "balance": tc.balance,
		}).Error)
		if i == 0 {
			steps(403, 404, 402)
		}
		if tc.consumed > 0 {
			must(db.Create(&billing.CallDebit{CallRecordID: uint64(10_000 + i), AccountID: item.ID,
				CreatedAt: due.Add(-time.Millisecond).UTC(), Amount: tc.consumed}).Error)
			must(db.Create(&billing.CallDebit{CallRecordID: uint64(20_000 + i), AccountID: item.ID,
				CreatedAt: due.UTC(), Amount: yuan}).Error)
		}
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- billing.SettleMonthlyMinimums(db, now) }()
	}
	for range 2 {
		must(<-results)
	}
	must(schema.Ensure(db))
	must(billing.SettleMonthlyMinimums(db, now))
	for _, tc := range tests {
		var item account.Account
		must(db.Where("code=?", tc.code).Take(&item).Error)
		var entries []billing.MonthlyMinimumSettlement
		must(db.Where("account_id=?", item.ID).Find(&entries).Error)
		if len(entries) != 1 || entries[0].Month != due.AddDate(0, -1, 0).Format("2006-01") ||
			entries[0].Consumption != tc.consumed || entries[0].Amount != tc.balance-tc.after ||
			entries[0].BalanceAfter != tc.after || item.Balance != tc.after || item.MonthlyMinimumActive != next {
			t.Fatalf("%s 余额 %v，本期套餐 %v，月结流水 %+v", tc.code, item.Balance, item.MonthlyMinimumActive, entries)
		}
	}
	steps(403, 404, 402)
	cmd := exec.Command("python3", "-B", "/devtools/management.py", "--monthly-minimum")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	must(cmd.Run())
	_, _, err = (billing.RechargeInput{AccountID: phoneAccount.ID, Reference: "MONTHLY-RECOVERY", Amount: 100 * yuan}).Credit(db, "admin")
	must(err)
	steps(200, 200, 200)
}
