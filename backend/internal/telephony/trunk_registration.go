package telephony

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/netip"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/billing"
	"openvos/internal/opensips"
	"openvos/internal/validation"
)

// 订户与中继在同一事务变更。随机标记随凭据轮换，旧 Contact 即使尚未过期也不能继续送话。
func (t *TrunkInput) syncRegistration(tx *gorm.DB, old Trunk) error {
	t.RegistrationKey = ""
	if t.AccessMode != "dynamic" {
		if t.OpenSIPSDatabase != "" {
			ip, err := netip.ParseAddr(t.SourceIP)
			if err != nil {
				return err
			}
			peer := netip.AddrPortFrom(ip.Unmap(), t.SourcePort)
			_, err = RegisteredSource(tx, t.OpenSIPSDatabase, peer, t.SourceProto)
			if err == nil {
				return validation.Error("该来源已有动态中继注册，请先注销或等待过期")
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		if old.AccessMode == "dynamic" {
			return opensips.RemoveSubscriber(tx, t.OpenSIPSDatabase, old.RegisterUser, old.RegisterDomain)
		}
		return nil
	}
	same := old.AccessMode == "dynamic" && t.RegisterUser == old.RegisterUser && t.RegisterDomain == old.RegisterDomain
	if t.Password == "" {
		if !same || old.Kind != t.Kind || accountID(t.AccountID) != accountID(old.AccountID) {
			return validation.Error("首次动态注册或更换账号、域名、角色、归属时须填写新注册密码")
		}
		t.RegistrationKey = old.RegistrationKey
		return nil
	}
	if !same {
		if err := opensips.CheckUnregistered(tx, t.OpenSIPSDatabase, t.RegisterUser, t.RegisterDomain); err != nil {
			if errors.Is(err, opensips.ErrRegistered) {
				return validation.Error("该账号仍有有效注册，请先注销或等待过期")
			}
			return err
		}
	}
	var key [16]byte
	rand.Read(key[:])
	t.RegistrationKey = hex.EncodeToString(key[:])
	if old.AccessMode != "dynamic" {
		return opensips.AddSubscriber(tx, t.OpenSIPSDatabase, t.RegisterUser, t.RegisterDomain, t.Password)
	}
	return opensips.UpdateSubscriber(tx, t.OpenSIPSDatabase, old.RegisterUser, old.RegisterDomain, t.RegisterUser, t.RegisterDomain, t.Password)
}

type TrunkRegistration struct {
	TrunkID      uint64 `json:"-"`
	IP           string `json:"ip"`
	Port         uint16 `json:"port"`
	Proto        string `json:"proto"`
	RegisteredAt int64  `json:"registeredAt"`
	ExpiresAt    int64  `json:"expiresAt"`
}

// 强制由 nathelper 写入 received。绝不使用对方在 Contact 自报的主机和端口。
func registered(db *gorm.DB, native string) *gorm.DB {
	return db.Table("trunks AS t").Joins(`JOIN ? AS l ON l.username=t.register_user AND l.domain=t.register_domain
		AND l.attr=t.registration_key AND l.expires>UNIX_TIMESTAMP()`, clause.Table{Name: native + ".location"}).
		Where("t.access_mode='dynamic' AND t.registration_key<>'' AND l.received<>''")
}

func registrationPeer(received string) (netip.AddrPort, string, bool) {
	addr, ok := strings.CutPrefix(strings.ToLower(received), "sip:")
	host, transport, hasTransport := strings.Cut(addr, ";")
	proto := "udp"
	if hasTransport {
		var found bool
		proto, found = strings.CutPrefix(transport, "transport=")
		if !found {
			return netip.AddrPort{}, "", false
		}
	}
	peer, err := netip.ParseAddrPort(host)
	if !ok || err != nil || !endpoint(peer.Addr().String(), peer.Port(), proto) {
		return netip.AddrPort{}, "", false
	}
	return netip.AddrPortFrom(peer.Addr().Unmap(), peer.Port()), proto, true
}

func TrunkRegistrations(db *gorm.DB, native string) (map[uint64]TrunkRegistration, error) {
	var rows []struct {
		TrunkRegistration
		Received string
	}
	err := registered(db, native).Select("t.id AS trunk_id,l.received,UNIX_TIMESTAMP(l.last_modified) AS registered_at,l.expires AS expires_at").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	result := make(map[uint64]TrunkRegistration, len(rows))
	for _, row := range rows {
		peer, proto, ok := registrationPeer(row.Received)
		if ok {
			row.IP, row.Port, row.Proto = peer.Addr().String(), peer.Port(), proto
			result[row.TrunkID] = row.TrunkRegistration
		}
	}
	return result, nil
}

func RegisteredTarget(db *gorm.DB, native string, id uint64, key string) (TrunkRegistration, error) {
	var rows []string
	err := registered(db, native).Where("t.id=? AND t.registration_key=?", id, key).Limit(2).Pluck("l.received", &rows).Error
	if err != nil {
		return TrunkRegistration{}, err
	}
	if len(rows) == 1 {
		if peer, proto, ok := registrationPeer(rows[0]); ok {
			return TrunkRegistration{TrunkID: id, IP: peer.Addr().String(), Port: peer.Port(), Proto: proto}, nil
		}
	}
	return TrunkRegistration{}, gorm.ErrRecordNotFound
}

// 先按实际来源选择挑战域，INVITE Digest 成功后须使用相同的注册标记复核。
func RegisteredSource(db *gorm.DB, native string, peer netip.AddrPort, proto string) (Trunk, error) {
	uris := []string{TrunkOptionsURI(peer, proto)}
	if proto == "udp" {
		uris = append(uris, "sip:"+peer.String())
	}
	var rows []Trunk
	err := registered(db, native).Select("t.*").Where("LOWER(l.received) IN ?", uris).Limit(2).Find(&rows).Error
	if err != nil {
		return Trunk{}, err
	}
	if len(rows) != 1 {
		return Trunk{}, gorm.ErrRecordNotFound
	}
	return rows[0], nil
}

func RegistrationKey(db *gorm.DB, native, user, domain string, peer netip.AddrPort, proto string) (string, error) {
	if !registerUser.MatchString(user) || len(domain) > 64 || !domainPattern.MatchString(domain) {
		return "", gorm.ErrRecordNotFound
	}
	if digits.MatchString(user) {
		allowed, err := opensips.RegistrationAllowed(db, user, domain)
		if err != nil || allowed {
			return "ok", err
		}
	}
	var t Trunk
	err := db.Table("trunks AS t").Select("t.*").Joins("LEFT JOIN accounts a ON a.id=t.account_id").
		Where("t.access_mode='dynamic' AND BINARY t.register_user=? AND t.register_domain=? AND (t.allow_send=1 OR t.allow_receive=1)", user, domain).
		Where("(t.kind='carrier' OR (a.enabled=1 AND a.closed=0 AND " + billing.MonthlyMinimumAllowsService("a") + "))").Take(&t).Error
	if err != nil {
		return "", err
	}
	// 同一来源不能同时享有固定 IP 免鉴权和动态中继权限。
	if _, err := SourceTrunk(db, peer, proto); !errors.Is(err, gorm.ErrRecordNotFound) {
		if err != nil {
			return "", err
		}
		return "", gorm.ErrRecordNotFound
	}
	other, err := RegisteredSource(db, native, peer, proto)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	if other.ID != 0 && other.ID != t.ID {
		return "", gorm.ErrRecordNotFound
	}
	return t.RegistrationKey, nil
}

type TrunkAuth struct {
	Native string
	Key    string
}

func (a TrunkAuth) source(db *gorm.DB, peer netip.AddrPort, proto string) (Trunk, error) {
	if a.Key == "" {
		return SourceTrunk(db, peer, proto)
	}
	t, err := RegisteredSource(db, a.Native, peer, proto)
	if err == nil && t.RegistrationKey != a.Key {
		return Trunk{}, gorm.ErrRecordNotFound
	}
	return t, err
}
