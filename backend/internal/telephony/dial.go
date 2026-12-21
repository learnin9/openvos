package telephony

import (
	"regexp"
	"strconv"
	"strings"

	"openvos/internal/validation"
)

// DialPlan 分别配置从设备收到和向设备送出的号码。空规则原样通过。
type DialPlan struct {
	InCaller         string `json:"inCaller,omitempty"`
	InCalled         string `json:"inCalled,omitempty"`
	OutCaller        string `json:"outCaller,omitempty"`
	OutCalled        string `json:"outCalled,omitempty"`
	CustomerOutbound bool   `json:"customerOutbound,omitempty"`
	MapCaller        bool   `json:"mapCaller,omitempty"`
	BillExtension    bool   `json:"billExtension,omitempty"`
	UseExtension     bool   `json:"useExtension,omitempty"`
	MapCalled        bool   `json:"mapCalled,omitempty"`
	CostAfter        bool   `json:"costAfter,omitempty"`
}

func (p *DialPlan) validate(kind string) error {
	if p == nil {
		return nil
	}
	if kind != "customer" && (p.CustomerOutbound || p.MapCaller || p.BillExtension || p.UseExtension) ||
		kind != "carrier" && (p.MapCalled || p.CostAfter) ||
		kind == "phone" && (p.OutCaller != "" || p.OutCalled != "") {
		return validation.Error("号码设置与设备类型不符")
	}
	if (p.BillExtension || p.UseExtension) && !p.MapCaller {
		return validation.Error("使用映射话机计费或配置前请开启主叫号码变换")
	}
	for _, raw := range []string{p.InCaller, p.InCalled, p.OutCaller, p.OutCalled} {
		if _, err := parseRules(raw); err != nil {
			return err
		}
	}
	return nil
}

type dialRule struct {
	prefix, replacement string
	whole               bool
	op                  string
	length              int
}

var dialPattern = regexp.MustCompile(`^([0-9?]{0,64})(\*|[LEG][0-9]{1,2})?:([0-9$]{0,64})(\*?)$`)

func parseRules(raw string) ([]dialRule, error) {
	if len(raw) > 1536 {
		return nil, validation.Error("每组拨号规则最多 1536 字节")
	}
	var rules []dialRule
	seen := make(map[string]bool)
	for i, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		invalid := validation.Error("第" + strconv.Itoa(i+1) + "行拨号规则无效或重复，请使用 原始前缀:目标前缀")
		m := dialPattern.FindStringSubmatch(line)
		if m == nil || m[1] == "" && m[2] != "*" {
			return nil, invalid
		}
		key, _, _ := strings.Cut(line, ":")
		if seen[key] {
			return nil, invalid
		}
		seen[key] = true
		r := dialRule{prefix: m[1], replacement: m[3]}
		// 来源末尾的 * 消耗整个号码，目标末尾的 * 保留匹配前缀后的剩余部分。
		r.whole = m[2] == "*" && m[4] == ""
		if r.whole && r.replacement == "" || strings.LastIndexByte(r.replacement, '$') >= len(r.prefix) {
			return nil, invalid
		}
		if len(m[2]) > 1 {
			r.op = m[2][:1]
			r.length, _ = strconv.Atoi(m[2][1:])
			if r.length > 64 || r.op == "L" && r.length == 0 || r.op == "E" && len(r.prefix)+r.length > 64 || r.op == "G" && len(r.prefix)+r.length >= 64 {
				return nil, invalid
			}
		}
		rules = append(rules, r)
	}
	return rules, nil
}

func (r dialRule) matches(number string) bool {
	n := len(number) - len(r.prefix)
	if n < 0 || r.op == "L" && n >= r.length || r.op == "E" && n != r.length || r.op == "G" && n <= r.length {
		return false
	}
	for i := range r.prefix {
		if r.prefix[i] != '?' && r.prefix[i] != number[i] {
			return false
		}
	}
	return true
}

// 最长前缀优先，等长按填写顺序。每组只执行一次，结果不再回送本组。
func rewrite(raw, number string) (string, error) {
	if raw == "" || number == "" {
		return number, nil
	}
	if !digits.MatchString(number) {
		return "", validation.Error("拨号规则仅支持 1 至 64 位数字号码")
	}
	rules, err := parseRules(raw)
	if err != nil {
		return "", err
	}
	best := -1
	for i, r := range rules {
		if (best < 0 || len(r.prefix) > len(rules[best].prefix)) && r.matches(number) {
			best = i
		}
	}
	if best < 0 {
		return number, nil
	}
	r := rules[best]
	out := []byte(r.replacement)
	for i, b := range out {
		if b == '$' {
			out[i] = number[i]
		}
	}
	if !r.whole {
		out = append(out, number[len(r.prefix):]...)
	}
	if !digits.Match(out) {
		return "", validation.Error("规整后的号码必须为 1 至 64 位数字")
	}
	return string(out), nil
}

type Numbers struct {
	Caller string `json:"caller"`
	Called string `json:"called"`
}

func (n Numbers) apply(caller, called string) (Numbers, error) {
	var err error
	n.Caller, err = rewrite(caller, n.Caller)
	if err == nil {
		n.Called, err = rewrite(called, n.Called)
	}
	return n, err
}

func (n Numbers) receive(p *DialPlan) (Numbers, error) {
	if p == nil {
		return n, nil
	}
	return n.apply(p.InCaller, p.InCalled)
}

func (n Numbers) send(p *DialPlan) (Numbers, error) {
	if p == nil {
		return n, nil
	}
	return n.apply(p.OutCaller, p.OutCalled)
}
