// Package db 装配 zcdb 连接池（SQLite，WAL）并执行启动迁移。
package db

import (
	"context"
	_ "embed"
	"fmt"
	"time"

	"github.com/buexplain/zckg/zcdb"
	_ "modernc.org/sqlite" // 注册纯 Go SQLite 驱动（无需 CGO）
)

//go:embed migrations/001_init.sql
var initSQL string

// DefaultDSN 单机演示的默认 SQLite DSN（WAL + 忙等 5s）。
const DefaultDSN = "file:data/story.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"

// Open 建立连接池并返回 DAO。SQLite 单写多读：WAL 模式下写并发由 busy_timeout 排队。
func Open(ctx context.Context, dsn string) (*zcdb.DBDao, func(), error) {
	pool, err := zcdb.NewPool(ctx, zcdb.PoolConfig{
		DriverName:   "sqlite",
		DSN:          dsn,
		MaxOpenConns: 10,
		MaxIdleConns: 10,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("db: 打开 SQLite 失败: %w", err)
	}
	dao, err := zcdb.NewDBDao(zcdb.DBDaoConfig{
		Pool:    pool,
		Dialect: "sqlite",
		OnSQL: func(_ context.Context, _ zcdb.Grammar, elapsed time.Duration, sqlStr string, _ []any) {
			logSlowSQL(elapsed, sqlStr)
		},
		TagName: "",
		Comment: "",
	})
	if err != nil {
		_ = pool.Close()
		return nil, nil, fmt.Errorf("db: 构造 DAO 失败: %w", err)
	}
	cleanup := func() { _ = pool.Close() }
	return dao, cleanup, nil
}

// Migrate 执行启动迁移（幂等）。
func Migrate(ctx context.Context, dao *zcdb.DBDao) error {
	if _, err := dao.Exec(ctx, initSQL); err != nil {
		return fmt.Errorf("db: 迁移失败: %w", err)
	}
	return nil
}
