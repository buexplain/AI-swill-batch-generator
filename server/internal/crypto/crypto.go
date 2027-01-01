// Package crypto 提供基于主密钥的 AES-GCM 加解密与 HMAC 查找键派生。
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

var errShortCiphertext = errors.New("crypto: 密文过短或已损坏")

// Box 持有主密钥，提供加解密与确定性哈希能力。构造后只读，可并发使用。
type Box struct {
	aead      cipher.AEAD
	masterKey []byte
}

// NewBox 用 32 字节主密钥构造。
func NewBox(masterKey []byte) (*Box, error) {
	if len(masterKey) != 32 {
		return nil, fmt.Errorf("crypto: 主密钥须为 32 字节，实际 %d", len(masterKey))
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, fmt.Errorf("crypto: 构造 AES 失败: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: 构造 GCM 失败: %w", err)
	}
	return &Box{aead: aead, masterKey: append([]byte(nil), masterKey...)}, nil
}

// EncryptBytes 加密明文，输出原始字节 nonce||ciphertext（写 VARBINARY 列）。
func (b *Box) EncryptBytes(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("crypto: 生成 nonce 失败: %w", err)
	}
	return b.aead.Seal(nonce, nonce, plaintext, nil), nil
}

// DecryptBytes 解密原始字节密文（VARBINARY 列读取）。
func (b *Box) DecryptBytes(sealed []byte) ([]byte, error) {
	ns := b.aead.NonceSize()
	if len(sealed) < ns {
		return nil, errShortCiphertext
	}
	plaintext, err := b.aead.Open(nil, sealed[:ns], sealed[ns:], nil)
	if err != nil {
		return nil, fmt.Errorf("crypto: 解密失败: %w", err)
	}
	return plaintext, nil
}

// Hash 派生确定性的 HMAC-SHA256 查找键（邮箱登录查询、唯一约束用）。
func (b *Box) Hash(data []byte) [32]byte {
	mac := hmac.New(sha256.New, b.masterKey)
	mac.Write(data)
	var out [32]byte
	copy(out[:], mac.Sum(nil))
	return out
}

// JWTSecret 派生 JWT 签名密钥（与加密用途隔离，避免一处泄露波及全部）。
func (b *Box) JWTSecret() []byte {
	mac := hmac.New(sha256.New, b.masterKey)
	mac.Write([]byte("jwt-secret-v1"))
	return mac.Sum(nil)
}
