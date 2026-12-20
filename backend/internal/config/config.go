package config

import (
	"bytes"
	"errors"
	"math"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	NotificationKeyFile string `toml:"-"`
	OpenSIPSConfig      struct {
		Enabled bool
	} `toml:"opensips_config"`
	RTPengineConfig struct {
		Enabled bool
	} `toml:"rtpengine_config"`
	Monitor struct {
		OpenSIPSSocket string `toml:"opensips_socket"`
		RTPengineNG    string `toml:"rtpengine_ng"`
	}
	Admin struct {
		ListenHost     string `toml:"listen_host"`
		Port           uint16
		TrustedProxies []string `toml:"trusted_proxies"`
		ProxyIPHeader  string   `toml:"proxy_ip_header"`
		SecureCookie   bool     `toml:"secure_cookie"`
	}
	Database struct {
		Address                string
		User                   string
		Password               string
		Name                   string
		OpenSIPSName           string `toml:"opensips_name"`
		MaxOpenConns           int    `toml:"max_open_conns"`
		MaxIdleConns           int    `toml:"max_idle_conns"`
		ConnMaxLifetimeSeconds int64  `toml:"conn_max_lifetime_seconds"`
		ConnMaxIdleTimeSeconds int64  `toml:"conn_max_idle_time_seconds"`
	}
	Log struct {
		File       string
		Level      string
		MaxSize    int `toml:"max_size_mb"`
		MaxBackups int `toml:"max_backups"`
		MaxAge     int `toml:"max_age_days"`
		Compress   bool
	}
}

var databaseName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

func (c Config) AdminAddress() string {
	return net.JoinHostPort(c.Admin.ListenHost, strconv.Itoa(int(c.Admin.Port)))
}

func Load(path string) (Config, error) {
	var c Config
	c.NotificationKeyFile = filepath.Join(filepath.Dir(path), "openvos-notify.key")
	c.Monitor.OpenSIPSSocket = "/run/opensips/openvos-mi.sock"
	c.Monitor.RTPengineNG = "127.0.0.1:2223"
	c.Database.Name = "openvos"
	c.Database.OpenSIPSName = "opensips"
	c.Database.MaxOpenConns = 24
	c.Database.MaxIdleConns = 6
	c.Database.ConnMaxLifetimeSeconds = 300
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err = toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&c); err != nil {
		return c, errors.New("TOML 格式或配置项错误")
	}
	if c.Admin.Port == 0 {
		return c, errors.New("请配置管理端口")
	}
	if !filepath.IsAbs(c.Monitor.OpenSIPSSocket) && !strings.HasPrefix(c.Monitor.OpenSIPSSocket, "/") {
		return c, errors.New("[monitor] 的 opensips_socket 须为 Unix 套接字绝对路径")
	}
	media, err := netip.ParseAddrPort(c.Monitor.RTPengineNG)
	if err != nil || !media.Addr().Unmap().IsLoopback() || media.Port() == 0 {
		return c, errors.New("[monitor] 的 rtpengine_ng 须为回环 IP 和端口")
	}
	if c.Admin.ListenHost != "" {
		if _, err := netip.ParseAddr(c.Admin.ListenHost); err != nil {
			return c, errors.New("[admin] 的 listen_host 请留空或填写 IP 地址")
		}
	}
	for _, proxy := range c.Admin.TrustedProxies {
		addr, err := netip.ParseAddr(proxy)
		if err == nil && addr.Zone() == "" {
			continue
		}
		if p, err := netip.ParsePrefix(proxy); err != nil || p.Bits() == 0 {
			return c, errors.New("请配置明确可信的代理地址或网段")
		}
	}
	switch c.Admin.ProxyIPHeader {
	case "", "X-Forwarded-For", "X-Real-IP":
	default:
		return c, errors.New("[admin] 的 proxy_ip_header 请填写 X-Forwarded-For 或 X-Real-IP")
	}
	if strings.TrimSpace(c.Database.Address) == "" {
		return c, errors.New("请填写 [database] 的 address")
	}
	if strings.TrimSpace(c.Database.User) == "" {
		return c, errors.New("请填写 [database] 的 user")
	}
	if c.Database.Password == "" {
		return c, errors.New("请填写 [database] 的 password")
	}
	if !databaseName.MatchString(c.Database.Name) || !databaseName.MatchString(c.Database.OpenSIPSName) {
		return c, errors.New("[database] 的 name 和 opensips_name 须为 1 至 64 个字母、数字或下划线，开头须为字母或下划线")
	}
	if strings.EqualFold(c.Database.Name, c.Database.OpenSIPSName) {
		return c, errors.New("[database] 的 name 和 opensips_name 须指向不同的库")
	}
	if c.Database.MaxOpenConns < 1 || c.Database.MaxIdleConns < 0 || c.Database.MaxIdleConns > c.Database.MaxOpenConns {
		return c, errors.New("[database] 的 max_open_conns 须为正数，max_idle_conns 须介于 0 和 max_open_conns 之间")
	}
	const maxDurationSeconds = math.MaxInt64 / int64(time.Second)
	for _, seconds := range []int64{c.Database.ConnMaxLifetimeSeconds, c.Database.ConnMaxIdleTimeSeconds} {
		if seconds < 0 || seconds > maxDurationSeconds {
			return c, errors.New("[database] 的 conn_max_lifetime_seconds 和 conn_max_idle_time_seconds 超出可用范围")
		}
	}
	if c.Log.File == "" || c.Log.MaxSize <= 0 || c.Log.MaxAge <= 0 || c.Log.MaxBackups <= 0 {
		return c, errors.New("请配置日志路径和正数轮转参数")
	}
	return c, nil
}
