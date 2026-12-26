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
	for _, group := range []struct{ name, rules string }{
		{"接收主叫", p.InCaller}, {"接收被叫", p.InCalled},
		{"送出主叫", p.OutCaller}, {"送出被叫", p.OutCalled},
	} {
		if _, err := parseRules(group.rules); err != nil {
			return validation.Error(group.name + " · " + err.Error())
		}
	}
	return nil
}

type dialRule struct {
	line                int
	raw                 string
	prefix, replacement string
	whole               bool
	op                  string
	length              int
}

func ruleError(line int, message string) error {
	return validation.Error("第 " + strconv.Itoa(line) + " 行" + message)
}

var dialPattern = regexp.MustCompile(`^([0-9?]{0,64})(\*|[LEG][0-9]{1,2})?:([0-9$]{0,64})(\*?)$`)

func parseRules(raw string) ([]dialRule, error) {
	if len(raw) > 1536 {
		return nil, validation.Error("每组拨号规则最多 1536 字节")
	}
	var rules []dialRule
	seen := make(map[string]int)
	for i, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := dialPattern.FindStringSubmatch(line)
		if m == nil || m[1] == "" && m[2] != "*" {
			return nil, ruleError(i+1, "格式无效，请按「原始前缀:目标前缀」填写，使用英文冒号")
		}
		key, _, _ := strings.Cut(line, ":")
		if first := seen[key]; first != 0 {
			return nil, ruleError(i+1, "与第 "+strconv.Itoa(first)+" 行的匹配条件重复")
		}
		seen[key] = i + 1
		r := dialRule{line: i + 1, raw: line, prefix: m[1], replacement: m[3]}
		// 来源末尾的 * 消耗整个号码，目标末尾的 * 保留匹配前缀后的剩余部分。
		r.whole = m[2] == "*" && m[4] == ""
		if r.whole && r.replacement == "" {
			return nil, ruleError(r.line, "替换整个号码时，目标号码不能为空")
		}
		if strings.LastIndexByte(r.replacement, '$') >= len(r.prefix) {
			return nil, ruleError(r.line, "的 $ 超出原始前缀位数，请检查保留位置")
		}
		if len(m[2]) > 1 {
			r.op = m[2][:1]
			r.length, _ = strconv.Atoi(m[2][1:])
			if r.length > 64 || r.op == "L" && r.length == 0 || r.op == "E" && len(r.prefix)+r.length > 64 || r.op == "G" && len(r.prefix)+r.length >= 64 {
				return nil, ruleError(r.line, "的剩余位数条件无效，请检查前缀和位数限制")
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

type DialResult struct {
	Number string `json:"number"`
	Line   int    `json:"line"`
	Rule   string `json:"rule"`
}

// PreviewDial 与实呼共用单组规整逻辑，空号码只校验规则。未命中时行号为 0。
func PreviewDial(raw, number string) (DialResult, error) {
	if number != "" && !digits.MatchString(number) {
		return DialResult{}, validation.Error("拨号规则仅支持 1 至 64 位数字号码")
	}
	rules, err := parseRules(raw)
	if err != nil || number == "" {
		return DialResult{}, err
	}
	// 最长前缀优先，等长按填写顺序。每组只执行一次，结果不再回送本组。
	best := -1
	for i, r := range rules {
		if (best < 0 || len(r.prefix) > len(rules[best].prefix)) && r.matches(number) {
			best = i
		}
	}
	if best < 0 {
		return DialResult{Number: number}, nil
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
	if len(out) == 0 {
		return DialResult{}, ruleError(r.line, "会删空号码，请保留至少一位数字")
	}
	if !digits.Match(out) {
		return DialResult{}, ruleError(r.line, "处理后的号码超过 64 位")
	}
	return DialResult{Number: string(out), Line: r.line, Rule: r.raw}, nil
}

type Numbers struct {
	Caller string `json:"caller"`
	Called string `json:"called"`
}

func (n Numbers) apply(caller, called, stage string, flow *CallFlow) (Numbers, error) {
	for _, field := range []struct {
		label, rules string
		number       *string
	}{{"主叫", caller, &n.Caller}, {"被叫", called, &n.Called}} {
		if field.rules == "" || *field.number == "" {
			continue
		}
		result, err := PreviewDial(field.rules, *field.number)
		if err != nil {
			flow.Stop("dial_error", stage+field.label+" · "+err.Error())
			return n, err
		}
		if result.Line == 0 {
			flow.Add(stage+field.label, *field.number+" 未命中改写规则，沿用原号")
		} else {
			flow.Add(stage+field.label, *field.number+" → "+result.Number+" · 第 "+strconv.Itoa(result.Line)+" 行 "+result.Rule)
		}
		*field.number = result.Number
	}
	return n, nil
}

func (n Numbers) receive(p *DialPlan, stage string, flow *CallFlow) (Numbers, error) {
	if p == nil {
		return n, nil
	}
	return n.apply(p.InCaller, p.InCalled, stage, flow)
}

func (n Numbers) send(p *DialPlan, flow *CallFlow) (Numbers, error) {
	if p == nil {
		return n, nil
	}
	return n.apply(p.OutCaller, p.OutCalled, "出口改写", flow)
}
