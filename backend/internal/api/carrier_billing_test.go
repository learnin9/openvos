package api

import (
	"fmt"
	"math"
	"testing"
	"time"

	"openvos/internal/account"
	"openvos/internal/billing"
	"openvos/internal/config"
	"openvos/internal/notification"
	"openvos/internal/telephony"
)

// 仅由 test-management.sh 在隔离容器所有重启断言完成后运行。
func TestCarrierSettlement(t *testing.T) {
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
	// 无外网，不启动通知发送协程，只检查与两侧账务同事务写入的任务。
	must(db.Table("settings").Where("id=1").Update("wecom_enabled", true).Error)
	customer := account.Account{Code: "settle-test", Profile: account.Profile{Name: "结算测试", BillingMode: "postpaid"}}
	must(customer.Create(db))
	zero := billing.Money(0)
	carrier := billing.CarrierAccount{CarrierProfile: billing.CarrierProfile{Name: "测试上家", Number: "0001"}, AlertThreshold: &zero}
	must(carrier.Create(db))
	matched := func(price billing.Money) billing.MatchedRate {
		return billing.MatchedRate{Rate: billing.Rate{FirstSeconds: 60, NextSeconds: 60, FirstPrice: &price, NextPrice: &price}}
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	create := func(name string, debitCarrier bool, cost billing.Money) telephony.CallRecord {
		t.Helper()
		row := telephony.CallRecord{CreatedAt: at, AnsweredAt: &at, SIPCode: 200, Direction: "outbound",
			CallID: name, AccountID: &customer.ID, CarrierAccountID: &carrier.ID,
			RateSnapshot: &billing.RatePair{Sale: matched(3), Cost: matched(cost), DebitCarrier: debitCarrier}}
		must(db.Create(&row).Error)
		return row
	}
	finish := func(row telephony.CallRecord) error {
		return telephony.RecordEvent(db, row.ID, row.CallID, 0, "caller", "", at.Add(time.Second))
	}
	check := func(sale, cost billing.Money, customerCount, carrierCount int64) {
		t.Helper()
		var a account.Account
		var b billing.CarrierAccount
		must(db.Take(&a, customer.ID).Error)
		must(db.Take(&b, carrier.ID).Error)
		var sales, costs int64
		must(db.Model(&billing.CallDebit{}).Where("account_id=?", customer.ID).Count(&sales).Error)
		must(db.Model(&billing.CarrierDebit{}).Where("account_id=?", carrier.ID).Count(&costs).Error)
		if a.Balance != sale || b.Balance != cost || sales != customerCount || costs != carrierCount {
			t.Fatalf("两侧余额 %d/%d，流水 %d/%d，预期 %d/%d、%d/%d", a.Balance, b.Balance, sales, costs, sale, cost, customerCount, carrierCount)
		}
	}
	setBalance := func(amount billing.Money) {
		t.Helper()
		must(db.Table("carrier_accounts").Where("id=?", carrier.ID).Update("balance", amount).Error)
	}
	setBalance(math.MaxInt64)
	credit := billing.RechargeInput{CarrierAccountID: carrier.ID, Reference: "OVERFLOW", Amount: 1}
	if _, _, err := credit.Credit(db, "admin"); err == nil {
		t.Fatal("充值溢出未拒绝")
	}
	var count int64
	must(db.Model(&billing.Recharge{}).Where("reference=?", credit.Reference).Count(&count).Error)
	if count != 0 {
		t.Fatal("失败充值产生了流水")
	}
	check(0, math.MaxInt64, 0, 0)

	// 运营商扣款溢出发生在客户账务已写入之后，整笔结算必须回滚。
	first := create("carrier-underflow", true, 2)
	setBalance(math.MinInt64 + 1)
	if finish(first) == nil {
		t.Fatal("扣款溢出未拒绝")
	}
	check(0, math.MinInt64+1, 0, 0)
	var pending telephony.CallRecord
	must(db.Take(&pending, first.ID).Error)
	if pending.EndedAt != nil || pending.RatedAt != nil {
		t.Fatal("回滚后话单已结束或已核算")
	}
	setBalance(0)
	must(finish(first))
	must(finish(first))
	check(-3, -2, 1, 1)
	var notice notification.DebtNotice
	must(db.Take(&notice, first.ID).Error)
	if notice.Balance != -3 || notice.CarrierBalance != -2 || notice.CarrierAccount != "测试上家 · 0001" {
		t.Fatalf("同通话触发双侧告警时内容错误：%+v", notice)
	}
	// 历史快照没有运营商扣款标记。新话单成本为零也不产生零元流水。
	must(finish(create("legacy-snapshot", false, 2)))
	must(finish(create("zero-cost", true, 0)))
	check(-9, -2, 3, 1)

	// 多通呼叫同时挂断且重复通知，并与同一运营商的多笔不同单号充值交错。
	const n = 8
	start := make(chan struct{})
	errs := make(chan error, 3*n)
	for i := range n {
		row := create(fmt.Sprintf("settle-%d", i), true, 2)
		for range 2 {
			go func() { <-start; errs <- finish(row) }()
		}
		go func() {
			<-start
			input := billing.RechargeInput{CarrierAccountID: carrier.ID, Reference: fmt.Sprintf("CONCURRENT-%d", i), Amount: 5}
			_, _, err := input.Credit(db, "admin")
			errs <- err
		}()
	}
	close(start)
	for range 3 * n {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	check(-9-3*n, -2+3*n, 3+n, 1+n)
}
