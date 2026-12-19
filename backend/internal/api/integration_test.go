package api

import (
	"bytes"
	"encoding/json"
	"flag"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"openvos/internal/auth"
	"openvos/internal/config"
	"openvos/internal/schema"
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
	s := server{db: db, log: zap.NewNop(), guard: auth.NewGuard()}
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
