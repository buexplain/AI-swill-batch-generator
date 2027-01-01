// Package llm 实现 DeepSeek OpenAI 兼容的 Chat 调用（流式/非流式）与重试分类。
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

var (
	// ErrAuth 认证失败（401/余额不足），重试无意义，调用方须立即终止。
	ErrAuth = errors.New("llm: 认证失败或余额不足")
	// ErrRateLimited 限流（429）。
	ErrRateLimited = errors.New("llm: 触发限流")
	// ErrServer 服务端错误（5xx）。
	ErrServer = errors.New("llm: 服务端错误")
	// ErrNoClient 用户未配置可用密钥。
	ErrNoClient = errors.New("llm: 用户未配置大模型密钥")
)

// Message 一条对话消息。
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Call 一次对话调用的参数。
type Call struct {
	Model       string
	Messages    []Message
	Temperature float64
	MaxTokens   int
	JSONMode    bool // response_format json_object
}

// Usage token 用量（对齐 DeepSeek usage 字段的常用子集）。
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Client 单个用户密钥对应的 DeepSeek 客户端。
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// NewClient 构造。baseURL 形如 https://api.deepseek.com。
func NewClient(baseURL, apiKey string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http:    &http.Client{Timeout: 5 * time.Minute},
	}
}

// chatRequest OpenAI 兼容请求体。
type chatRequest struct {
	Model          string    `json:"model"`
	Messages       []Message `json:"messages"`
	Temperature    float64   `json:"temperature,omitempty"`
	MaxTokens      int       `json:"max_tokens,omitempty"`
	Stream         bool      `json:"stream,omitempty"`
	ResponseFormat *struct {
		Type string `json:"type"`
	} `json:"response_format,omitempty"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`
}

// chatResponse 非流式响应体（仅取所需字段）。
type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage Usage `json:"usage"`
}

// chatChunk 流式响应块。
type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
}

// Chat 非流式调用：返回完整文本与用量。429/5xx 指数退避重试 3 次，401 直接失败。
func (c *Client) Chat(ctx context.Context, call Call) (string, Usage, error) {
	var usage Usage
	content, err := c.withRetry(ctx, func() (string, error) {
		body := c.buildBody(call, false)
		text, u, retryableErr := c.doOnce(ctx, body, false, nil)
		usage = u
		return text, retryableErr
	})
	if err != nil {
		return "", usage, err
	}
	return content, usage, nil
}

// ChatStream 流式调用：onDelta 逐增量回调（打字机），返回完整文本与用量。
// onDelta 在独立 goroutine 上不会被并发调用；ctx 取消时尽快返回。
func (c *Client) ChatStream(ctx context.Context, call Call, onDelta func(delta string)) (string, Usage, error) {
	var usage Usage
	content, err := c.withRetry(ctx, func() (string, error) {
		var full strings.Builder
		body := c.buildBody(call, true)
		_, u, retryableErr := c.doOnce(ctx, body, true, func(delta string) {
			full.WriteString(delta)
			if onDelta != nil {
				onDelta(delta)
			}
		})
		usage = u
		if retryableErr != nil {
			return "", retryableErr
		}
		return full.String(), nil
	})
	if err != nil {
		return "", usage, err
	}
	return content, usage, nil
}

func (c *Client) buildBody(call Call, stream bool) []byte {
	req := chatRequest{
		Model:       call.Model,
		Messages:    call.Messages,
		Temperature: call.Temperature,
		MaxTokens:   call.MaxTokens,
		Stream:      stream,
	}
	if call.JSONMode {
		req.ResponseFormat = &struct {
			Type string `json:"type"`
		}{Type: "json_object"}
	}
	if stream {
		req.StreamOptions = &struct {
			IncludeUsage bool `json:"include_usage"`
		}{IncludeUsage: true}
	}
	data, _ := json.Marshal(req)
	return data
}

// doOnce 执行一次 HTTP 调用。流式时每收到增量调用 onDelta，最终返回拼接文本。
func (c *Client) doOnce(ctx context.Context, body []byte, stream bool, onDelta func(string)) (string, Usage, error) {
	var usage Usage
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", usage, fmt.Errorf("llm: 构造请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.http.Do(req)
	if err != nil {
		return "", usage, fmt.Errorf("llm: 请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusPaymentRequired {
		return "", usage, ErrAuth
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return "", usage, ErrRateLimited
	}
	if resp.StatusCode >= 500 {
		return "", usage, fmt.Errorf("%w: http %d", ErrServer, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return "", usage, fmt.Errorf("llm: http %d: %s", resp.StatusCode, string(msg))
	}

	if !stream {
		var out chatResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return "", usage, fmt.Errorf("llm: 解析响应失败: %w", err)
		}
		usage = out.Usage
		content := ""
		if len(out.Choices) > 0 {
			content = out.Choices[0].Message.Content
		}
		return content, usage, nil
	}

	text, serr := c.readSSE(resp.Body, onDelta, &usage)
	return text, usage, serr
}

// readSSE 解析 data: {...} 行直到 [DONE]。
func (c *Client) readSSE(body io.Reader, onDelta func(string), usage *Usage) (string, error) {
	var full strings.Builder
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}
		var chunk chatChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Usage != nil {
			*usage = *chunk.Usage
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" && onDelta != nil {
				onDelta(choice.Delta.Content)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return full.String(), fmt.Errorf("llm: 读取流失败: %w", err)
	}
	return full.String(), nil
}

// retryDelays 指数退避：1s / 4s / 16s。
var retryDelays = []time.Duration{time.Second, 4 * time.Second, 16 * time.Second}

// withRetry 对可重试错误（429/5xx/网络）按预算重试；ErrAuth 直接透出。
func (c *Client) withRetry(ctx context.Context, fn func() (string, error)) (string, error) {
	var lastErr error
	for attempt := 0; attempt <= len(retryDelays); attempt++ {
		result, err := fn()
		if err == nil {
			return result, nil
		}
		lastErr = err
		if errors.Is(err, ErrAuth) {
			return "", err
		}
		if attempt < len(retryDelays) {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(retryDelays[attempt]):
			}
		}
	}
	return "", lastErr
}
