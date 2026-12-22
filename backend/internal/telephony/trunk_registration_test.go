package telephony

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
)

func TestTrunkAccessModes(t *testing.T) {
	fixed := TrunkInput{Trunk: Trunk{Kind: "carrier", Code: "GW", SourceIP: "192.0.2.1", SourcePort: 5060,
		SourceProto: "udp", GatewayIP: "192.0.2.2", GatewayPort: 5060, GatewayProto: "tcp"}}
	if err := fixed.validate(); err != nil || fixed.AccessMode != "fixed" {
		t.Fatalf("旧请求没有保留固定接入方式，%v", err)
	}
	dynamic := TrunkInput{Trunk: Trunk{Kind: "carrier", Code: "FXO", AccessMode: "dynamic",
		RegisterUser: "gw-01", RegisterDomain: " SIP.TEST ", RegistrationKey: "internal-only"}, Password: "sample-not-saved"}
	if err := dynamic.validate(); err != nil || dynamic.RegisterDomain != "sip.test" {
		t.Fatalf("动态中继校验失败，%v", err)
	}
	for _, mutate := range []func(*TrunkInput){
		func(t *TrunkInput) { t.AccessMode = "other" },
		func(t *TrunkInput) { t.RegisterUser = "gw|01" },
		func(t *TrunkInput) { t.RegisterDomain = "wrong..test" },
		func(t *TrunkInput) { t.Password = "short" },
		func(t *TrunkInput) { t.Kind = "customer" },
		func(t *TrunkInput) { t.SourceIP = "192.0.2.8" },
	} {
		input := dynamic
		mutate(&input)
		if err := input.validate(); err == nil {
			t.Fatal("错误的动态中继配置不应通过校验")
		}
	}
	data, err := json.Marshal(dynamic.Trunk)
	if err != nil || strings.Contains(string(data), "internal-only") || strings.Contains(string(data), "password") {
		t.Fatal("中继查询不得包含密码或内部注册标记")
	}
}

func TestRegistrationPeer(t *testing.T) {
	for _, tc := range []struct{ uri, addr, transport string }{
		{"sip:192.0.2.19:41253", "192.0.2.19:41253", "udp"},
		{"sip:192.0.2.19:41253;transport=UDP", "192.0.2.19:41253", "udp"},
		{"sip:[2001:db8::12]:41332;transport=TCP", "[2001:db8::12]:41332", "tcp"},
		{"sip:[::ffff:192.0.2.19]:1234", "192.0.2.19:1234", "udp"},
	} {
		peer, proto, ok := registrationPeer(tc.uri)
		if !ok || peer != netip.MustParseAddrPort(tc.addr) || proto != tc.transport {
			t.Fatalf("%s 应解析为 %s %s，得到 %v %s", tc.uri, tc.addr, tc.transport, peer, proto)
		}
	}
	for _, uri := range []string{"", "sip:gw@192.0.2.1:5060", "sip:example.com:5060", "sip:0.0.0.0:5060",
		"sip:192.0.2.1:0", "sip:192.0.2.1:5060;transport=tls", "sip:192.0.2.1:5060;transport=tcp;lr"} {
		if _, _, ok := registrationPeer(uri); ok {
			t.Fatalf("不应接受无效的实际来源 %q", uri)
		}
	}
}
