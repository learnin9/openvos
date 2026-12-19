package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"openvos/internal/account"
	"openvos/internal/auth"
	"openvos/internal/billing"
	"openvos/internal/config"
	"openvos/internal/schema"
	"openvos/internal/telephony"
)

var integration = flag.Bool("integration", false, "仅供 dev/test-management.sh 的一次性容器使用")

func TestManagement(t *testing.T) {
	if !*integration {
		t.Skip("需要隔离的 MariaDB 和 OpenSIPS")
	}
	gin.SetMode(gin.TestMode)
	cfg, err := config.Load("/tmp/openvos.toml")
	if err != nil {
		t.Fatal(err)
	}
	db, err := cfg.Connect()
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	defer pool.Close()
	if pool.Stats().MaxOpenConnections != cfg.Database.MaxOpenConns {
		t.Fatal("数据库连接池没有使用配置中的 max_open_conns")
	}
	if err := schema.Ensure(db); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := server{db: db, log: zap.NewNop(), guard: auth.NewGuard(), exports: newCallExports(ctx, db, zap.NewNop())}
	defer func() { cancel(); <-s.exports.done }()
	h := s.router(cfg)
	const ip = "127.0.0.1"
	clientIP := "192.0.2.20"
	call := func(path string, body any, cookie *http.Cookie, want int) *http.Response {
		t.Helper()
		data, _ := json.Marshal(body)
		method := "POST"
		if body == nil {
			method = "GET"
		}
		req := httptest.NewRequest(method, "/api/"+path, bytes.NewReader(data))
		req.RemoteAddr = clientIP + ":10000"
		req.Header.Set("X-OpenVOS", "1")
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s 状态 %d，预期 %d，%s", path, w.Code, want, w.Body.String())
		}
		return w.Result()
	}
	// 从测试实例创建一次性题目，生产接口只允许取图片。
	loginRequest := func(password string, want int) *http.Response {
		t.Helper()
		id, answer, err := s.guard.NewChallenge(clientIP)
		if err != nil {
			t.Fatal(err)
		}
		body := map[string]string{"username": "admin", "password": password, "challenge": id, "answer": answer}
		return call("auth/login", body, nil, want)
	}
	login := func(password string) *http.Cookie {
		cookie := loginRequest(password, 200).Cookies()[0]
		if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
			t.Fatal("会话属性错误")
		}
		return cookie
	}
	first := login("openvos")
	call("access", nil, first, 403)
	call("auth/password", map[string]string{"password": "Local!8"}, first, 400)
	const newPassword = "Local!83"
	res := call("auth/password", map[string]string{"password": newPassword}, first, 200)
	call("access", nil, first, 401)
	full := res.Cookies()[0]
	call("access", nil, full, 200)
	call("auth/logout", struct{}{}, full, 204)
	call("access", nil, full, 401)
	loginRequest("openvos", 401)
	call("access", nil, login(newPassword), 200)
	clientIP = ip
	if err := schema.Ensure(db); err != nil {
		t.Fatal(err)
	}
	cookie := login(newPassword)
	call("access", nil, cookie, 200)
	call("auth/password", map[string]string{"currentPassword": "incorrect", "password": "Web!change83"}, cookie, 400)
	res = call("auth/password", map[string]string{"currentPassword": newPassword, "password": "Web!change83"}, cookie, 200)
	call("access", nil, cookie, 401)
	cookie = res.Cookies()[0]
	call("access", nil, cookie, 200)
	loginRequest(newPassword, 401)
	var admin auth.Admin
	if err := db.First(&admin).Error; err != nil || admin.MustChange || !bytes.HasPrefix(admin.PasswordHash, []byte("$2")) {
		t.Fatal("密码存储或重复启动检查失败")
	}
	const resetPassword = "Reset!test83"
	runReset := func(mode string) {
		t.Helper()
		cmd := exec.Command("python3", "-B", "/devtools/management.py", mode)
		cmd.Stdin = strings.NewReader(resetPassword + "\n")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	runReset("--reset-mismatch")
	call("access", nil, cookie, 200)
	runReset("--reset-admin")
	call("access", nil, cookie, 401)
	loginRequest(newPassword, 401)
	cookie = login(resetPassword)
	call("access", nil, cookie, 200)

	listener, err := net.Listen("tcp", "127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(listener)
	defer srv.Close()
	cmd := exec.Command("python3", "-B", "/devtools/management.py")
	cmd.Stdin = strings.NewReader(cookie.Name + "=" + cookie.Value + "\n")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	checkCallArchive(t, db, func(path string, body any, status int) *http.Response { return call(path, body, cookie, status) })
	// 单独验证封禁边界。复用临时库中的测试账号，不对外部节点发起请求。
	if err := db.Model(&auth.LoginIP{}).Where("ip=?", ip).Update("failures", 4).Error; err != nil {
		t.Fatal(err)
	}
	id, answer, err := s.guard.NewChallenge(ip)
	if err != nil {
		t.Fatal(err)
	}
	call("auth/login", map[string]string{"username": "unknown", "password": "invalid", "challenge": id, "answer": answer}, nil, 429)
	call("access", nil, cookie, 401)
	call("auth/captcha", nil, nil, 429)
}

func checkCallArchive(t *testing.T, db *gorm.DB, request func(string, any, int) *http.Response) {
	t.Helper()
	var customer account.Account
	if err := db.Where("code=?", "A02").Take(&customer).Error; err != nil {
		t.Fatal(err)
	}
	day := telephony.CallDay(time.Now())
	month := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, day.Location()).AddDate(0, -1, 0)
	base := telephony.CallRecord{CreatedAt: month.UTC(), Direction: "outbound", Account: customer.Code,
		AccountID: &customer.ID, Carrier: "GW1-EDIT", Caller: "1001", Called: "010123", CallID: "archived"}
	batch := make([]telephony.CallRecord, 1101)
	for i := range batch {
		batch[i] = base
	}
	batch[0].CreatedAt = month.AddDate(0, -1, 0).UTC()
	batch[0].CallID = "earlier-month"
	answered, ended := month.UTC(), month.UTC().Add(62500*time.Millisecond)
	batch[0].AnsweredAt, batch[0].EndedAt = &answered, &ended
	rate := billing.Money(10000)
	matched := billing.MatchedRate{Rate: billing.Rate{FirstSeconds: 60, NextSeconds: 60, FirstPrice: &rate, NextPrice: &rate}}
	batch[1].CallID = "late-bye"
	batch[1].RateSnapshot = &billing.RatePair{Sale: matched, Cost: matched}
	batch[2].CreatedAt = month.AddDate(0, 0, 2).Add(-time.Millisecond).UTC()
	batch[2].CallID = "last-millisecond"
	trunkIP := "2001:db8::12"
	batch[2].Caller, batch[2].Called, batch[2].TrunkIP = "8613066", "00135123", &trunkIP
	batch[2].AnsweredAt, batch[2].EndedAt = &answered, &ended
	batch[3].CreatedAt = month.AddDate(0, 0, 2).UTC()
	batch[3].CallID = "next-midnight"
	batch[4].Caller, batch[5].Caller = "AB_%C", "ABXYC"
	if err := db.CreateInBatches(&batch, 100).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := telephony.ArchiveCalls(db, day); n != int64(len(batch)) || err != nil {
		t.Fatalf("归档移动 %d 条，错误 %v", n, err)
	}
	if n, err := telephony.ArchiveCalls(db, day); n != 0 || err != nil {
		t.Fatalf("重复归档移动 %d 条，错误 %v", n, err)
	}
	oldTable, err := telephony.CallMonthTable(month.AddDate(0, -1, 0).Format("200601"))
	if err != nil {
		t.Fatal(err)
	}
	// 在一次性数据库模拟旧月表，验证启动补索引及对原有话单计算时长。
	if err := db.Exec("ALTER TABLE " + oldTable + ` DROP INDEX call_caller_period, DROP INDEX call_called_period,
		DROP INDEX call_trunk_ip_period, DROP INDEX call_connected_period, DROP COLUMN trunk_ip, DROP COLUMN connected_seconds, DROP COLUMN failure_reason`).Error; err != nil {
		t.Fatal(err)
	}
	if err := schema.Ensure(db); err != nil {
		t.Fatal(err)
	}
	if !db.Migrator().HasColumn(oldTable, "failure_reason") {
		t.Fatal("已有月表缺少失败原因字段")
	}
	for _, name := range []string{"call_caller_period", "call_called_period", "call_trunk_ip_period", "call_connected_period"} {
		if !db.Migrator().HasIndex(oldTable, name) {
			t.Fatalf("已有月表缺少索引 %s", name)
		}
	}
	call := batch[1]
	at := time.Now().UTC()
	for _, code := range []int{200, 0, 0} {
		if err := telephony.RecordEvent(db, call.ID, call.CallID, code, "callee", "", at.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	table, err := telephony.CallMonthTable(month.Format("200601"))
	if err != nil {
		t.Fatal(err)
	}
	var archived telephony.CallRecord
	if err := db.Table(table).Preload("Debit").Take(&archived, call.ID).Error; err != nil {
		t.Fatal(err)
	}
	if archived.AnsweredAt == nil || archived.EndedAt == nil || archived.Debit == nil || archived.Debit.Amount != rate {
		t.Fatalf("归档后的通话事件未完整扣费，%+v", archived)
	}
	type listedCalls struct {
		historyResult[struct {
			ID      uint64  `json:"id,string"`
			TrunkIP *string `json:"trunkIp"`
		}]
		Totals     *callTotals     `json:"totals"`
		Pagination *callPagination `json:"pagination"`
	}
	check := func(path string, count int, more bool) listedCalls {
		t.Helper()
		response := request(path, nil, 200)
		defer response.Body.Close()
		var result listedCalls
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatalf("读取 %s 响应失败，%v", path, err)
		}
		if len(result.Rows) != count || result.More != more {
			t.Fatalf("%s 得到 %d 行，more=%v", path, len(result.Rows), result.More)
		}
		return result
	}
	customerFilter := "calls?accountId=" + fmt.Sprint(customer.ID)
	check(customerFilter, 0, false)
	query := customerFilter + "&month=" + month.Format("2006-01")
	first := check(query+"&size=100&summary=1", 100, true)
	if first.Totals == nil || first.Totals.Count != 1100 || first.Totals.Sale != "0.010000" || first.Totals.Cost != "" {
		t.Fatalf("月表汇总异常，%+v", first.Totals)
	}
	second := check(query+"&size=10&before="+fmt.Sprint(first.Rows[99].ID), 10, true)
	if second.Rows[0].ID >= first.Rows[99].ID {
		t.Fatal("分页游标出现重复记录")
	}
	check(customerFilter+"&month="+month.AddDate(0, -1, 0).Format("2006-01"), 1, false)
	check(customerFilter+"&month="+month.AddDate(0, -1, 0).Format("2006-01")+"&minSeconds=62", 1, false)
	check(customerFilter+"&month="+month.AddDate(0, -1, 0).Format("2006-01")+"&minSeconds=63", 0, false)
	filters := "&caller=*30*&called=*135*&trunkIp=2001:0db8::12&minSeconds=62"
	filtered := check("calls?month="+month.Format("2006-01")+filters+"&size=10&page=1&summary=1", 1, false)
	if filtered.Rows[0].ID != batch[2].ID || filtered.Rows[0].TrunkIP == nil || *filtered.Rows[0].TrunkIP != trunkIP ||
		filtered.Totals == nil || filtered.Totals.Count != 1 || filtered.Pagination == nil || filtered.Pagination.Total != 1 {
		t.Fatalf("话单组合筛选异常，%+v", filtered)
	}
	if customerResult := check(query+filters, 1, false); customerResult.Rows[0].TrunkIP != nil {
		t.Fatal("客户话单返回了运营商中继 IP")
	}
	check(query+"&caller=AB_%25*", 1, false)
	check(query+"&caller=86130*", 1, false)
	check(query+"&caller=8613066", 1, false)
	exactSecond := month.AddDate(0, 0, 2).Add(-time.Second).Format("2006-01-02T15:04:05")
	clockQuery := customerFilter + "&startTime=" + exactSecond + "&endTime="
	if timed := check(clockQuery+exactSecond+"&page=1", 1, false); timed.Rows[0].ID != batch[2].ID {
		t.Fatal("按秒查询未匹配结束秒内的话单")
	}
	check(clockQuery+month.AddDate(0, 0, 2).Format("2006-01-02T15:04:05"), 2, false)
	response := request(clockQuery+month.AddDate(0, 1, 0).Format("2006-01-02T15:04:05"), nil, 400)
	_ = response.Body.Close()
	mixed := base
	mixed.CreatedAt = month.AddDate(0, 0, 3).UTC()
	if err := db.Create(&mixed).Error; err != nil {
		t.Fatal(err)
	}
	paged := query + "&size=10&page="
	if result := check(paged+"2", 10, true); result.Pagination == nil || result.Pagination.Pages != 111 || result.Rows[0].ID != batch[1091].ID {
		t.Fatalf("跳页查询异常，%+v", result.Pagination)
	}
	if result := check(paged+"111", 1, false); result.Pagination == nil || result.Pagination.Page != 111 || result.Rows[0].ID != batch[1].ID {
		t.Fatalf("末页查询异常，%+v", result.Pagination)
	}

	path := "calls/exports?accountId=" + fmt.Sprint(customer.ID)
	invalid := map[string]string{"format": "csv", "startDate": month.Format(time.DateOnly), "endDate": month.AddDate(0, 1, 0).Format(time.DateOnly)}
	response = request(path, invalid, 400)
	var failure struct{ Error string }
	err = json.NewDecoder(response.Body).Decode(&failure)
	_ = response.Body.Close()
	if err != nil || !strings.Contains(failure.Error, "只能查询同一个月的记录") {
		t.Fatalf("跨月导出未给出同月提示，%+v，%v", failure, err)
	}
	valid := map[string]string{"format": "csv", "startDate": month.Format(time.DateOnly), "endDate": month.AddDate(0, 0, 1).Format(time.DateOnly)}
	response = request(path, valid, 202)
	var job callExport
	err = json.NewDecoder(response.Body).Decode(&job)
	_ = response.Body.Close()
	if err != nil || job.Period != valid["startDate"]+"~"+valid["endDate"] {
		t.Fatalf("同月导出账期异常，%+v，%v", job, err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		response := request("calls/exports", nil, 200)
		var jobs []callExport
		err := json.NewDecoder(response.Body).Decode(&jobs)
		_ = response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) == 0 || jobs[0].ID != job.ID || jobs[0].State == "failed" {
			t.Fatalf("导出任务异常，%+v", jobs)
		}
		if jobs[0].State == "ready" {
			response := request(fmt.Sprintf("calls/exports/%d/download", job.ID), nil, 200)
			rows, err := csv.NewReader(response.Body).ReadAll()
			_ = response.Body.Close()
			contains := func(callID string) bool {
				return slices.ContainsFunc(rows, func(row []string) bool { return row[1] == callID })
			}
			if err != nil || jobs[0].Rows != 1099 || len(rows) != 1100 || !contains("last-millisecond") || contains("next-midnight") {
				t.Fatalf("导出日期边界异常，任务条数 %d，CSV 行数 %d，%v", jobs[0].Rows, len(rows), err)
			}
			return
		}
	}
	t.Fatal("同月导出任务超时")
}
