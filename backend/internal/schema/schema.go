// Package schema 在监听 HTTP 前检查业务库，禁止在这里注册 OpenSIPS 原生表。
package schema

import (
	"errors"
	"fmt"

	"gorm.io/gorm"

	"openvos/internal/account"
	"openvos/internal/audit"
	"openvos/internal/auth"
	"openvos/internal/billing"
	"openvos/internal/notification"
	"openvos/internal/report"
	"openvos/internal/telephony"
)

// Ensure 让首次启动和后续升级共用同一路径，避免并发启动重复建表或初始化密码。
func Ensure(db *gorm.DB) error {
	return db.Connection(func(conn *gorm.DB) error {
		// 固定同一条物理连接持有锁，每条语句使用独立的 GORM 查询状态。
		conn = conn.Session(&gorm.Session{NewDB: true})
		var locked int
		if err := conn.Raw("SELECT GET_LOCK('openvos.schema', 15)").Scan(&locked).Error; err != nil {
			return err
		}
		if locked != 1 {
			return errors.New("等待业务库初始化超时")
		}
		defer conn.Exec("SELECT RELEASE_LOCK('openvos.schema')")

		// 初始五张表含组合外键、INET6 和 CHECK 约束。保持已有列定义，只补缺列。
		for _, model := range []any{&account.Account{}, &telephony.Extension{}, &telephony.Trunk{}, &telephony.InboundRoute{}, &telephony.OutboundRoute{}} {
			if err := addColumns(conn, model); err != nil {
				return err
			}
		}
		if err := allowDynamicTrunks(conn); err != nil {
			return fmt.Errorf("中继动态注册字段迁移失败，%w", err)
		}
		if err := conn.AutoMigrate(&telephony.NumberMapping{}); err != nil {
			return fmt.Errorf("号码变换表迁移失败，%w", err)
		}
		if err := conn.AutoMigrate(&auth.Admin{}, &auth.LoginIP{}); err != nil {
			return fmt.Errorf("认证表迁移失败，%w", err)
		}
		if err := audit.Register(conn); err != nil {
			return fmt.Errorf("操作日志表迁移失败，%w", err)
		}
		if err := conn.AutoMigrate(&billing.RateGroup{}, &billing.Rate{}, &billing.CarrierAccount{}, &telephony.CallRecord{}, &billing.Recharge{}, &billing.CallDebit{}, &billing.CarrierDebit{}, &billing.MonthlyMinimumSettlement{}); err != nil {
			return fmt.Errorf("费率、呼叫记录与账务流水表迁移失败，%w", err)
		}
		if err := conn.AutoMigrate(&telephony.CallArchiveMonth{}, &telephony.CallArchiveLocation{}); err != nil {
			return fmt.Errorf("话单归档表迁移失败，%w", err)
		}
		if err := conn.AutoMigrate(&telephony.ReportMark{}, &report.Bucket{}, &report.Progress{}); err != nil {
			return fmt.Errorf("呼叫报表汇总表迁移失败，%w", err)
		}
		if err := notification.Register(conn); err != nil {
			return fmt.Errorf("通知配置迁移失败，%w", err)
		}
		var months []string
		if err := conn.Model(&telephony.CallArchiveMonth{}).Pluck("month", &months).Error; err != nil {
			return err
		}
		for _, month := range months {
			table, err := telephony.CallMonthTable(month)
			if err != nil {
				return err
			}
			target := conn.Table(table)
			model := &telephony.CallRecord{}
			if err := addColumns(target, model); err != nil {
				return err
			}
			m := target.Migrator()
			for _, index := range []string{"call_caller_period", "call_called_period", "call_trunk_ip_period", "call_connected_period",
				"call_account_code", "call_carrier_code"} {
				if m.HasIndex(model, index) {
					continue
				}
				if err := m.CreateIndex(model, index); err != nil {
					return fmt.Errorf("补充话单月表索引 %s.%s 失败，%w", table, index, err)
				}
			}
		}
		return auth.Initialize(conn)
	})
}

// 动态中继没有静态端点。NULL 保留原有固定来源唯一约束，避免构造虚假 IP。
func allowDynamicTrunks(db *gorm.DB) error {
	m := db.Migrator()
	model := &telephony.Trunk{}
	columns, err := m.ColumnTypes(model)
	if err != nil {
		return err
	}
	for _, col := range columns {
		switch col.Name() {
		case "source_ip", "source_port", "source_proto", "gateway_ip", "gateway_port", "gateway_proto":
			if nullable, ok := col.Nullable(); ok && !nullable {
				if err := m.AlterColumn(model, col.Name()); err != nil {
					return fmt.Errorf("%s: %w", col.Name(), err)
				}
			}
		}
	}
	return nil
}

func addColumns(db *gorm.DB, model any) error {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		return err
	}
	m := db.Migrator()
	columns, err := m.ColumnTypes(model)
	if err != nil {
		return fmt.Errorf("检查业务表 %s 失败，%w", stmt.Table, err)
	}
	existing := make(map[string]bool, len(columns))
	for _, column := range columns {
		existing[column.Name()] = true
	}
	for _, field := range stmt.Schema.Fields {
		if field.IgnoreMigration || field.DBName == "" || existing[field.DBName] {
			continue
		}
		if err := m.AddColumn(model, field.Name); err != nil {
			return fmt.Errorf("补充字段 %s.%s 失败，%w", stmt.Table, field.DBName, err)
		}
	}
	return nil
}
