package api

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"openvos/internal/telephony"
)

// 新节点把并发上限拼进竖线分隔的路由串，供 OpenSIPS 的 reserve_call 按位置解析。
// 这里固化字段顺序与取值规则，避免后端格式和 configs 侧 s.select 下标脱节。
func TestWriteLimitedRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name   string
		kind   string
		uri    string
		record uint64
		limits telephony.CallLimits
		want   string
	}{
		{
			name: "呼入到话机",
			kind: "phone", uri: "sip:1001@example.com", record: 42,
			limits: telephony.CallLimits{CarrierID: 7, CarrierLimit: 10, ExtensionID: 100, EndpointLimit: 3},
			want:   "phone|sip:1001@example.com|42|t7|10|e100|3",
		},
		{
			name: "呼入到客户中继",
			kind: "trunk", uri: "sip:010123@1.2.3.4:5060;transport=udp", record: 99,
			limits: telephony.CallLimits{CarrierID: 8, CarrierLimit: 0, CustomerID: 55, EndpointLimit: 20},
			want:   "trunk|sip:010123@1.2.3.4:5060;transport=udp|99|t8|0|t55|20",
		},
		{
			name: "呼出话机经运营商",
			kind: "trunk", uri: "sip:13800138000@5.6.7.8:5060;transport=udp", record: 7,
			limits: telephony.CallLimits{CarrierID: 12, CarrierLimit: 4, ExtensionID: 100, EndpointLimit: 0},
			want:   "trunk|sip:13800138000@5.6.7.8:5060;transport=udp|7|t12|4|e100|0",
		},
		{
			name: "无话单时记录ID为零仍带上限",
			kind: "phone", uri: "sip:1002@example.com", record: 0,
			limits: telephony.CallLimits{CarrierID: 1, CarrierLimit: 1, ExtensionID: 2, EndpointLimit: 1},
			want:   "phone|sip:1002@example.com|0|t1|1|e2|1",
		},
		{
			name: "客户中继与话机主键相同时用前缀区分",
			kind: "trunk", uri: "sip:010000@9.9.9.9:5060;transport=udp", record: 1,
			limits: telephony.CallLimits{CarrierID: 5, CarrierLimit: 6, CustomerID: 5, EndpointLimit: 7},
			want:   "trunk|sip:010000@9.9.9.9:5060;transport=udp|1|t5|6|t5|7",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			writeLimitedRoute(c, tc.kind, tc.uri, tc.record, tc.limits)
			if got := w.Body.String(); got != tc.want {
				t.Fatalf("限流路由串错误\n得到   %q\n要求   %q", got, tc.want)
			}
			if w.Code != 200 {
				t.Fatalf("状态码错误，得到 %d", w.Code)
			}
		})
	}
}

func TestWriteNumberRoute(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/?limits=1&rewrite=1", nil)
	limits := telephony.CallLimits{CarrierID: 7, CarrierLimit: 10, CustomerID: 5, EndpointLimit: 3, MappedID: 2, MappedLimit: 1}
	record := telephony.CallRecord{Caller: "111", Called: "222", SentCaller: "001", SentCalled: "002"}
	writeNumberRoute(c, "trunk", "sip:002@example.com", 42, limits, record)
	if got := w.Body.String(); got != "trunk|sip:002@example.com|42|t7|10|t5|3|001|002|e2|1" {
		t.Fatal(got)
	}
}

// 保留旧节点使用的七段路由格式。
func TestWriteLimitedRouteMatchesOpenSIPS(t *testing.T) {
	pattern := regexp.MustCompile(`^(phone|trunk)[|]sip:[^|]+[|][0-9]+[|]t[1-9][0-9]*[|][0-9]{1,5}[|][et][1-9][0-9]*[|][0-9]{1,5}$`)
	for _, tc := range []struct {
		name   string
		limits telephony.CallLimits
	}{
		{"话机两端上限", telephony.CallLimits{CarrierID: 7, CarrierLimit: 10, ExtensionID: 100, EndpointLimit: 3}},
		{"客户中继不限运营商", telephony.CallLimits{CarrierID: 8, CarrierLimit: 0, CustomerID: 55, EndpointLimit: 20}},
		{"两端均不限", telephony.CallLimits{CarrierID: 1, CarrierLimit: 0, ExtensionID: 2, EndpointLimit: 0}},
		{"上限五位边界", telephony.CallLimits{CarrierID: 1, CarrierLimit: 65535, ExtensionID: 2, EndpointLimit: 65535}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			writeLimitedRoute(c, "phone", "sip:1001@example.com", 1, tc.limits)
			got := w.Body.String()
			if !pattern.MatchString(got) {
				t.Fatalf("限流路由串不被 OpenSIPS 正则接受：%q", got)
			}
			if n := len(strings.Split(got, "|")); n != 7 {
				t.Fatalf("字段数错误，得到 %d，要求 7：%q", n, got)
			}
		})
	}
}
