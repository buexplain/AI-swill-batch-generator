package db

import (
	"log/slog"
	"time"
)

// slowSQLThreshold 超过该耗时的 SQL 记为慢查询。
const slowSQLThreshold = 500 * time.Millisecond

func logSlowSQL(elapsed time.Duration, sqlStr string) {
	if elapsed >= slowSQLThreshold {
		slog.Default().Warn("慢 SQL", "elapsed", elapsed, "sql", sqlStr)
	}
}
