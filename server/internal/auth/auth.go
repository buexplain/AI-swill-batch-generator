// Package auth 提供邮箱验证码、JWT 签发校验与鉴权中间件。
package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/buexplain/zckg/zchttp"
	"github.com/golang-jwt/jwt/v5"
)

var (
	// ErrUnauthorized 未携带或持有非法凭据。
	ErrUnauthorized = errors.New("auth: 未登录或凭据失效")
	// ErrCodeInvalid 验证码错误或已过期。
	ErrCodeInvalid = errors.New("auth: 验证码错误或已过期")
)

// Claims JWT 载荷，只携带用户 ID。
type Claims struct {
	UserID int64 `json:"uid"`
	jwt.RegisteredClaims
}

// Sender 验证码投递接口，便于测试注入；生产实现走 SMTP 或开发模式日志。
type Sender interface {
	SendCode(ctx context.Context, email, code string) error
}

// Service 认证领域服务。验证码存内存（演示形态单实例足够）。
type Service struct {
	secret  []byte
	sender  Sender
	codes   map[string]codeEntry
	codesMu sync.Mutex
	nowFunc func() time.Time
	codeTTL time.Duration
	issuer  string
}

type codeEntry struct {
	code      string
	expiresAt time.Time
}

// NewService 构造；sender 为 nil 表示开发模式（验证码只打日志）。
func NewService(secret []byte, sender Sender) *Service {
	return &Service{
		secret:  secret,
		sender:  sender,
		codes:   make(map[string]codeEntry),
		nowFunc: time.Now,
		codeTTL: 10 * time.Minute,
		issuer:  "story-platform",
	}
}

// IssueCode 生成 6 位数字验证码并投递；同一邮箱覆盖旧码。
func (s *Service) IssueCode(ctx context.Context, email string) error {
	code, err := newNumericCode()
	if err != nil {
		return fmt.Errorf("auth: 生成验证码失败: %w", err)
	}

	s.codesMu.Lock()
	s.codes[email] = codeEntry{code: code, expiresAt: s.nowFunc().Add(s.codeTTL)}
	s.codesMu.Unlock()

	if s.sender == nil {
		// 开发模式：无 SMTP，验证码打到日志由使用者自行获取。
		fmt.Printf("[验证码] %s -> %s\n", email, code)
		return nil
	}
	if err := s.sender.SendCode(ctx, email, code); err != nil {
		return fmt.Errorf("auth: 发送验证码失败: %w", err)
	}
	return nil
}

// Verify 校验验证码；通过后即作废。
func (s *Service) Verify(email, code string) bool {
	s.codesMu.Lock()
	defer s.codesMu.Unlock()
	entry, ok := s.codes[email]
	if !ok || s.nowFunc().After(entry.expiresAt) || entry.code != strings.TrimSpace(code) {
		return false
	}
	delete(s.codes, email)
	return true
}

// Sign 为用户签发 7 天有效的 JWT。
func (s *Service) Sign(userID int64) (string, error) {
	now := s.nowFunc()
	claims := Claims{
		UserID: userID,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    s.issuer,
			ExpiresAt: jwt.NewNumericDate(now.Add(7 * 24 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(now),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(s.secret)
	if err != nil {
		return "", fmt.Errorf("auth: 签发 JWT 失败: %w", err)
	}
	return signed, nil
}

// Parse 校验 JWT 并返回用户 ID。
func (s *Service) Parse(tokenStr string) (int64, error) {
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("auth: 非法签名算法 %v", t.Header["alg"])
		}
		return s.secret, nil
	})
	if err != nil || !token.Valid {
		return 0, ErrUnauthorized
	}
	return claims.UserID, nil
}

// Middleware 返回鉴权中间件：校验 Authorization: Bearer <jwt>，
// 把 UserID 注入请求上下文。失败时直接写 401 并短路。
func (s *Service) Middleware() zchttp.MiddlewareHandler {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, next zchttp.NextFunc) error {
		userID, err := s.userIDFromRequest(r)
		if err != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return nil
		}
		return next(w, r.WithContext(WithUserID(ctx, userID)))
	}
}

func (s *Service) userIDFromRequest(r *http.Request) (int64, error) {
	authz := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(authz, prefix) {
		return 0, ErrUnauthorized
	}
	return s.Parse(strings.TrimPrefix(authz, prefix))
}

// newNumericCode 生成 6 位数字验证码。
func newNumericCode() (string, error) {
	max := big.NewInt(1000000)
	n, err := rand.Int(rand.Reader, max)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}
