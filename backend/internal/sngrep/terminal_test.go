package sngrep

import (
	"strings"
	"testing"
)

func TestFilter(t *testing.T) {
	for _, tc := range []struct{ raw, proto, host, port string }{
		{"sip:1001@127.0.0.2:5064;ob", "udp", "127.0.0.2", "5064"},
		{"sip:[2001:db8::2]:5082;transport=tcp", "tcp", "2001:db8::2", "5082"},
		{"sip:192.0.2.4", "udp", "192.0.2.4", "5060"},
	} {
		filter, err := contactFilter(tc.raw)
		if err != nil || !strings.Contains(filter, tc.proto+" and") {
			t.Fatal(tc, filter, err)
		}
		for _, dir := range []string{"src", "dst"} {
			if !strings.Contains(filter, dir+" "+tc.host+" and "+dir+" port "+tc.port) {
				t.Fatal(filter)
			}
		}
	}
	for _, uri := range []string{"", "sip:host.example:5060", "sip:0.0.0.0:5060", "sip:192.0.2.3:0", "sip:192.0.2.3:5060;transport=tls", "sip:192.0.2.3:5060;transport=udp or tcp"} {
		if _, err := contactFilter(uri); err == nil {
			t.Errorf("不应接受 %q", uri)
		}
	}
}

func TestKeys(t *testing.T) {
	for _, key := range []string{"Enter", "ArrowUp", "ArrowDown", "F1", "F3", "F4", "F5", "F6", "F7", "F9", "r", "p", "q", " ", "Ctrl+u", "/", "1"} {
		if keyCode(key) == "" {
			t.Errorf("常用热键 %q 不可用", key)
		}
	}
	for _, key := range []string{"", "S", "o", "O", "F10", "Ctrl+z", ";", "|", "\x1bOP", "\n", "text", "sh", "paste"} {
		if keyCode(key) != "" {
			t.Errorf("不应转发 %q", key)
		}
	}
	if keyCode("F2") != "d" || keyCode("F8") != "C" || keyCode("s") != "\x1b[23~" ||
		keyCode("t") != "\x1b[24~" || keyCode("T") != "\x1b[1;2P" {
		t.Fatal("功能键须映射到安全的查看键")
	}
}
