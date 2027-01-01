package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/buexplain/zckg/zcdb"

	"story/internal/llm"
	"story/internal/story"
)

// loadCharacterCards 读取故事全部角色卡。
func (e *Engine) loadCharacterCards(ctx context.Context, storyID int64) (map[string]*story.CharacterCard, error) {
	var rows []struct {
		CharID string `db:"char_id"`
		Card   string `db:"card"`
	}
	err := e.db.Builder().Table("characters").Where("story_id", "=", storyID).Find(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("engine: 读取角色卡失败: %w", err)
	}
	out := make(map[string]*story.CharacterCard)
	for _, r := range rows {
		var card story.CharacterCard
		if err := json.Unmarshal([]byte(r.Card), &card); err != nil {
			continue
		}
		out[r.CharID] = &card
	}
	return out, nil
}

// loadBible 读取设定库文档。
func (e *Engine) loadBible(ctx context.Context, storyID int64, name string) (string, error) {
	var row struct {
		Content string `db:"content"`
	}
	err := e.db.Builder().Table("bible_docs").
		Where("story_id", "=", storyID).
		Where("name", "=", name).
		First(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("engine: 读取设定 %s 失败: %w", name, err)
	}
	return row.Content, nil
}

// setStatus 更新章节状态。
func (e *Engine) setStatus(ctx context.Context, chapterID int64, status string) error {
	_, err := e.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Status string `db:"status"`
		}{Status: status})
	if err != nil {
		return fmt.Errorf("engine: 状态更新失败: %w", err)
	}
	return nil
}

// saveCheckpoint 落断点。
func (e *Engine) saveCheckpoint(ctx context.Context, chapterID int64, cp Checkpoint) error {
	data, err := json.Marshal(cp)
	if err != nil {
		return fmt.Errorf("engine: checkpoint 序列化失败: %w", err)
	}
	if _, err := e.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Checkpoint string `db:"checkpoint"`
		}{Checkpoint: string(data)}); err != nil {
		return fmt.Errorf("engine: checkpoint 落库失败: %w", err)
	}
	return nil
}

// archiveExisting 重演前归档旧产物（保留最近 3 版，超过则淘汰最旧）。
func (e *Engine) archiveExisting(ctx context.Context, chapterID int64, row ChapterRow) error {
	if row.Transcript == nil && row.Draft == nil {
		return nil
	}
	version := 1
	var last struct {
		Version int `db:"version"`
	}
	if err := e.db.Builder().Table("chapter_archives").
		Where("chapter_id", "=", chapterID).
		OrderBy("version", "DESC").
		First(ctx, &last); err == nil {
		version = last.Version + 1
	}
	archive := struct {
		ChapterID  int64  `db:"chapter_id"`
		Version    int    `db:"version"`
		Transcript string `db:"transcript"`
		Draft      string `db:"draft"`
	}{ChapterID: chapterID, Version: version,
		Transcript: derefOrEmpty(row.Transcript), Draft: derefOrEmpty(row.Draft)}
	if _, err := e.db.Builder().Table("chapter_archives").Insert(ctx, archive); err != nil {
		return fmt.Errorf("engine: 归档失败: %w", err)
	}
	// 淘汰最旧版本，只保留最近 3 版。
	var olds []struct {
		ID int64 `db:"id"`
	}
	if err := e.db.Builder().Table("chapter_archives").
		Where("chapter_id", "=", chapterID).
		OrderBy("version", "DESC").
		Find(ctx, &olds); err == nil && len(olds) > 3 {
		for _, old := range olds[3:] {
			_, _ = e.db.Builder().Table("chapter_archives").Where("id", "=", old.ID).Delete(ctx)
		}
	}
	// 清空主字段，避免新演绎前的旧数据残留。
	_, _ = e.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Transcript *string `db:"transcript"`
			Draft      *string `db:"draft"`
		}{Transcript: nil, Draft: nil})
	return nil
}

// recordEngineUsage 记账（引擎侧）。
func recordEngineUsage(ctx context.Context, db *zcdb.DBDao, userID, storyID int64, agentName, model, promptVersion string, u llm.Usage) {
	if u.TotalTokens == 0 {
		return
	}
	_, _ = db.Builder().Table("token_usage").Insert(ctx, struct {
		UserID        int64  `db:"user_id"`
		StoryID       int64  `db:"story_id"`
		Agent         string `db:"agent"`
		Model         string `db:"model"`
		PromptVersion string `db:"prompt_version"`
		TokensIn      int    `db:"tokens_in"`
		TokensOut     int    `db:"tokens_out"`
	}{UserID: userID, StoryID: storyID, Agent: agentName, Model: model, PromptVersion: promptVersion,
		TokensIn: u.PromptTokens, TokensOut: u.CompletionTokens})
}

func slogError(msg string, err error) {
	slog.Default().Error(msg, "err", err)
}

// derefOrEmpty 空指针返回空串。
func derefOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ---- 文本装配辅助 ----

func joinOrDefault(list []string, fallback string) string {
	if len(list) == 0 {
		return fallback
	}
	return strings.Join(list, "、")
}

func sceneOf(mats story.Materials, idx int) story.Scene {
	if len(mats.Scenes) == 0 {
		return story.Scene{Location: "未指定", Time: "未指定"}
	}
	if idx < len(mats.Scenes) {
		return mats.Scenes[idx]
	}
	return mats.Scenes[len(mats.Scenes)-1]
}

func sceneDigest(s story.Scene) string {
	return fmt.Sprintf("%s·%s（%s；%s）", s.Location, s.Time, s.Environment, s.Atmosphere)
}

// roundsDigest 提取最近 N 轮的发言摘要，供角色上下文注入。
func roundsDigest(rounds []Round, lastN int) string {
	if len(rounds) == 0 {
		return "（本章开场，此前无内容）"
	}
	var b strings.Builder
	start := 0
	if len(rounds) > lastN {
		start = len(rounds) - lastN
	}
	for _, r := range rounds[start:] {
		for _, en := range r.Entries {
			switch {
			case en.Line != "":
				b.WriteString("- " + en.Agent + "：" + firstLine(en.Line, 80) + "\n")
			case en.Verdict != "":
				b.WriteString("- 世界引擎：" + en.Verdict + "\n")
			}
		}
	}
	return b.String()
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(strings.SplitN(s, "\n", 2)[0])
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "……"
}

// modelsFor 模型分级路由：主角用强模型（决策与台词质量），配角用快模型。
func modelsFor(resolved *llm.Resolved, isProtagonist bool) string {
	if isProtagonist {
		return resolved.Models.Strong
	}
	return resolved.Models.Fast
}
