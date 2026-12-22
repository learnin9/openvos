package telephony

import (
	"net"
	"net/netip"

	"gorm.io/gorm"
)

// SourceTrunk 与数据库唯一键一致，禁止仅凭主叫号码识别中继。
func SourceTrunk(db *gorm.DB, peer netip.AddrPort, proto string) (Trunk, error) {
	var t Trunk
	err := db.Where("access_mode='fixed' AND source_ip=? AND source_port=? AND source_proto=?", peer.Addr().Unmap().String(), peer.Port(), proto).Take(&t).Error
	return t, err
}

func (t Trunk) AllowsOutbound() bool {
	return t.Kind == "customer" && t.AccountID != nil && t.AllowReceive && t.Plan != nil && t.Plan.CustomerOutbound
}

func CarrierProbeTargets(db *gorm.DB, withSource bool) ([]string, error) {
	var rows []struct {
		IP    string
		Port  uint16
		Proto string
	}
	err := db.Table("trunks").Distinct("gateway_ip AS ip, gateway_port AS port, gateway_proto AS proto").
		Where("kind='carrier' AND allow_send=1 AND access_mode='fixed'").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	targets := make([]string, 0, len(rows))
	for _, row := range rows {
		if !endpoint(row.IP, row.Port, row.Proto) {
			continue
		}
		addr, _ := netip.ParseAddr(row.IP)
		peer := netip.AddrPortFrom(addr.Unmap(), row.Port)
		target := TrunkOptionsURI(peer, row.Proto)
		if withSource {
			target += "~" + probeSourceHost(peer)
		}
		targets = append(targets, target)
	}
	return targets, nil
}

// 仅向内核查询到该对端的出口地址。UDP connect 不发送数据，TCP 探测也不额外建连。
func probeSourceHost(peer netip.AddrPort) string {
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(peer))
	if err != nil {
		return ""
	}
	defer conn.Close()
	addr := conn.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
	if !addr.IsValid() || addr.IsUnspecified() || addr.Zone() != "" {
		return ""
	}
	if addr.Is6() {
		return "[" + addr.String() + "]"
	}
	return addr.String()
}

func TrunkOptionsURI(peer netip.AddrPort, proto string) string {
	peer = netip.AddrPortFrom(peer.Addr().Unmap(), peer.Port())
	return "sip:" + peer.String() + ";transport=" + proto
}
