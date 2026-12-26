package serviceconfig

import (
	"strings"
	"testing"
)

func TestOpenSIPSMemoryUnit(t *testing.T) {
	unit := "ExecStart={ path=/usr/sbin/opensips ; argv[]=/usr/sbin/opensips -P /run/opensips/opensips.pid -f /etc/opensips/opensips.cfg -m $S_MEMORY -M $P_MEMORY $OPTIONS ; ignore_errors=no ; }\n" +
		"EnvironmentFiles=/etc/default/opensips (ignore_errors=yes)\nUnsetEnvironment=\n"
	if err := validateMemoryUnit(unit); err != nil {
		t.Fatal(err)
	}
	for _, alternative := range []string{
		strings.Replace(unit, "-m $S_MEMORY", "-m 64", 1),
		strings.Replace(unit, "-M $P_MEMORY", "-M $OTHER", 1),
		strings.Replace(unit, "$OPTIONS ;", "$OPTIONS -m256 ;", 1),
		strings.Replace(unit, "UnsetEnvironment=\n", "UnsetEnvironment=P_MEMORY\n", 1),
		unit + "EnvironmentFiles=/etc/default/other (ignore_errors=no)\n",
	} {
		if err := validateMemoryUnit(alternative); err == nil {
			t.Errorf("应拒绝内存参数被替换的服务单元 %q", alternative)
		}
	}
}
