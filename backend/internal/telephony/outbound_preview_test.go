package telephony

import (
	"errors"
	"reflect"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestOutboundPreviewDetails(t *testing.T) {
	db, err := gorm.Open(mysql.New(mysql.Config{SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing: true, DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	// 只替代数据库返回的记录，接收规则、映射、话机规则、送出规则均执行正常的选路逻辑。
	p := Preview{AccountID: 1, CustomerID: 2, Caller: "988001", Number: "991002"}
	mappings := 0
	err = db.Callback().Query().Replace("gorm:query", func(tx *gorm.DB) {
		switch dst := tx.Statement.Dest.(type) {
		case *Trunk:
			*dst = Trunk{ID: 2, Kind: "customer", AccessMode: "dynamic", AccountID: &p.AccountID, AllowReceive: true,
				Plan: &DialPlan{CustomerOutbound: true, MapCaller: true, BillExtension: true, UseExtension: true, InCaller: "9:", InCalled: "9:"}}
		case *mappedNumber:
			mappings++
			if mappings == 1 {
				dst.MappingID = 15
				dst.Extension = Extension{ID: 3, AccountID: 1, Username: "1001", Plan: &DialPlan{InCaller: "1001:81001", InCalled: "9:"}}
			} else {
				dst.MappingID = 16
				dst.Extension = Extension{ID: 4, AccountID: 1, Username: "1002"}
				dst.Called = "013800000001"
			}
		case *OutboundTarget:
			dst.Plan = &DialPlan{MapCalled: true, OutCaller: "81001:020", OutCalled: "*:0086*"}
		default:
			t.Fatalf("意外查询 %T", dst)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.resolve(db, 0, &PreviewDetails{})
	if err != nil {
		t.Fatal(err)
	}
	want := &PreviewDetails{
		CallerMappingID: 15, CalledMappingID: 16,
		Received: &Numbers{Caller: "88001", Called: "91002"}, MapCaller: true, MappedCaller: "1001",
		BillExtension: true, UseExtension: true, MapCalled: true, MappedCalled: "013800000001",
	}
	if mappings != 2 || !reflect.DeepEqual(got.Details, want) {
		t.Fatalf("映射查询 %d 次，预览步骤 %+v", mappings, got.Details)
	}
	if got.Route != (Numbers{Caller: "81001", Called: "1002"}) || got.Sent != (Numbers{Caller: "020", Called: "0086013800000001"}) {
		t.Fatalf("号码阶段不正确，路由 %+v，送出 %+v", got.Route, got.Sent)
	}
	mappings = 0
	plain, err := p.resolve(db, 0, nil)
	got.Details = nil
	if err != nil || mappings != 2 || !reflect.DeepEqual(plain, got) {
		t.Fatalf("记录预览步骤改变了选路结果，错误 %v", err)
	}
}

func TestPreviewMiss(t *testing.T) {
	details := &PreviewDetails{}
	err := details.explain(gorm.ErrRecordNotFound, "来源话机不可用")
	var miss PreviewMiss
	if !errors.Is(err, gorm.ErrRecordNotFound) || !errors.As(err, &miss) || miss.Error() != "来源话机不可用" {
		t.Fatalf("预览错误未保留未命中语义 %v", err)
	}
	dbErr := errors.New("数据库内部错误")
	if err := details.explain(dbErr, "未命中"); err != dbErr || errors.As(err, &miss) {
		t.Fatal("数据库错误不能作为预览提示返回")
	}
	if err := (*PreviewDetails)(nil).explain(gorm.ErrRecordNotFound, "未命中"); err != gorm.ErrRecordNotFound {
		t.Fatal("非预览请求不应改变原错误")
	}
}
