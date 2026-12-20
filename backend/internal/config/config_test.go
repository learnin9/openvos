package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	data := example
	valid := strings.ReplaceAll(string(data), `password = ""`, `password = "temporary-test-pass"`)
	legacy := strings.NewReplacer(
		`name = "openvos"`, "", `opensips_name = "opensips"`, "",
		"max_open_conns = 24", "", "max_idle_conns = 6", "",
		"conn_max_lifetime_seconds = 300", "", "conn_max_idle_time_seconds = 0", "",
		`proxy_ip_header = "X-Forwarded-For"`, "",
	).Replace(valid)
	for _, tc := range []struct {
		source string
		ok     bool
	}{
		{string(data), false},
		{valid, true},
		{legacy, true},
		{strings.Replace(valid, `"X-Forwarded-For"`, `"X-Real-IP"`, 1), true},
		{strings.Replace(valid, `"X-Forwarded-For"`, `"User-Agent"`, 1), false},
		{strings.Replace(valid, `user = "openvos"`, `user = "root"`, 1), true},
		{strings.Replace(valid, `user = "openvos"`, `user = ""`, 1), false},
		{strings.Replace(valid, `name = "openvos"`, `name = "bad.schema"`, 1), false},
		{strings.Replace(valid, `name = "openvos"`, `name = "OpenSIPS"`, 1), false},
		{strings.Replace(valid, "max_idle_conns = 6", "max_idle_conns = 25", 1), false},
		{strings.Replace(valid, "max_open_conns = 24", "max_open_conns = 0", 1), false},
		{strings.Replace(valid, "conn_max_idle_time_seconds = 0", "conn_max_idle_time_seconds = -1", 1), false},
		{valid + "\nunknown = 1", false},
	} {
		path := filepath.Join(t.TempDir(), "openvos.toml")
		if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if (err == nil) != tc.ok {
			t.Fatalf("配置校验结果异常 %v", err)
		}
		if tc.ok && (c.Admin.Port != 8080 || c.Log.MaxSize != 50 || !c.Log.Compress) {
			t.Fatal("TOML 字段映射错误")
		}
		if tc.ok && c.AdminAddress() != ":8080" {
			t.Fatal("默认管理地址应监听所有网卡")
		}
		if tc.ok && (c.Database.Name != "openvos" || c.Database.OpenSIPSName != "opensips") {
			t.Fatal("业务库或原生库默认名称错误")
		}
		if tc.ok && (c.Database.MaxOpenConns != 24 || c.Database.MaxIdleConns != 6 ||
			c.Database.ConnMaxLifetimeSeconds != 300 || c.Database.ConnMaxIdleTimeSeconds != 0) {
			t.Fatal("数据库连接池默认值错误")
		}
	}
}

func TestAdminAddress(t *testing.T) {
	var c Config
	c.Admin.Port = 8080
	c.Admin.ListenHost = "::1"
	if got := c.AdminAddress(); got != "[::1]:8080" {
		t.Fatalf("IPv6 监听地址不正确，实际为 %q", got)
	}
	c.Admin.ListenHost = "127.0.0.1"
	if got := c.AdminAddress(); got != "127.0.0.1:8080" {
		t.Fatalf("回环监听地址不正确，实际为 %q", got)
	}
}

func TestLoadOrCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.toml")
	if _, err := LoadOrCreate(path); err == nil || !strings.Contains(err.Error(), "已生成配置文件") {
		t.Fatalf("首次启动应生成模板并提示填写，实际错误为 %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(example) {
		t.Fatal("生成的文件与模板内容不一致")
	}

	edited := strings.Replace(string(data), `password = ""`, `password = "temporary-test-pass"`, 1)
	if err := os.WriteFile(path, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadOrCreate(path)
	if err != nil || cfg.Database.Password != "temporary-test-pass" {
		t.Fatal("重启应读取用户填写的配置")
	}
}
