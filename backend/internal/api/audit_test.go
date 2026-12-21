package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"openvos/internal/audit"
	"openvos/internal/schema"
)

func checkAuditRetention(t *testing.T, db *gorm.DB, handler http.Handler, cookie *http.Cookie) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	call := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/system/"+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:10000"
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-OpenVOS", "1")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s 返回 %d，预期 %d：%s", method, path, response.Code, status, response.Body)
		}
		return response
	}
	checkSetting := func(days int) {
		t.Helper()
		var settings audit.Settings
		must(json.Unmarshal(call("GET", "log-settings", "", 200).Body.Bytes(), &settings))
		if settings.RetentionDays != days {
			t.Fatalf("保留期限为 %d 天，预期 %d 天", settings.RetentionDays, days)
		}
	}
	checkSetting(90)
	call("PUT", "log-settings", `{"retentionDays":0}`, 400)

	now := time.Now()
	today := audit.Day(now)
	yesterday := today.AddDate(0, 0, -1)
	thirdDay := yesterday.AddDate(0, 0, -1)
	const resource = "audit-retention-test"
	var entries []audit.Entry
	for range 1001 {
		entries = append(entries, audit.Entry{CreatedAt: yesterday.UTC().Add(-time.Millisecond), Resource: resource})
	}
	entries = append(entries, audit.Entry{CreatedAt: yesterday.UTC(), Resource: resource},
		audit.Entry{CreatedAt: today.UTC(), Resource: resource})
	must(db.CreateInBatches(&entries, 200).Error)

	checkTotal := func(dates string, total int64) {
		t.Helper()
		var page historyResult[audit.Entry]
		response := call("GET", "logs?page=1&resource="+resource+dates, "", 200)
		must(json.Unmarshal(response.Body.Bytes(), &page))
		if page.Pagination == nil || page.Pagination.Total != total {
			t.Fatalf("日期查询 %q 分页错误 %+v", dates, page.Pagination)
		}
	}
	checkTotal("", 1)
	history := "&startDate=" + thirdDay.Format(time.DateOnly) + "&endDate=" + yesterday.Format(time.DateOnly)
	checkTotal(history, 1002)
	call("GET", "logs?startDate="+yesterday.Format(time.DateOnly), "", 400)
	call("PUT", "log-settings", `{"retentionDays":2}`, 204)
	must(schema.Ensure(db))
	checkSetting(2)
	checkTotal(history, 1)

	removed, err := audit.Prune(db, now)
	must(err)
	if removed < 1001 {
		t.Fatalf("分批清理只删除了 %d 条日志", removed)
	}
	var count int64
	must(db.Model(&audit.Entry{}).Where("resource = ?", resource).Count(&count).Error)
	if count != 2 {
		t.Fatalf("应保留当天和截止日零点的两条日志，实际 %d", count)
	}
	removed, err = audit.Prune(db, now)
	must(err)
	if removed != 0 {
		t.Fatalf("重复清理删除了 %d 条日志", removed)
	}
	call("PUT", "log-settings", `{"retentionDays":90}`, 204)
}
