// Package sngrep 为单个信令对端生成抓取条件，终端仅接受约定的查看操作。
package sngrep

import (
	"fmt"
	"net/netip"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/telephony"
	"openvos/internal/validation"
)

type Target struct {
	Label  string
	filter string
}

// 按同一端的地址和端口成对匹配，避免把共享 IP 下其他端口的会话带入终端。
func endpoint(ip string, port uint16, proto string) (string, error) {
	addr, err := netip.ParseAddr(ip)
	addr = addr.Unmap()
	if err != nil || addr.Zone() != "" || addr.IsMulticast() || addr.IsUnspecified() || port == 0 ||
		(proto != "udp" && proto != "tcp") {
		return "", validation.Error("信令对端的 IP、端口或协议无效")
	}
	return fmt.Sprintf("(%s and ((src %s and src port %d) or (dst %s and dst port %d)))",
		proto, addr, port, addr, port), nil
}

func contactFilter(uri string) (string, error) {
	const invalid = validation.Error("话机注册地址无效，请重新注册后再试")
	uri, ok := strings.CutPrefix(strings.TrimSpace(uri), "sip:")
	if !ok {
		return "", invalid
	}
	if _, host, found := strings.Cut(uri, "@"); found {
		uri = host
	}
	parts := strings.Split(uri, ";")
	proto := "udp"
	for _, part := range parts[1:] {
		if value, found := strings.CutPrefix(strings.ToLower(part), "transport="); found {
			proto = value
		}
	}
	peer, err := netip.ParseAddrPort(parts[0])
	if err != nil {
		addr, parseErr := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(parts[0], "["), "]"))
		if parseErr != nil {
			return "", invalid
		}
		peer = netip.AddrPortFrom(addr, 5060)
	}
	return endpoint(peer.Addr().String(), peer.Port(), proto)
}

func Resolve(db *gorm.DB, native, kind string, id uint64) (Target, error) {
	switch kind {
	case "carrier", "customer":
		var t telephony.Trunk
		if err := db.Where("kind = ?", kind).Take(&t, id).Error; err != nil {
			return Target{}, err
		}
		if t.AccessMode == "dynamic" {
			reg, err := telephony.RegisteredTarget(db, native, t.ID, t.RegistrationKey)
			if err != nil {
				if err == gorm.ErrRecordNotFound {
					return Target{}, validation.Error("中继未注册或已离线，请刷新后重试")
				}
				return Target{}, err
			}
			filter, err := endpoint(reg.IP, reg.Port, reg.Proto)
			return Target{Label: t.Code, filter: filter}, err
		}
		src, err := endpoint(t.SourceIP, t.SourcePort, t.SourceProto)
		if err != nil {
			return Target{}, err
		}
		dst, err := endpoint(t.GatewayIP, t.GatewayPort, t.GatewayProto)
		if err != nil {
			return Target{}, err
		}
		if dst != src {
			src += " or " + dst
		}
		return Target{Label: t.Code, filter: src}, nil
	case "extension":
		var loc struct{ Username, Domain, URI string }
		table := clause.Table{Name: native + ".location"}
		result := db.Raw(`SELECT e.username, e.domain, COALESCE(NULLIF(l.received,''),l.contact) AS uri
			FROM extensions e JOIN ? AS l ON l.username=e.username AND l.domain=e.domain
			WHERE e.id=? AND l.expires>UNIX_TIMESTAMP() ORDER BY l.expires DESC LIMIT 1`, table, id).Scan(&loc)
		if result.Error != nil {
			return Target{}, result.Error
		}
		if result.RowsAffected == 0 {
			return Target{}, validation.Error("话机未注册或已离线，请刷新后重试")
		}
		filter, err := contactFilter(loc.URI)
		return Target{Label: loc.Username + "@" + loc.Domain, filter: filter}, err
	default:
		return Target{}, validation.Error("请选择一个中继或话机")
	}
}
