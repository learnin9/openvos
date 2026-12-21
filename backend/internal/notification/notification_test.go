package notification

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSecrets(t *testing.T) {
	store := Store{KeyFile: filepath.Join(t.TempDir(), "openvos-notify.key")}
	ciphertext, err := store.seal("smtp-password", "smtp-test-secret")
	if err != nil || strings.Contains(string(ciphertext), "smtp-test-secret") {
		t.Fatalf("密码未加密，%v", err)
	}
	password, err := store.open("smtp-password", ciphertext)
	if err != nil || password != "smtp-test-secret" {
		t.Fatalf("解密失败，%v", err)
	}
	if _, err := store.open("wecom-key", ciphertext); err == nil {
		t.Fatal("不同用途的密文不能互换")
	}
}

func TestSMTPEncryption(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("测试使用 Debian 的 SSL_CERT_FILE 可移植信任库")
	}
	server := httptest.NewTLSServer(http.NotFoundHandler())
	certificate := server.TLS.Certificates[0]
	server.Close()
	trust := filepath.Join(t.TempDir(), "smtp-cert.pem")
	if err := os.WriteFile(trust, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", trust)
	for _, mode := range []string{"tls", "starttls"} {
		t.Run(mode, func(t *testing.T) {
			listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			_ = listener.SetDeadline(time.Now().Add(5 * time.Second))
			done := make(chan error, 1)
			go func() { done <- receiveTestMail(listener, certificate, mode) }()
			settings := SMTPConfig{Host: "127.0.0.1", Port: uint16(listener.Addr().(*net.TCPAddr).Port),
				Mode: mode, Username: "sender@example.test", From: "sender@example.test"}
			if err := sendTestMail(context.Background(), settings, "password", "recipient@example.test"); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

type testTransport func(*http.Request) (*http.Response, error)

func (t testTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return t(request)
}

func TestWeComDebtMessage(t *testing.T) {
	accepted := true
	client := &http.Client{Transport: testTransport(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodPost || request.URL.Host != "qyapi.weixin.qq.com" ||
			request.URL.Path != "/cgi-bin/webhook/send" || request.URL.Query().Get("key") != "local-robot-key" {
			t.Fatal("企业微信请求的目标或格式错误")
		}
		var payload struct {
			MsgType string `json:"msgtype"`
			Text    struct{ Content string }
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload.MsgType != "text" || !strings.Contains(payload.Text.Content, "A01") ||
			!strings.Contains(payload.Text.Content, "-0.010000") || !strings.Contains(payload.Text.Content, "上家 · 01") ||
			!strings.Contains(payload.Text.Content, "余额 0.000001 元，低于告警阈值 0.000002 元") {
			t.Fatal("欠费通知缺少账户或余额")
		}
		reply := `{"errcode":40013}`
		if accepted {
			reply = `{"errcode":0}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}
	job := DebtNotice{CallRecordID: 1, AccountCode: "A01", Balance: -10000, CarrierAccount: "上家 · 01", CarrierBalance: 1, CarrierThreshold: 2}
	if err := sendDebtNotice(context.Background(), client, "local-robot-key", job); err != nil {
		t.Fatal(err)
	}
	accepted = false
	if err := sendDebtNotice(context.Background(), client, "local-robot-key", job); err == nil {
		t.Fatal("机器人拒绝时须将任务标记为发送失败")
	}
}

func receiveTestMail(listener net.Listener, certificate tls.Certificate, mode string) error {
	raw, err := listener.Accept()
	if err != nil {
		return err
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	config := &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12}
	conn := raw
	if mode == "tls" {
		conn = tls.Server(raw, config)
	}
	reader := bufio.NewReader(conn)
	step := func(command, reply string) error {
		if command != "" {
			line, err := reader.ReadString('\n')
			if err != nil {
				return err
			}
			if !strings.HasPrefix(line, command) {
				return fmt.Errorf("等待 SMTP 命令 %q", command)
			}
		}
		_, err := io.WriteString(conn, reply+"\r\n")
		return err
	}
	if err := step("", "220 test.example ESMTP"); err != nil {
		return err
	}
	if mode == "starttls" {
		if err := step("EHLO ", "250-test.example\r\n250 STARTTLS"); err != nil {
			return err
		}
		if err := step("STARTTLS", "220 Ready"); err != nil {
			return err
		}
		conn = tls.Server(raw, config)
		reader = bufio.NewReader(conn)
	}
	for _, pair := range [][2]string{
		{"EHLO ", "250-test.example\r\n250 AUTH PLAIN"},
		{"AUTH PLAIN ", "235 authenticated"},
		{"MAIL FROM:<sender@example.test>", "250 sender ok"},
		{"RCPT TO:<recipient@example.test>", "250 recipient ok"},
		{"DATA", "354 enter mail"},
	} {
		if err := step(pair[0], pair[1]); err != nil {
			return err
		}
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		if line == ".\r\n" {
			break
		}
	}
	if err := step("", "250 accepted"); err != nil {
		return err
	}
	return step("QUIT", "221 bye")
}
