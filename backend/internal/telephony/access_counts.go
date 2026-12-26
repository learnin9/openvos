package telephony

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AccessCounts struct {
	Extensions           int64 `json:"extensions"`
	RegisteredExtensions int64 `json:"registeredExtensions"`
	RegisteredTrunks     int   `json:"registeredTrunks"`
	CustomerTrunks       int64 `json:"customerTrunks"`
	DynamicCustomers     int64 `json:"dynamicCustomers"`
	CarrierTrunks        int64 `json:"carrierTrunks"`
	DynamicCarriers      int64 `json:"dynamicCarriers"`
}

// 角色数量包含全部配置。注册数量与话机、中继列表一致，不把固定 IP 的 OPTIONS 应答视为注册。
func (counts *AccessCounts) Load(tx *gorm.DB, native string) error {
	table := clause.Table{Name: native + ".location"}
	if err := tx.Raw("SELECT COUNT(*), COALESCE(SUM("+registeredExtension+"), 0) FROM extensions e", table).
		Row().Scan(&counts.Extensions, &counts.RegisteredExtensions); err != nil {
		return err
	}
	if err := tx.Raw(`SELECT
		COUNT(CASE WHEN kind='customer' THEN 1 END),
		COUNT(CASE WHEN kind='customer' AND access_mode='dynamic' THEN 1 END),
		COUNT(CASE WHEN kind='carrier' THEN 1 END),
		COUNT(CASE WHEN kind='carrier' AND access_mode='dynamic' THEN 1 END)
		FROM trunks`).Row().Scan(&counts.CustomerTrunks, &counts.DynamicCustomers, &counts.CarrierTrunks, &counts.DynamicCarriers); err != nil {
		return err
	}
	// 双向关闭时列表显示已停用，旧注册位置可能尚未过期。
	locations, err := TrunkRegistrations(tx.Where("t.allow_send=1 OR t.allow_receive=1"), native)
	if err != nil {
		return err
	}
	counts.RegisteredTrunks = len(locations)
	return nil
}
