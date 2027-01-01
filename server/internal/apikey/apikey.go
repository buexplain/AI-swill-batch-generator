// Package apikey 实现用户大模型密钥的加密托管。
package apikey

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/buexplain/zckg/zcdb"

	"story/internal/crypto"
)

var (
	// ErrNotFound 密钥不存在或不属于当前用户。
	ErrNotFound = errors.New("apikey: 密钥不存在")
	// ErrBadBaseURL base_url 非法（仅允许 http(s) 公网地址，防 SSRF）。
	ErrBadBaseURL = errors.New("apikey: base_url 非法（须为 http/https 公网地址）")
	// ErrBadKey 密钥格式非法。
	ErrBadKey = errors.New("apikey: 密钥格式非法")
)

// Service 密钥托管领域服务。
type Service struct {
	db  *zcdb.DBDao
	box *crypto.Box
	now func() time.Time
}

// NewService 构造。
func NewService(db *zcdb.DBDao, box *crypto.Box) *Service {
	return &Service{db: db, box: box, now: time.Now}
}

// Item 返回给前端的密钥视图：绝不含明文。
type Item struct {
	ID        int64     `json:"id"`
	Provider  string    `json:"provider"`
	BaseURL   string    `json:"base_url"`
	KeyMask   string    `json:"key_mask"`
	CreatedAt time.Time `json:"created_at"`
}

// AddReq 添加密钥的入参。
type AddReq struct {
	Provider string
	BaseURL  string
	APIKey   string
}

// Add 加密落库一条密钥。
func (s *Service) Add(ctx context.Context, userID int64, req AddReq) (int64, error) {
	if err := validateBaseURL(req.BaseURL); err != nil {
		return 0, err
	}
	key := strings.TrimSpace(req.APIKey)
	if len(key) < 8 {
		return 0, ErrBadKey
	}
	cipher, err := s.box.EncryptBytes([]byte(key))
	if err != nil {
		return 0, fmt.Errorf("apikey: 加密密钥失败: %w", err)
	}
	provider := strings.TrimSpace(req.Provider)
	if provider == "" {
		provider = "deepseek"
	}

	row := struct {
		UserID    int64  `db:"user_id"`
		Provider  string `db:"provider"`
		BaseURL   string `db:"base_url"`
		KeyCipher []byte `db:"key_cipher"`
		KeyMask   string `db:"key_mask"`
	}{
		UserID:    userID,
		Provider:  provider,
		BaseURL:   strings.TrimRight(req.BaseURL, "/"),
		KeyCipher: cipher,
		KeyMask:   Mask(key),
	}
	// created_at 留空由 SQLite DEFAULT CURRENT_TIMESTAMP 填充：
	// Go 的 time.Time 直接绑定 SQLite 会携带单调时钟文本，无法回读。
	id, err := s.db.Builder().Table("api_keys").InsertGetId(ctx, row)
	if err != nil {
		return 0, fmt.Errorf("apikey: 写入失败: %w", err)
	}
	return id, nil
}

// List 返回用户的密钥列表（仅掩码）。
func (s *Service) List(ctx context.Context, userID int64) ([]Item, error) {
	var rows []struct {
		ID        int64     `db:"id"`
		Provider  string    `db:"provider"`
		BaseURL   string    `db:"base_url"`
		KeyMask   string    `db:"key_mask"`
		CreatedAt time.Time `db:"created_at"`
	}
	err := s.db.Builder().Table("api_keys").
		Where("user_id", "=", userID).
		OrderBy("id", "ASC").
		Find(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("apikey: 查询失败: %w", err)
	}
	items := make([]Item, 0, len(rows))
	for _, r := range rows {
		items = append(items, Item{
			ID: r.ID, Provider: r.Provider, BaseURL: r.BaseURL,
			KeyMask: r.KeyMask, CreatedAt: r.CreatedAt,
		})
	}
	return items, nil
}

// Resolve 取用户可用的一个密钥（返回明文，仅限内存内使用，禁止落日志）。
func (s *Service) Resolve(ctx context.Context, userID int64) (plaintext, baseURL string, err error) {
	var row struct {
		KeyCipher []byte `db:"key_cipher"`
		BaseURL   string `db:"base_url"`
	}
	err = s.db.Builder().Table("api_keys").
		Where("user_id", "=", userID).
		OrderBy("id", "DESC").
		First(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("apikey: 查询失败: %w", err)
	}
	plaintextBytes, err := s.box.DecryptBytes(row.KeyCipher)
	if err != nil {
		return "", "", fmt.Errorf("apikey: 解密失败: %w", err)
	}
	return string(plaintextBytes), row.BaseURL, nil
}

// Delete 删除用户自己的密钥。
func (s *Service) Delete(ctx context.Context, userID, id int64) error {
	affected, err := s.db.Builder().Table("api_keys").
		Where("user_id", "=", userID).
		Where("id", "=", id).
		Delete(ctx)
	if err != nil {
		return fmt.Errorf("apikey: 删除失败: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// Mask 生成密钥掩码：保留前 3 与后 4 字符，中间用 ... 连接。
func Mask(key string) string {
	runes := []rune(strings.TrimSpace(key))
	if len(runes) <= 8 {
		return strings.Repeat("*", len(runes))
	}
	return string(runes[:3]) + "..." + string(runes[len(runes)-4:])
}

// validateBaseURL 仅允许 http/https 且 host 不为内网/localhost（防 SSRF）。
func validateBaseURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%w: %s", ErrBadBaseURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ErrBadBaseURL
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "" {
		return ErrBadBaseURL
	}
	if isPrivateHost(host) {
		return ErrBadBaseURL
	}
	return nil
}

// isPrivateHost 拒绝内网 IP 段与 metadata 地址。
func isPrivateHost(host string) bool {
	if strings.HasSuffix(host, ".local") || host == "host.docker.internal" {
		return true
	}
	ip := host
	if h := strings.IndexByte(ip, ':'); h >= 0 && strings.Count(host, ":") > 1 {
		return true // 含多个冒号视为 IPv6，演示形态一律拒绝 IPv6 直连
	}
	parts := strings.Split(ip, ".")
	if len(parts) != 4 {
		return false // 域名放行，由 base_url 指向公网
	}
	n := make([]int, 4)
	for i, p := range parts {
		v := 0
		for _, ch := range p {
			if ch < '0' || ch > '9' {
				return false
			}
			v = v*10 + int(ch-'0')
		}
		n[i] = v
	}
	switch {
	case n[0] == 10, n[0] == 127, n[0] == 0,
		n[0] == 192 && n[1] == 168,
		n[0] == 172 && n[1] >= 16 && n[1] <= 31,
		n[0] == 169 && n[1] == 254:
		return true
	}
	return false
}
