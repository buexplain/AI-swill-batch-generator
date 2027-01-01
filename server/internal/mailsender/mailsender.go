// Package mailsender 实现验证码邮件投递（auth.Sender 接口的 SMTP 实现）。
// 支持隐式 TLS（465）与 STARTTLS（587/25），纯标准库实现。
package mailsender

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// Config SMTP 发信配置（来自 .env，敏感凭据不落库）。
type Config struct {
	Host     string // SMTP_HOST，如 smtp.qq.com
	Port     string // SMTP_PORT，如 465（隐式 TLS）或 587（STARTTLS）
	Username string // SMTP_USERNAME，通常是发件邮箱
	Password string // SMTP_PASSWORD，QQ/163 为授权码
	From     string // SMTP_FROM，发件人显示地址
}

// sender 实现 auth.Sender。
type sender struct {
	cfg Config
}

// New 构造；配置是否可用由 Ready 判定，main 据此决定是否挂接。
func New(cfg Config) *sender { return &sender{cfg: cfg} }

// Ready 校验发信配置完整性：Host、Username、Password、From 任一为空即不可用。
func Ready(cfg Config) bool {
	return cfg.Host != "" && cfg.Username != "" && cfg.Password != "" && cfg.From != ""
}

// SendCode 发送 6 位验证码邮件。
func (s *sender) SendCode(ctx context.Context, email, code string) error {
	if !Ready(s.cfg) {
		return errors.New("mailsender: SMTP 配置不完整（需要 SMTP_HOST / SMTP_USERNAME / SMTP_PASSWORD / SMTP_FROM）")
	}
	port := s.cfg.Port
	if port == "" {
		port = "465"
	}
	addr := net.JoinHostPort(s.cfg.Host, port)

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	var err error
	if port == "465" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: s.cfg.Host})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("mailsender: 连接 %s 失败: %w", addr, err)
	}
	defer conn.Close()

	client, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		return fmt.Errorf("mailsender: SMTP 握手失败: %w", err)
	}
	defer client.Close()

	// 非 465 端口在服务器支持时升级 STARTTLS（明文连接上不发送凭据）。
	if port != "465" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: s.cfg.Host}); err != nil {
				return fmt.Errorf("mailsender: STARTTLS 升级失败: %w", err)
			}
		}
	}

	if err := client.Auth(smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)); err != nil {
		return fmt.Errorf("mailsender: SMTP 认证失败: %w", err)
	}
	if err := client.Mail(s.cfg.From); err != nil {
		return fmt.Errorf("mailsender: 设置发件人失败: %w", err)
	}
	if err := client.Rcpt(email); err != nil {
		return fmt.Errorf("mailsender: 设置收件人失败: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("mailsender: 进入 DATA 失败: %w", err)
	}

	body := buildBody(s.cfg.From, code)
	if _, err := w.Write([]byte(body)); err != nil {
		return fmt.Errorf("mailsender: 写入正文失败: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mailsender: 结束 DATA 失败: %w", err)
	}
	return client.Quit()
}

// buildBody 构造 RFC 5322 邮件（Subject 用 Q-encoding，正文 base64，规避编码问题）。
func buildBody(from, code string) string {
	text := "你的登录验证码是：" + code + "，10 分钟内有效。若非本人操作请忽略本邮件。"
	var b strings.Builder
	b.WriteString("From: \"故事演绎台\" <" + from + ">\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", "「故事演绎台」登录验证码 "+code) + "\r\n")
	b.WriteString("\r\n")
	b.WriteString(base64.StdEncoding.EncodeToString([]byte(text)))
	return b.String()
}
