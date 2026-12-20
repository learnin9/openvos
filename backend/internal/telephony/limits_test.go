package telephony

import "testing"

// 呼入目标的种类决定 writeLimitedRoute 用 t（中继）还是 e（话机）作端点前缀，
// 限流端点以本测试固化的目标选择为准。
func TestInboundTargetURI(t *testing.T) {
	for _, tc := range []struct {
		name, wantKind, wantURI string
		target                  InboundTarget
		did                     string
	}{
		{
			name: "命中数字话机", did: "010123",
			target: InboundTarget{Username: "1001", Domain: "sip.example.com"},
			wantKind: "phone", wantURI: "sip:1001@sip.example.com",
		},
		{
			name: "命中客户中继", did: "010123",
			target: InboundTarget{GatewayIP: "192.0.2.1", GatewayPort: 5060, GatewayProto: "udp"},
			wantKind: "trunk", wantURI: "sip:010123@192.0.2.1:5060;transport=udp",
		},
		{
			name: "IPv6客户中继", did: "010123",
			target: InboundTarget{GatewayIP: "2001:db8::1", GatewayPort: 5061, GatewayProto: "tcp"},
			wantKind: "trunk", wantURI: "sip:010123@[2001:db8::1]:5061;transport=tcp",
		},
		{
			name: "非数字话机号码不作为目标", did: "010123",
			target: InboundTarget{Username: "abc", Domain: "sip.example.com"},
			wantKind: "", wantURI: "",
		},
		{
			name: "非法网关地址不生成目标URI", did: "010123",
			target: InboundTarget{GatewayIP: "example.org", GatewayPort: 5060, GatewayProto: "udp"},
			wantKind: "trunk", wantURI: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind, uri := tc.target.URI(tc.did)
			if kind != tc.wantKind || uri != tc.wantURI {
				t.Fatalf("目标选择错误，得到 (%q, %q)，要求 (%q, %q)", kind, uri, tc.wantKind, tc.wantURI)
			}
		})
	}
}
