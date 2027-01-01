// Package config 装载 .env 并提供进程级配置读取。
package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"github.com/buexplain/zckg/zcconfig"
)

// Config 进程启动时的静态配置，构造后视为只读。
type Config struct {
	Addr      string
	DBDSN     string
	DevMode   bool
	MasterKey []byte     // 32 字节 AES-GCM 主密钥，同时派生 JWT secret
	SMTP      SMTPConfig // 验证码邮件发信配置
}

// SMTPConfig SMTP 发信配置；敏感凭据只存环境变量，不写库。
type SMTPConfig struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
	// Ready 四个必填项齐全，可以发信。
	Ready bool
	// Partial 有部分配置但未齐全（启动时告警退回日志模式）。
	Partial bool
}

const (
	defaultAddr = ":8080"
	keyFile     = ".master_key"
	keyLen      = 32
	// defaultDSN 与 db.DefaultDSN 保持一致（避免包循环依赖，此处复制常量）。
	defaultDSN = "file:data/story.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
)

// Load 从 .env（存在时）与 OS 环境变量装配配置；masterKeyDir 是主密钥文件的存放目录。
func Load(masterKeyDir string) (*Config, error) {
	if _, err := os.Stat(".env"); err == nil {
		if err := zcconfig.LoadEnv(".env"); err != nil {
			return nil, fmt.Errorf("加载 .env 失败: %w", err)
		}
	}

	c := &Config{
		Addr:    zcconfig.Env[string]("APP_ADDR", defaultAddr),
		DBDSN:   zcconfig.Env[string]("DB_DSN", defaultDSN),
		DevMode: zcconfig.Env[bool]("DEV_MODE", false),
	}

	// SMTP 验证码发信：Host、Username、Password、From 任一为空则退回开发模式（验证码打日志）。
	c.SMTP = SMTPConfig{
		Host:     zcconfig.Env[string]("SMTP_HOST", ""),
		Port:     zcconfig.Env[string]("SMTP_PORT", "465"),
		Username: zcconfig.Env[string]("SMTP_USERNAME", ""),
		Password: zcconfig.Env[string]("SMTP_PASSWORD", ""),
		From:     zcconfig.Env[string]("SMTP_FROM", ""),
	}
	c.SMTP.Ready = c.SMTP.Host != "" && c.SMTP.Username != "" && c.SMTP.Password != "" && c.SMTP.From != ""
	c.SMTP.Partial = !c.SMTP.Ready && (c.SMTP.Host != "" || c.SMTP.Username != "" ||
		c.SMTP.Password != "" || c.SMTP.From != "")

	key, err := loadOrCreateMasterKey(masterKeyDir)
	if err != nil {
		return nil, err
	}
	c.MasterKey = key
	return c, nil
}

// loadOrCreateMasterKey 读取 hex 编码的 32 字节主密钥；不存在时生成并落盘。
func loadOrCreateMasterKey(dir string) ([]byte, error) {
	path := filepath.Join(dir, keyFile)
	if data, err := os.ReadFile(path); err == nil {
		key, decErr := hex.DecodeString(trimSpace(string(data)))
		if decErr != nil || len(key) != keyLen {
			return nil, fmt.Errorf("config: %s 内容须为 %d 字节的 hex 编码: %w", path, keyLen*2, decErr)
		}
		return key, nil
	}

	key := make([]byte, keyLen)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("config: 生成主密钥失败: %w", err)
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		return nil, fmt.Errorf("config: 写入主密钥文件失败: %w", err)
	}
	return key, nil
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && isSpace(s[start]) {
		start++
	}
	for end > start && isSpace(s[end-1]) {
		end--
	}
	return s[start:end]
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}
