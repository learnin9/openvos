package notification

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"time"

	"gorm.io/gorm"

	"openvos/internal/validation"
)

func (s Store) SendTest(ctx context.Context, db *gorm.DB, to string) error {
	if !ValidEmail(to) {
		return validation.Error("请输入有效的测试收件邮箱")
	}
	saved, err := Read(db)
	if err != nil {
		return errors.New("读取 SMTP 配置失败")
	}
	if saved.SMTP.Host == "" {
		return validation.Error("请先保存 SMTP 配置")
	}
	password, err := s.open("smtp-password", saved.SMTPPassword)
	if err != nil {
		return errors.New("读取 SMTP 密码失败，请检查通知密钥文件")
	}
	return sendTestMail(ctx, saved.SMTP, password, to)
}

func sendTestMail(ctx context.Context, setting SMTPConfig, password, to string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	address := net.JoinHostPort(setting.Host, strconv.Itoa(int(setting.Port)))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return errors.New("无法连接 SMTP 服务器，请检查主机和端口")
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return errors.New("无法设置 SMTP 连接超时")
	}
	tlsConfig := &tls.Config{ServerName: setting.Host, MinVersion: tls.VersionTLS12}
	if setting.Mode == "tls" {
		secure := tls.Client(conn, tlsConfig)
		if secure.HandshakeContext(ctx) != nil {
			return errors.New("SMTP TLS 握手失败，请检查端口、加密方式和证书")
		}
		conn = secure
	}
	client, err := smtp.NewClient(conn, setting.Host)
	if err != nil {
		return errors.New("SMTP 服务器未返回有效的欢迎消息")
	}
	defer client.Close()
	if setting.Mode == "starttls" && client.StartTLS(tlsConfig) != nil {
		return errors.New("SMTP STARTTLS 握手失败，请检查加密方式和证书")
	}
	if setting.Username != "" && client.Auth(smtp.PlainAuth("", setting.Username, password, setting.Host)) != nil {
		return errors.New("SMTP 认证失败，请检查账号和密码")
	}
	if client.Mail(setting.From) != nil || client.Rcpt(to) != nil {
		return errors.New("SMTP 服务器拒绝发件人或收件人")
	}
	writer, err := client.Data()
	if err != nil {
		return errors.New("SMTP 服务器拒绝邮件内容")
	}
	_, err = fmt.Fprintf(writer, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\nThis is a test message from OpenVOS.\r\n",
		setting.From, to, mime.QEncoding.Encode("utf-8", "OpenVOS 邮件发送测试"), time.Now().Format(time.RFC1123Z))
	if errors.Join(err, writer.Close()) != nil {
		return errors.New("SMTP 服务器未接受测试邮件")
	}
	_ = client.Quit()
	return nil
}
