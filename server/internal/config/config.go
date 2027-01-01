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
	MasterKey []byte // 32 字节 AES-GCM 主密钥，同时派生 JWT secret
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
