package telephony

import (
	"net/netip"
	"regexp"

	"gorm.io/gorm"

	"openvos/internal/validation"
)

type Trunk struct {
	ID           uint64  `json:"id,string"`
	Code         string  `json:"code"`
	Kind         string  `json:"kind"`
	AccountID    *uint64 `json:"accountId,string"`
	SourceIP     string  `json:"sourceIp" gorm:"type:inet6"`
	SourcePort   uint16  `json:"sourcePort"`
	SourceProto  string  `json:"sourceProto"`
	GatewayIP    string  `json:"gatewayIp" gorm:"type:inet6"`
	GatewayPort  uint16  `json:"gatewayPort"`
	GatewayProto string  `json:"gatewayProto"`
	AllowReceive bool    `json:"allowReceive"`
	AllowSend    bool    `json:"allowSend"`
}

var trunkCode = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,32}$`)

func endpoint(ip string, port uint16, proto string) bool {
	addr, err := netip.ParseAddr(ip)
	addr = addr.Unmap()
	return err == nil && addr.Zone() == "" && !addr.IsUnspecified() && !addr.IsMulticast() &&
		port > 0 && (proto == "udp" || proto == "tcp")
}

func (t *Trunk) Create(db *gorm.DB) error {
	customer := t.Kind == "customer" && t.AccountID != nil && *t.AccountID > 0
	carrier := t.Kind == "carrier" && t.AccountID == nil
	if !trunkCode.MatchString(t.Code) || !(customer || carrier) {
		return validation.Error("请检查中继编码和角色，只有客户中继需要绑定账户")
	}
	if !endpoint(t.SourceIP, t.SourcePort, t.SourceProto) || !endpoint(t.GatewayIP, t.GatewayPort, t.GatewayProto) {
		return validation.Error("请检查来源和送话的 IP、端口、协议")
	}
	t.ID = 0
	return db.Create(t).Error
}

// MariaDB INET6 会把 IPv4 返回为 ::ffff: 前缀的映射地址。
func (t *Trunk) AfterFind(_ *gorm.DB) error {
	for _, field := range []*string{&t.SourceIP, &t.GatewayIP} {
		addr, err := netip.ParseAddr(*field)
		if err != nil {
			return err
		}
		*field = addr.Unmap().String()
	}
	return nil
}
