package telephony

import "testing"

func TestEndpoint(t *testing.T) {
	for _, tc := range []struct {
		ip    string
		port  uint16
		proto string
		valid bool
	}{
		{"192.0.2.1", 5060, "udp", true}, {"2001:db8::1", 5061, "tcp", true},
		{"example.org", 5060, "udp", false}, {"0.0.0.0", 5060, "udp", false},
		{"::1", 0, "udp", false}, {"192.0.2.1", 5060, "sctp", false},
	} {
		if endpoint(tc.ip, tc.port, tc.proto) != tc.valid {
			t.Errorf("endpoint %v", tc)
		}
	}
}

func TestNumberAndDomain(t *testing.T) {
	if !digits.MatchString("00100") || digits.MatchString("+100") || digits.MatchString("1.2") {
		t.Fatal("数字格式校验失败")
	}
	if !domainPattern.MatchString("sip.example.test") || domainPattern.MatchString("sip..test") || domainPattern.MatchString("sip/abc") {
		t.Fatal("域名格式校验失败")
	}
}
