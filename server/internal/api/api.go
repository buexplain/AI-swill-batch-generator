// Package api 装配全部 HTTP 路由与处理器。
package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/buexplain/zckg/zchttp"

	"story/internal/apikey"
	"story/internal/auth"
	"story/internal/engine"
	"story/internal/export"
	"story/internal/llm"
	"story/internal/story"
	"story/internal/usage"
	"story/internal/user"
)

// Deps 路由层依赖集合。
type Deps struct {
	Auth    *auth.Service
	Users   *user.Service
	Keys    KeysService
	Usage   UsageService
	Stories *story.Service
	LLM     *llm.Factory
	Engine  *engine.Engine
	Exports *export.Service
}

// KeysService 密钥托管对路由层暴露的窄接口。
type KeysService interface {
	Add(ctx context.Context, userID int64, req apikey.AddReq) (int64, error)
	List(ctx context.Context, userID int64) ([]apikey.Item, error)
	Delete(ctx context.Context, userID, id int64) error
}

// UsageService 用量账本对路由层暴露的窄接口。
type UsageService interface {
	SumForUser(ctx context.Context, userID int64) (usage.Summary, error)
}

// StatusError 携带 HTTP 状态码的业务错误，由统一 OnError 提取。
type StatusError struct {
	Status int
	Msg    string
	Err    error
}

// NewStatusError 构造。
func NewStatusError(status int, msg string, err error) *StatusError {
	return &StatusError{Status: status, Msg: msg, Err: err}
}

func (e *StatusError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Msg, e.Err)
	}
	return e.Msg
}

func (e *StatusError) Unwrap() error { return e.Err }

// NewRouter 构建业务路由。
func NewRouter(d Deps) *zchttp.Router {
	r := zchttp.NewRouter()

	r.GET("/healthz", func(_ context.Context, _ struct{}) (struct{}, error) { return struct{}{}, nil })
	r.POST("/auth/code", sendCode(d))
	r.POST("/auth/login", login(d))

	me := r.Group("/me", d.Auth.Middleware())
	me.GET("/api-keys", listKeys(d))
	me.POST("/api-keys", addKey(d))
	me.DELETE("/api-keys/{id}", deleteKey(d))
	me.GET("/usage", myUsage(d))

	if d.Stories != nil {
		registerStoryRoutes(r, d)
	}
	return r
}

// ---- 请求/响应结构 ----

type sendCodeReq struct {
	Email string `json:"email" nonzero:"true"`
}

type sendCodeRes struct {
	Sent bool `json:"sent"`
}

type loginReq struct {
	Email string `json:"email" nonzero:"true"`
	Code  string `json:"code" nonzero:"true"`
}

type loginRes struct {
	Token  string `json:"token"`
	UserID int64  `json:"user_id"`
}

type addKeyReq struct {
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url" nonzero:"true"`
	APIKey   string `json:"api_key" nonzero:"true"`
}

type addKeyRes struct {
	ID int64 `json:"id"`
}

type deleteKeyReq struct {
	ID int64 `json:"id" nonzero:"true"`
}

type deleteKeyRes struct {
	Deleted bool `json:"deleted"`
}

type listKeysRes struct {
	Items []apikeyItem `json:"items"`
}

type apikeyItem struct {
	ID       int64  `json:"id"`
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url"`
	KeyMask  string `json:"key_mask"`
}

type usageRes struct {
	TotalTokensIn  int64 `json:"total_tokens_in"`
	TotalTokensOut int64 `json:"total_tokens_out"`
}

// ---- 处理器 ----

func sendCode(d Deps) func(context.Context, sendCodeReq) (sendCodeRes, error) {
	return func(ctx context.Context, req sendCodeReq) (sendCodeRes, error) {
		email := strings.ToLower(strings.TrimSpace(req.Email))
		if !strings.Contains(email, "@") {
			return sendCodeRes{}, NewStatusError(http.StatusBadRequest, "邮箱格式非法", nil)
		}
		if err := d.Auth.IssueCode(ctx, email); err != nil {
			return sendCodeRes{}, err
		}
		return sendCodeRes{Sent: true}, nil
	}
}

func login(d Deps) func(context.Context, loginReq) (loginRes, error) {
	return func(ctx context.Context, req loginReq) (loginRes, error) {
		email := strings.ToLower(strings.TrimSpace(req.Email))
		if !d.Auth.Verify(email, req.Code) {
			return loginRes{}, NewStatusError(http.StatusBadRequest, "验证码错误或已过期", nil)
		}
		userID, err := d.Users.FindOrCreate(ctx, email)
		if err != nil {
			return loginRes{}, err
		}
		token, err := d.Auth.Sign(userID)
		if err != nil {
			return loginRes{}, err
		}
		return loginRes{Token: token, UserID: userID}, nil
	}
}

func listKeys(d Deps) func(context.Context, struct{}) (listKeysRes, error) {
	return func(ctx context.Context, _ struct{}) (listKeysRes, error) {
		items, err := d.Keys.List(ctx, auth.UserIDFromContext(ctx))
		if err != nil {
			return listKeysRes{}, err
		}
		out := make([]apikeyItem, 0, len(items))
		for _, it := range items {
			out = append(out, apikeyItem{ID: it.ID, Provider: it.Provider, BaseURL: it.BaseURL, KeyMask: it.KeyMask})
		}
		return listKeysRes{Items: out}, nil
	}
}

func addKey(d Deps) func(context.Context, addKeyReq) (addKeyRes, error) {
	return func(ctx context.Context, req addKeyReq) (addKeyRes, error) {
		id, err := d.Keys.Add(ctx, auth.UserIDFromContext(ctx), apikey.AddReq{
			Provider: req.Provider, BaseURL: req.BaseURL, APIKey: req.APIKey,
		})
		if err != nil {
			return addKeyRes{}, err
		}
		return addKeyRes{ID: id}, nil
	}
}

func deleteKey(d Deps) func(context.Context, deleteKeyReq) (deleteKeyRes, error) {
	return func(ctx context.Context, req deleteKeyReq) (deleteKeyRes, error) {
		if err := d.Keys.Delete(ctx, auth.UserIDFromContext(ctx), req.ID); err != nil {
			return deleteKeyRes{}, err
		}
		return deleteKeyRes{Deleted: true}, nil
	}
}

func myUsage(d Deps) func(context.Context, struct{}) (usageRes, error) {
	return func(ctx context.Context, _ struct{}) (usageRes, error) {
		sum, err := d.Usage.SumForUser(ctx, auth.UserIDFromContext(ctx))
		if err != nil {
			return usageRes{}, err
		}
		return usageRes{TotalTokensIn: sum.TotalTokensIn, TotalTokensOut: sum.TotalTokensOut}, nil
	}
}
