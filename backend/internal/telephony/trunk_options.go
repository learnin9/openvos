package telephony

import (
	"net/netip"

	"gorm.io/gorm"
)

func CarrierSourceAllowed(db *gorm.DB, ip string, port uint16, proto string) (bool, error) {
	var allowed bool
	err := db.Raw(`SELECT EXISTS(SELECT 1 FROM trunks
 WHERE source_ip=? AND source_port=? AND source_proto=? AND kind='carrier' AND (allow_receive=1 OR allow_send=1))`,
		ip, port, proto).Scan(&allowed).Error
	return allowed, err
}

func CarrierProbeTargets(db *gorm.DB) ([]string, error) {
	var rows []struct {
		IP    string
		Port  uint16
		Proto string
	}
	err := db.Table("trunks").Distinct("gateway_ip AS ip, gateway_port AS port, gateway_proto AS proto").
		Where("kind='carrier' AND allow_send=1").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	targets := make([]string, 0, len(rows))
	for _, row := range rows {
		if !endpoint(row.IP, row.Port, row.Proto) {
			continue
		}
		addr, _ := netip.ParseAddr(row.IP)
		targets = append(targets, TrunkOptionsURI(netip.AddrPortFrom(addr, row.Port), row.Proto))
	}
	return targets, nil
}

func TrunkOptionsURI(peer netip.AddrPort, proto string) string {
	peer = netip.AddrPortFrom(peer.Addr().Unmap(), peer.Port())
	return "sip:" + peer.String() + ";transport=" + proto
}
