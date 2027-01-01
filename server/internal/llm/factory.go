package llm

import (
	"context"
	"errors"
	"fmt"

	"github.com/buexplain/zckg/zcdb"

	"story/internal/apikey"
)

// Models 模型档位映射（DeepSeek 平台）。
type Models struct {
	Strong string // 导演/叙事者/主角
	Fast   string // 世界引擎/档案官/配角等
}

// Factory 按用户解析 LLM 客户端与默认模型。密钥优先取用户托管密钥；
// 开发模式下允许回退到 .env 的 DEEPSEEK_API_KEY（仅供演示种子账号）。
type Factory struct {
	db             *zcdb.DBDao
	keys           *apikey.Service
	defaultKey     string
	defaultBaseURL string
	models         Models
	devMode        bool
}

// NewFactory 构造。
func NewFactory(db *zcdb.DBDao, keys *apikey.Service, defaultKey, defaultBaseURL, strong, fast string, devMode bool) *Factory {
	return &Factory{
		db:             db,
		keys:           keys,
		defaultKey:     defaultKey,
		defaultBaseURL: defaultBaseURL,
		models:         Models{Strong: strong, Fast: fast},
		devMode:        devMode,
	}
}

// Resolved 解析结果。
type Resolved struct {
	Client *Client
	Models Models
}

// ClientFor 为用户解析可用的客户端。密钥解密仅驻内存，禁止落日志。
func (f *Factory) ClientFor(ctx context.Context, userID int64) (*Resolved, error) {
	plain, baseURL, err := f.keys.Resolve(ctx, userID)
	if err == nil {
		return &Resolved{Client: NewClient(baseURL, plain), Models: f.models}, nil
	}
	if !errors.Is(err, apikey.ErrNotFound) {
		return nil, fmt.Errorf("llm: 解析用户密钥失败: %w", err)
	}
	if !f.devMode || f.defaultKey == "" {
		return nil, ErrNoClient
	}
	// 开发模式回退：使用 .env 中的种子密钥。
	return &Resolved{Client: NewClient(f.defaultBaseURL, f.defaultKey), Models: f.models}, nil
}

// ModelsFor 直接返回默认模型档位（供调度预检使用）。
func (f *Factory) ModelsFor() Models { return f.models }
