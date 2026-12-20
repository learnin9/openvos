package serviceconfig

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"openvos/internal/validation"
)

const (
	mediaFile    = "rtpengine.conf"
	MaxMediaSize = 32 << 10
)

var interfaceName = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.:-]*$")

func checkMedia(content, control string) error {
	if len(content) > MaxMediaSize || !utf8.ValidString(content) {
		return validation.Error("配置须为不超过 32 KiB 的 UTF-8 文本")
	}
	sections := make(map[string]map[string]string)
	var settings map[string]string
	activeSection := false
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.ContainsFunc(line, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) || strings.ContainsRune(line, '\\') {
			return validation.Error(fmt.Sprintf("第 %d 行含有不支持的字符", i+1))
		}
		if line == "[rtpengine]" || line == "[rtpengine-testing]" {
			if sections[line] != nil {
				return validation.Error(fmt.Sprintf("第 %d 行重复定义配置段", i+1))
			}
			settings = make(map[string]string)
			sections[line] = settings
			activeSection = line == "[rtpengine]"
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || settings == nil || settings[key] != "" || !mediaValueAllowed(key, value, activeSection) {
			return validation.Error(fmt.Sprintf("第 %d 行的配置项或值超出网页编辑范围", i+1))
		}
		settings[key] = value
	}
	active := sections["[rtpengine]"]
	if active["interface"] == "" || active["listen-ng"] == "" {
		return validation.Error("[rtpengine] 需要 interface 和 listen-ng")
	}
	minimum, maximum := 30000, 40000
	if value := active["port-min"]; value != "" {
		minimum, _ = strconv.Atoi(value)
	}
	if value := active["port-max"]; value != "" {
		maximum, _ = strconv.Atoi(value)
	}
	if minimum >= maximum {
		return validation.Error("[rtpengine] 的 port-min 必须小于 port-max")
	}
	if control != "" {
		if err := checkMediaControl(control, active["listen-ng"]); err != nil {
			return err
		}
		return checkMediaBindings(active["interface"])
	}
	return nil
}

func checkMediaControl(control, listen string) error {
	expected, err := netip.ParseAddrPort(control)
	if err != nil {
		return validation.Error("请检查 [monitor] 的 rtpengine_ng")
	}
	for _, endpoint := range configList(listen) {
		host, port, _ := net.SplitHostPort(endpoint)
		if port != strconv.Itoa(int(expected.Port())) {
			continue
		}
		if host == "localhost" {
			return nil
		}
		if addr, err := netip.ParseAddr(host); err == nil && addr.Unmap() == expected.Addr().Unmap() {
			return nil
		}
	}
	return validation.Error("listen-ng 须包含 [monitor] 配置的 RTPengine 回环地址和端口")
}

func mediaValueAllowed(key, value string, active bool) bool {
	switch key {
	case "interface":
		return mediaInterfaceList(value)
	case "listen-ng", "listen-cli", "listen-http":
		if !active && key == "listen-ng" && integerInRange(value, 1, 65535) {
			return true
		}
		items := configList(value)
		for _, item := range items {
			host, port, err := net.SplitHostPort(item)
			addr, _ := netip.ParseAddr(host)
			if err != nil || (!addr.Unmap().IsLoopback() && host != "localhost") || !integerInRange(port, 1, 65535) {
				return false
			}
		}
		return len(items) > 0
	case "port-min", "port-max":
		return integerInRange(value, 1, 65535)
	case "table":
		return integerInRange(value, -1, 63)
	case "timeout", "silent-timeout", "final-timeout", "delete-delay", "offer-timeout":
		return integerInRange(value, 0, 2147483647)
	case "log-level":
		return integerInRange(value, 0, 7)
	case "tos":
		return integerInRange(value, 0, 255)
	case "num-threads":
		return integerInRange(value, -1, 256)
	case "no-fallback", "foreground", "log-stderr", "no-log-timestamps":
		return value == "true" || value == "false"
	case "recording-dir":
		return value == "/var/spool/rtpengine"
	case "recording-method":
		return value == "proc" || value == "pcap" || value == "all"
	case "nftables-chain", "nftables-base-chain":
		return interfaceName.MatchString(value)
	case "nftables-family":
		return value == "ip" || value == "ip6" || value == "ip4" || value == "ip,ip6" || value == "ip4,ip6"
	}
	return false
}

func mediaInterfaceList(value string) bool {
	items := configList(value)
	for _, item := range items {
		bind, label, advertised, announce := mediaInterfaceParts(item)
		if label != "" && !interfaceName.MatchString(label) {
			return false
		}
		addr, err := netip.ParseAddr(strings.Trim(bind, "[]"))
		if (err != nil && !interfaceName.MatchString(bind)) || addr.Zone() != "" {
			return false
		}
		if announce {
			target, err := netip.ParseAddr(strings.Trim(advertised, "[]"))
			if err != nil || target.Zone() != "" {
				return false
			}
		}
	}
	return len(items) > 0
}

func mediaInterfaceParts(item string) (bind, label, advertised string, announce bool) {
	bind, advertised, announce = strings.Cut(item, "!")
	if name, address, named := strings.Cut(bind, "/"); named {
		label, bind = name, address
	}
	return bind, label, advertised, announce
}

func checkMediaBindings(value string) error {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return validation.Error("无法读取当前节点的媒体网络地址")
	}
	locals := make(map[netip.Addr]bool)
	for _, address := range addresses {
		if host, _, ok := strings.Cut(address.String(), "/"); ok {
			if addr, err := netip.ParseAddr(host); err == nil {
				locals[addr.WithZone("").Unmap()] = true
			}
		}
	}
	for _, item := range configList(value) {
		bind, _, _, _ := mediaInterfaceParts(item)
		if bind == "any" {
			continue
		}
		if addr, err := netip.ParseAddr(strings.Trim(bind, "[]")); err == nil {
			if addr.IsUnspecified() || locals[addr.Unmap()] {
				continue
			}
		} else if _, err := net.InterfaceByName(bind); err == nil {
			continue
		}
		return validation.Error("interface 的绑定地址或网卡不存在于当前节点，请检查配置")
	}
	return nil
}

func configList(value string) []string {
	if value == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(value, ";"), ";")
}

func integerInRange(value string, minimum, maximum int) bool {
	n, err := strconv.Atoi(value)
	return err == nil && n >= minimum && n <= maximum
}
