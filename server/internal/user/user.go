// Package user 管理用户注册与查询（邮箱加密存储）。
package user

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/buexplain/zckg/zcdb"

	"story/internal/crypto"
)

// Service 用户领域服务。明文邮箱不落库：email_cipher 可逆（发码时解密），email_hash 做查找键。
type Service struct {
	db  *zcdb.DBDao
	box *crypto.Box
	now func() time.Time
}

// NewService 构造。
func NewService(db *zcdb.DBDao, box *crypto.Box) *Service {
	return &Service{db: db, box: box, now: time.Now}
}

// FindOrCreate 按邮箱查找用户；不存在则注册。返回用户 ID。
func (s *Service) FindOrCreate(ctx context.Context, email string) (int64, error) {
	normalized := strings.ToLower(strings.TrimSpace(email))
	hash := s.box.Hash([]byte(normalized))

	var existing struct {
		ID int64 `db:"id"`
	}
	err := s.db.Builder().Table("users").Where("email_hash", "=", hash[:]).First(ctx, &existing)
	if err == nil {
		return existing.ID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("user: 查询失败: %w", err)
	}

	cipher, err := s.box.EncryptBytes([]byte(normalized))
	if err != nil {
		return 0, fmt.Errorf("user: 加密邮箱失败: %w", err)
	}
	row := struct {
		EmailCipher []byte `db:"email_cipher"`
		EmailHash   []byte `db:"email_hash"`
	}{EmailCipher: cipher, EmailHash: hash[:]}
	id, err := s.db.Builder().Table("users").InsertGetId(ctx, row)
	if err != nil {
		return 0, fmt.Errorf("user: 注册失败: %w", err)
	}
	return id, nil
}

// EmailFor 解密取回邮箱（发送验证码时使用）。
func (s *Service) EmailFor(ctx context.Context, userID int64) (string, error) {
	var row struct {
		EmailCipher []byte `db:"email_cipher"`
	}
	if err := s.db.Builder().Table("users").Where("id", "=", userID).First(ctx, &row); err != nil {
		return "", fmt.Errorf("user: 查询失败: %w", err)
	}
	plain, err := s.box.DecryptBytes(row.EmailCipher)
	if err != nil {
		return "", fmt.Errorf("user: 解密邮箱失败: %w", err)
	}
	return string(plain), nil
}
