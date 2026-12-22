package telephony

import (
	"net"
	"testing"
)

func TestProbeSourceHost(t *testing.T) {
	for _, tc := range []struct{ ip, want string }{
		{"127.0.0.1", "127.0.0.1"},
		{"::1", "[::1]"},
	} {
		t.Run(tc.ip, func(t *testing.T) {
			sock, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(tc.ip)})
			if err != nil && tc.ip == "::1" {
				t.Skipf("本机未启用 IPv6 回环：%v", err)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer sock.Close()
			peer := sock.LocalAddr().(*net.UDPAddr).AddrPort()
			if got := probeSourceHost(peer); got != tc.want {
				t.Fatalf("出口地址为 %q，预期 %q", got, tc.want)
			}
		})
	}
}
