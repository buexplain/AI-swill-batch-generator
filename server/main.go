// story-platform 服务端入口。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/buexplain/zckg/zcconfig"
	"github.com/buexplain/zckg/zchttp"
	"github.com/buexplain/zckg/zcquit"

	"story/internal/agent"
	"story/internal/api"
	"story/internal/apikey"
	"story/internal/auth"
	"story/internal/config"
	"story/internal/crypto"
	"story/internal/db"
	"story/internal/engine"
	"story/internal/export"
	"story/internal/llm"
	"story/internal/mailsender"
	"story/internal/story"
	"story/internal/usage"
	"story/internal/user"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))

	cfg, err := config.Load(".")
	if err != nil {
		slog.Default().Error("配置加载失败", "err", err)
		os.Exit(1)
	}

	ctx := context.Background()
	if err := os.MkdirAll("data", 0o755); err != nil {
		slog.Default().Error("创建数据目录失败", "err", err)
		os.Exit(1)
	}
	dao, closeDB, err := db.Open(ctx, cfg.DBDSN)
	if err != nil {
		slog.Default().Error("数据库连接失败", "err", err)
		os.Exit(1)
	}
	if err := db.Migrate(ctx, dao); err != nil {
		slog.Default().Error("迁移失败", "err", err)
		os.Exit(1)
	}

	box, err := crypto.NewBox(cfg.MasterKey)
	if err != nil {
		slog.Default().Error("密钥箱构造失败", "err", err)
		os.Exit(1)
	}

	// 验证码投递：SMTP 配置齐全走真发信，否则开发模式（验证码打日志）。
	var mailSender auth.Sender
	switch {
	case cfg.SMTP.Ready:
		mailSender = mailsender.New(mailsender.Config{
			Host: cfg.SMTP.Host, Port: cfg.SMTP.Port,
			Username: cfg.SMTP.Username, Password: cfg.SMTP.Password, From: cfg.SMTP.From,
		})
		slog.Default().Info("SMTP 验证码发信已启用", "host", cfg.SMTP.Host, "port", cfg.SMTP.Port, "from", cfg.SMTP.From)
	case cfg.SMTP.Partial:
		slog.Default().Warn("SMTP 配置不完整（需要 SMTP_HOST/SMTP_USERNAME/SMTP_PASSWORD/SMTP_FROM），退回开发模式：验证码打日志")
	}

	authSvc := auth.NewService(box.JWTSecret(), mailSender)
	users := user.NewService(dao, box)
	keys := apikey.NewService(dao, box)
	meter := usage.NewMeter(dao)

	llmFactory := llm.NewFactory(dao, keys,
		zcconfig.Env[string]("DEEPSEEK_API_KEY", ""),
		zcconfig.Env[string]("DEEPSEEK_BASE_URL", "https://api.deepseek.com"),
		zcconfig.Env[string]("DEEPSEEK_MODEL_STRONG", "deepseek-v4-pro"),
		zcconfig.Env[string]("DEEPSEEK_MODEL_FAST", "deepseek-flash"),
		cfg.DevMode,
	)

	// 演绎引擎与故事领域服务。
	registry, err := agent.LoadTemplates()
	if err != nil {
		slog.Default().Error("prompt 模板加载失败", "err", err)
		os.Exit(1)
	}
	stories := story.NewService(dao, registry)
	eng := engine.New(dao, registry, llmFactory, engine.NewHub())
	exports := export.NewService(dao, "data/exports")

	engine := zchttp.NewEngine()
	// 统一响应：{code, data}；错误按 StatusError 提取状态码。
	// 已直写响应（导出下载、WebSocket 升级）时跳过，避免覆盖。
	engine.OnResponse = func(w http.ResponseWriter, r *http.Request, res any) {
		if zchttp.IsResponseWritten(w) {
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": res})
	}
	engine.OnError = func(w http.ResponseWriter, r *http.Request, err error) {
		if zchttp.IsResponseWritten(w) {
			return
		}
		status := http.StatusInternalServerError
		msg := err.Error()
		var se *api.StatusError
		if errors.As(err, &se) {
			status = se.Status
			msg = se.Msg
		}
		if status == http.StatusInternalServerError {
			slog.Default().Error("请求失败", "err", err, "path", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": -1, "msg": msg})
	}
	engine.Router = api.NewRouter(api.Deps{
		Auth:    authSvc,
		Users:   users,
		Keys:    keys,
		Usage:   meter,
		Stories: stories,
		LLM:     llmFactory,
		Engine:  eng,
		Exports: exports,
	})

	// OpenAPI 文档：路由注册完成后生成一次并缓存。
	doc := zchttp.GenerateOpenAPI(engine.Router, zchttp.OpenAPIInfo{
		Title:       "Story Platform API",
		Description: "小说故事演绎平台",
		Version:     "0.1.0",
	})
	docJSON, err := json.Marshal(doc)
	if err != nil {
		slog.Default().Error("OpenAPI 生成失败", "err", err)
		os.Exit(1)
	}
	engine.Router.GET("/doc", func(ctx context.Context, _ struct{}) (struct{}, error) {
		w, _ := zchttp.ResponseWriterFromContext(ctx)
		w.Header().Set("Content-Type", "application/json")
		_, werr := w.Write(docJSON)
		return struct{}{}, werr
	})

	// 分级清理：先关 HTTP 等待在途请求，再关数据库池。
	// 根处理器：/ 与 /assets/* 走嵌入前端，其余交给 zchttp 引擎。
	server := &http.Server{Addr: cfg.Addr, Handler: newRootHandler(engine)}
	zcquit.AddSigHandler(1, func(_ os.Signal) {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Default().Error("HTTP 关闭失败", "err", err)
		}
	})
	zcquit.AddSigHandler(2, func(_ os.Signal) {
		closeDB()
	})

	go func() {
		slog.Default().Info("服务启动", "addr", cfg.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Default().Error("HTTP 服务异常退出", "err", err)
			zcquit.Shutdown()
		}
	}()

	zcquit.Listen()
	slog.Default().Info("程序已退出")
}
