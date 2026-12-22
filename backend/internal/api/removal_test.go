package api

import (
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"gorm.io/gorm"

	"openvos/internal/account"
	"openvos/internal/billing"
	"openvos/internal/config"
	"openvos/internal/schema"
	"openvos/internal/telephony"
)

// 只在一次性联调库执行，使用真实行锁和归档表。
func TestRemovalIntegrity(t *testing.T) {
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
	create := func(code string) account.Account {
		t.Helper()
		a := account.Account{Code: code, Profile: account.Profile{Name: "删除验证", BillingMode: "prepaid"}}
		must(a.Create(db))
		return a
	}
	monitor := telephony.Monitor{OpenSIPSSocket: "/tmp/unavailable.sock"}
	apply := func(a account.Account, action string) telephony.RemovalCheck {
		t.Helper()
		check, err := telephony.CheckRemoval(db, "accounts", a.ID, "", monitor, action, "")
		must(err)
		return check
	}
	legacy := create("legacy-only")
	at := time.Now().UTC().Truncate(time.Millisecond)
	old := telephony.CallRecord{CreatedAt: at.AddDate(0, -3, 0), Account: legacy.Code,
		Direction: "inbound", Carrier: "旧线路", CallID: "legacy-by-code"}
	must(db.Create(&old).Error)
	_, err = telephony.ArchiveCalls(db, at.AddDate(0, -2, 0))
	must(err)
	var count int64
	must(db.Model(&old).Where("account=?", legacy.Code).Count(&count).Error)
	if check := apply(legacy, "delete"); count != 0 || len(check.Blockers) == 0 || !check.CanClose {
		t.Fatalf("仅有归档编码的账户保护失败，当前表 %d 条，%+v", count, check)
	}
	trunk := telephony.Trunk{Code: old.Carrier, Kind: "carrier", SourceIP: "192.0.2.67", SourceProto: "udp",
		SourcePort: 5060, GatewayIP: "192.0.2.67", GatewayProto: "udp", GatewayPort: 5060}
	if err := trunk.Create(db); !errors.Is(err, telephony.ErrHistoricalCode) {
		t.Fatalf("旧月表的中继编码被复用，%v", err)
	}
	trunk.Code = "删除测试线路"
	must(trunk.Create(db))
	check, err := telephony.CheckRemoval(db, "trunks", trunk.ID, "", monitor, "delete", "")
	must(err)
	if !check.Unavailable || len(check.Blockers) == 0 {
		t.Fatalf("管理接口不可用时未拦截删除，%+v", check)
	}
	must(db.Take(&trunk, trunk.ID).Error)

	a := create("late-debit")
	price := billing.Money(12)
	rate := billing.MatchedRate{Rate: billing.Rate{FirstSeconds: 60, NextSeconds: 60, FirstPrice: &price, NextPrice: &price}}
	row := telephony.CallRecord{CreatedAt: at, AnsweredAt: &at, SIPCode: 200, Direction: "outbound",
		AccountID: &a.ID, CallID: "late-debit", RateSnapshot: &billing.RatePair{Sale: rate, Cost: rate}}
	must(db.Create(&row).Error)
	if check := apply(a, "delete"); len(check.Blockers) == 0 || !check.CanClose {
		t.Fatalf("只有账户 ID 的待挂断话单保护失败，%+v", check)
	}
	credit := billing.RechargeInput{AccountID: a.ID, Amount: price, Reference: "before-close"}
	_, _, err = credit.Credit(db, "admin")
	must(err)
	if check := apply(a, "close"); len(check.Blockers) > 0 {
		t.Fatalf("注销失败，%+v", check)
	}
	must(schema.Ensure(db))
	if _, replay, err := credit.Credit(db, "admin"); err != nil || !replay {
		t.Fatalf("已成功的充值未返回原回执，%v", err)
	}
	for range 2 {
		must(telephony.RecordEvent(db, row.ID, row.CallID, 0, "caller", "", at.Add(time.Second)))
	}
	must(db.Take(&a, a.ID).Error)
	must(db.Model(&billing.CallDebit{}).Where("account_id=?", a.ID).Count(&count).Error)
	if !a.Closed || a.Enabled || a.Balance != 0 || count != 1 {
		t.Fatalf("注销后迟到结算异常，账户 %+v，扣费 %d 次", a, count)
	}
	if check := apply(a, "restore"); len(check.Blockers) > 0 {
		t.Fatalf("恢复失败，%+v", check)
	}
	if check := apply(a, "delete"); len(check.Blockers) != 3 || !check.CanClose {
		t.Fatalf("余额归零后应保留充值、扣费和话单，%+v", check)
	}

	// 模拟客户中继使用另一账户的话机计费，但不占用映射话机并发。
	// 选路期间另一连接充值应能正常写话单，删除映射则必须拒绝写入过期的计费归属。
	must(db.Model(&account.Account{}).Where("id IN ?", []uint64{a.ID, legacy.ID}).Update("enabled", true).Error)
	must(db.Model(&trunk).Update("allow_send", true).Error)
	pbx := telephony.Trunk{Code: "remove-pbx", Kind: "customer", AccountID: &legacy.ID, AllowReceive: true,
		SourceIP: "192.0.2.68", SourceProto: "udp", SourcePort: 5060, GatewayIP: "192.0.2.68", GatewayProto: "udp", GatewayPort: 5060,
		Plan: &telephony.DialPlan{CustomerOutbound: true, MapCaller: true, BillExtension: true}}
	must(pbx.Create(db))
	phone := telephony.ExtensionInput{OpenSIPSDatabase: "opensips", Password: "temporary-only",
		Extension: telephony.Extension{AccountID: a.ID, Username: "78910", Domain: "remove.test", Enabled: true}}
	must(phone.Create(db))
	mapping := telephony.NumberMapping{CustomerID: pbx.ID, ExtensionID: phone.ID, Caller: "88001", Called: "991", Enabled: true}
	must(mapping.Create(db))
	route := telephony.OutboundRoute{AccountID: a.ID, Prefix: "09", TargetTrunkID: trunk.ID, Enabled: true}
	must(route.Create(db))
	var target telephony.OutboundTarget
	must(db.Transaction(func(tx *gorm.DB) error {
		var err error
		target, err = telephony.CustomerOutbound(tx, netip.MustParseAddrPort("192.0.2.68:5060"), "udp",
			telephony.Numbers{Caller: mapping.Caller, Called: "09123"})
		if err != nil {
			return err
		}
		credit.Reference = "during-lookup"
		_, _, err = credit.Credit(db, "admin")
		return err
	}, &callReadOnly))
	if target.AccountID != a.ID || target.MappedID != 0 {
		t.Fatalf("计费账户或并发目标不符，%+v", target)
	}
	write := func(callID string) error {
		call := telephony.CallRecord{AccountID: &target.AccountID, Account: target.Account, Carrier: target.Code,
			CarrierID: &target.CarrierID, Direction: "outbound", CallID: callID}
		return call.CreateAuthorized(db, target.CallLimits)
	}
	must(write("credited-during-lookup"))
	must(db.Model(&mapping).Update("enabled", false).Error)
	removed, err := telephony.CheckRemoval(db, "mappings", mapping.ID, "", monitor, "delete", "")
	must(err)
	if len(removed.Blockers) != 0 {
		t.Fatalf("映射删除失败，%+v", removed)
	}
	if err := write("removed-before-insert"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("删除映射后写入结果异常，%v", err)
	}
	must(db.Model(&telephony.CallRecord{}).Where("call_id=?", "removed-before-insert").Count(&count).Error)
	if count != 0 {
		t.Fatal("删除映射后仍按旧归属生成了话单")
	}

	for i := range 12 {
		customer := create(fmt.Sprintf("remove-race-%d", i))
		input := billing.RechargeInput{AccountID: customer.ID, Amount: 1, Reference: customer.Code}
		done := make(chan error, 1)
		go func() {
			_, _, err := input.Credit(db, "admin")
			done <- err
		}()
		result := apply(customer, "delete")
		creditErr := <-done
		must(db.Model(&billing.Recharge{}).Where("account_id=?", customer.ID).Count(&count).Error)
		var found account.Account
		readErr := db.Take(&found, customer.ID).Error
		if len(result.Blockers) == 0 {
			if !errors.Is(creditErr, gorm.ErrRecordNotFound) || !errors.Is(readErr, gorm.ErrRecordNotFound) || count != 0 {
				t.Fatalf("先删除后仍可充值，%v，%v，流水 %d 条", creditErr, readErr, count)
			}
		} else if creditErr != nil || readErr != nil || found.Balance != 1 || count != 1 {
			t.Fatalf("充值未保留，%v，%v，余额 %d，流水 %d 条", creditErr, readErr, found.Balance, count)
		}
	}
}
