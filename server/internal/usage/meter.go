// Package usage 实现 token 用量账本。
package usage

import (
	"context"
	"fmt"
	"time"

	"github.com/buexplain/zckg/zcdb"

	"story/internal/llm"
)

// Meter 把每次 LLM 调用的用量写入 token_usage。
type Meter struct {
	db  *zcdb.DBDao
	now func() time.Time
}

// NewMeter 构造。
func NewMeter(db *zcdb.DBDao) *Meter {
	return &Meter{db: db, now: time.Now}
}

// Record 记一条用量流水。
func (m *Meter) Record(ctx context.Context, userID, storyID int64, agent, model, promptVersion string, u llm.Usage) error {
	if u.TotalTokens == 0 {
		return nil
	}
	row := struct {
		UserID        int64  `db:"user_id"`
		StoryID       int64  `db:"story_id"`
		Agent         string `db:"agent"`
		Model         string `db:"model"`
		PromptVersion string `db:"prompt_version"`
		TokensIn      int    `db:"tokens_in"`
		TokensOut     int    `db:"tokens_out"`
	}{
		UserID:        userID,
		StoryID:       storyID,
		Agent:         agent,
		Model:         model,
		PromptVersion: promptVersion,
		TokensIn:      u.PromptTokens,
		TokensOut:     u.CompletionTokens,
	}
	if _, err := m.db.Builder().Table("token_usage").Insert(ctx, row); err != nil {
		return fmt.Errorf("usage: 记账失败: %w", err)
	}
	return nil
}

// Summary 用量汇总视图。
type Summary struct {
	TotalTokensIn  int64 `json:"total_tokens_in"`
	TotalTokensOut int64 `json:"total_tokens_out"`
}

// SumForUser 汇总某用户的总用量。
func (m *Meter) SumForUser(ctx context.Context, userID int64) (Summary, error) {
	var row struct {
		In  int64 `db:"tin"`
		Out int64 `db:"tout"`
	}
	err := m.db.Builder().Table("token_usage").
		SelectRaw("COALESCE(SUM(tokens_in),0) AS tin, COALESCE(SUM(tokens_out),0) AS tout").
		Where("user_id", "=", userID).
		First(ctx, &row)
	if err != nil {
		return Summary{}, fmt.Errorf("usage: 汇总失败: %w", err)
	}
	return Summary{TotalTokensIn: row.In, TotalTokensOut: row.Out}, nil
}
