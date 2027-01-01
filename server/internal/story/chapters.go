package story

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ChapterView 章节列表项（不含大字段）。
type ChapterView struct {
	ID      int64  `db:"id" json:"id"`
	StoryID int64  `db:"story_id" json:"story_id"`
	Num     int    `db:"num" json:"num"`
	Title   string `db:"title" json:"title"`
	Status  string `db:"status" json:"status"`
}

// ChapterFull 章节完整行（含大字段原文）。
type ChapterFull struct {
	ID         int64   `db:"id" json:"id"`
	StoryID    int64   `db:"story_id" json:"story_id"`
	Num        int     `db:"num" json:"num"`
	Title      string  `db:"title" json:"title"`
	Status     string  `db:"status" json:"status"`
	Materials  *string `db:"materials" json:"-"`
	Transcript *string `db:"transcript" json:"-"`
	Draft      *string `db:"draft" json:"-"`
	Checkpoint *string `db:"checkpoint" json:"-"`
	UpdatedAt  string  `db:"updated_at" json:"updated_at"`
}

// BibleDoc 设定库文档视图。
type BibleDoc struct {
	Name    string `db:"name" json:"name"`
	Content string `db:"content" json:"content"`
}

// ListChapters 章节列表。
func (s *Service) ListChapters(ctx context.Context, userID, storyID int64) ([]ChapterView, error) {
	if _, err := s.getOwned(ctx, userID, storyID); err != nil {
		return nil, err
	}
	var rows []ChapterView
	err := s.db.Builder().Table("chapters").
		Where("story_id", "=", storyID).
		OrderBy("num", "ASC").
		Find(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("story: 章节列表查询失败: %w", err)
	}
	return rows, nil
}

// chapterOwned 校验归属并读取章节完整行。
func (s *Service) chapterOwned(ctx context.Context, userID, chapterID int64) (*ChapterFull, error) {
	var row ChapterFull
	err := s.db.Builder().Table("chapters").Where("id", "=", chapterID).First(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("story: 章节查询失败: %w", err)
	}
	var st StoryRow
	err = s.db.Builder().Table("stories").Where("id", "=", row.StoryID).First(ctx, &st)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && st.UserID != userID) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("story: 故事查询失败: %w", err)
	}
	return &row, nil
}

// ChapterOwner 校验章节归属，返回 storyID 与章号（演绎引擎/WS 鉴权用）。
func (s *Service) ChapterOwner(ctx context.Context, userID, chapterID int64) (int64, int, error) {
	row, err := s.chapterOwned(ctx, userID, chapterID)
	if err != nil {
		return 0, 0, err
	}
	return row.StoryID, row.Num, nil
}

// GetMaterials 读取章节演绎材料。
func (s *Service) GetMaterials(ctx context.Context, userID, chapterID int64) (*Materials, *ChapterFull, error) {
	row, err := s.chapterOwned(ctx, userID, chapterID)
	if err != nil {
		return nil, nil, err
	}
	if row.Materials == nil || *row.Materials == "" {
		return nil, nil, fmt.Errorf("story: 章节材料为空")
	}
	var mats Materials
	if err := json.Unmarshal([]byte(*row.Materials), &mats); err != nil {
		return nil, nil, fmt.Errorf("story: 材料解析失败: %w", err)
	}
	return &mats, row, nil
}

// PatchMaterialsReq 材料修正入参（支持的字段级修正；nil 字段不动）。
type PatchMaterialsReq struct {
	ChapterTitle   *string             `json:"chapter_title"`
	Goal           *string             `json:"goal"`
	Tone           *string             `json:"tone"`
	Beats          []string            `json:"beats"`
	SceneOverrides map[string]*Scene   `json:"scene_overrides"` // scene_id → 场景卡整体替换
	Intent         map[string]string   `json:"intent"`          // char_id → 意图替换
	KnowsAdd       map[string][]string `json:"knows_add"`       // char_id → 追加 knows
	MustNotKnowAdd map[string][]string `json:"must_not_know_add"`
}

// PatchMaterials 应用用户材料修正：写入 user_edits diff、材料回到 material_ready、清除断点（改动需重演）。
func (s *Service) PatchMaterials(ctx context.Context, userID, chapterID int64, req PatchMaterialsReq) (*Materials, error) {
	row, err := s.chapterOwned(ctx, userID, chapterID)
	if err != nil {
		return nil, err
	}
	if row.Materials == nil || *row.Materials == "" {
		return nil, fmt.Errorf("story: 章节材料为空")
	}
	var mats Materials
	if err := json.Unmarshal([]byte(*row.Materials), &mats); err != nil {
		return nil, fmt.Errorf("story: 材料解析失败: %w", err)
	}

	edits := []UserEdit{}
	now := time.Now().Format(time.RFC3339)
	mark := func(field, old, new string) {
		if old != new {
			edits = append(edits, UserEdit{Field: field, Original: old, Revised: new, EditedAt: now})
		}
	}

	if req.ChapterTitle != nil {
		mark("chapter_title", row.Title, *req.ChapterTitle)
		mats.ChapterTitle = *req.ChapterTitle
	}
	if req.Goal != nil {
		mark("director_brief.goal", mats.DirectorBrief.Goal, *req.Goal)
		mats.DirectorBrief.Goal = *req.Goal
	}
	if req.Tone != nil {
		mark("director_brief.tone", mats.DirectorBrief.Tone, *req.Tone)
		mats.DirectorBrief.Tone = *req.Tone
	}
	if req.Beats != nil {
		mark("director_brief.beats", fmt.Sprint(mats.DirectorBrief.Beats), fmt.Sprint(req.Beats))
		mats.DirectorBrief.Beats = req.Beats
	}
	for i := range mats.CharacterPlans {
		plan := &mats.CharacterPlans[i]
		if v, ok := req.Intent[plan.CharID]; ok {
			mark("plan."+plan.CharID+".intent", plan.Intent, v)
			plan.Intent = v
		}
		if add, ok := req.KnowsAdd[plan.CharID]; ok && len(add) > 0 {
			mark("plan."+plan.CharID+".knows", fmt.Sprint(plan.Knows), fmt.Sprint(append(plan.Knows, add...)))
			plan.Knows = appendUnique(plan.Knows, add)
		}
		if add, ok := req.MustNotKnowAdd[plan.CharID]; ok && len(add) > 0 {
			mark("plan."+plan.CharID+".must_not_know", fmt.Sprint(plan.MustNotKnow), fmt.Sprint(append(plan.MustNotKnow, add...)))
			plan.MustNotKnow = appendUnique(plan.MustNotKnow, add)
		}
	}
	for id, sc := range req.SceneOverrides {
		for i := range mats.Scenes {
			if mats.Scenes[i].ID != id {
				continue
			}
			old, _ := json.Marshal(mats.Scenes[i])
			newS, _ := json.Marshal(*sc)
			mark("scene."+id, string(old), string(newS))
			keepID := mats.Scenes[i].ID
			sc.ID = keepID
			mats.Scenes[i] = *sc
		}
	}

	if len(edits) == 0 {
		return &mats, nil // 无变化不落库
	}
	mats.UserEdits = append(mats.UserEdits, edits...)

	data, err := json.Marshal(mats)
	if err != nil {
		return nil, fmt.Errorf("story: 材料序列化失败: %w", err)
	}
	title := row.Title
	if req.ChapterTitle != nil {
		title = *req.ChapterTitle
	}
	if _, err := s.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Title      string  `db:"title"`
			Status     string  `db:"status"`
			Materials  string  `db:"materials"`
			Checkpoint *string `db:"checkpoint"`
		}{Title: title, Status: StatusMaterialReady, Materials: string(data), Checkpoint: nil}); err != nil {
		return nil, fmt.Errorf("story: 材料更新失败: %w", err)
	}
	return &mats, nil
}

// derefOrEmpty 空指针返回空串。
func derefOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// PatchMaterials 无变化时 appendUnique 去重追加。
func appendUnique(base, add []string) []string {
	seen := map[string]bool{}
	for _, v := range base {
		seen[v] = true
	}
	for _, v := range add {
		if !seen[v] {
			base = append(base, v)
			seen[v] = true
		}
	}
	return base
}

// GetTranscript 流水原文。
func (s *Service) GetTranscript(ctx context.Context, userID, chapterID int64) (string, error) {
	row, err := s.chapterOwned(ctx, userID, chapterID)
	if err != nil {
		return "", err
	}
	return derefOrEmpty(row.Transcript), nil
}

// GetDraft 正文草稿原文。
func (s *Service) GetDraft(ctx context.Context, userID, chapterID int64) (string, error) {
	row, err := s.chapterOwned(ctx, userID, chapterID)
	if err != nil {
		return "", err
	}
	return derefOrEmpty(row.Draft), nil
}

// PatchDraft 用户手动改稿：写回 draft，状态置 draft_ready，清除断点。
func (s *Service) PatchDraft(ctx context.Context, userID, chapterID int64, draft string) error {
	row, err := s.chapterOwned(ctx, userID, chapterID)
	if err != nil {
		return err
	}
	status := StatusDraftReady
	if row.Status == StatusFinal {
		status = StatusFinal // 已定稿的改稿保持定稿态
	}
	if _, err := s.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Draft      string  `db:"draft"`
			Status     string  `db:"status"`
			Checkpoint *string `db:"checkpoint"`
		}{Draft: draft, Status: status, Checkpoint: nil}); err != nil {
		return fmt.Errorf("story: 正文更新失败: %w", err)
	}
	return nil
}

// Finalize 定稿：正文落定、清除断点、推进故事当前章。
func (s *Service) Finalize(ctx context.Context, userID, chapterID int64) (string, error) {
	row, err := s.chapterOwned(ctx, userID, chapterID)
	if err != nil {
		return "", err
	}
	if row.Draft == nil || *row.Draft == "" {
		return "", errors.New("story: 尚无正文草稿，无法定稿")
	}
	if _, err := s.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Status     string  `db:"status"`
			Checkpoint *string `db:"checkpoint"`
		}{Status: StatusFinal, Checkpoint: nil}); err != nil {
		return "", fmt.Errorf("story: 定稿失败: %w", err)
	}
	_, _ = s.db.Builder().Table("stories").Where("id", "=", row.StoryID).
		Update(ctx, struct {
			CurrentChapter int `db:"current_chapter"`
		}{CurrentChapter: row.Num})
	return StatusFinal, nil
}

// ArchiveVersion 归档版本视图。
type ArchiveVersion struct {
	Version    int    `db:"version" json:"version"`
	HasDraft   bool   `json:"has_draft"`
	ArchivedAt string `db:"archived_at" json:"archived_at"`
}

// Versions 章节归档版本列表（最近 3 版）。
func (s *Service) Versions(ctx context.Context, userID, chapterID int64) ([]ArchiveVersion, error) {
	if _, err := s.chapterOwned(ctx, userID, chapterID); err != nil {
		return nil, err
	}
	var rows []struct {
		Version    int     `db:"version"`
		Draft      *string `db:"draft"`
		ArchivedAt string  `db:"archived_at"`
	}
	err := s.db.Builder().Table("chapter_archives").
		Where("chapter_id", "=", chapterID).
		OrderBy("version", "DESC").
		Find(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("story: 版本查询失败: %w", err)
	}
	out := make([]ArchiveVersion, 0, len(rows))
	for _, r := range rows {
		out = append(out, ArchiveVersion{Version: r.Version, HasDraft: r.Draft != nil && *r.Draft != "", ArchivedAt: r.ArchivedAt})
	}
	return out, nil
}

// Rollback 从归档版本回滚章节产物：恢复 transcript/draft，状态按内容回置，清除断点。
func (s *Service) Rollback(ctx context.Context, userID, chapterID int64, version int) (string, error) {
	row, err := s.chapterOwned(ctx, userID, chapterID)
	if err != nil {
		return "", err
	}
	var arc struct {
		Version    int     `db:"version"`
		Transcript *string `db:"transcript"`
		Draft      *string `db:"draft"`
	}
	err = s.db.Builder().Table("chapter_archives").
		Where("chapter_id", "=", chapterID).
		Where("version", "=", version).
		First(ctx, &arc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("story: 归档版本 %d 不存在", version)
	}
	if err != nil {
		return "", fmt.Errorf("story: 版本查询失败: %w", err)
	}
	status := StatusTranscriptDone
	if arc.Draft != nil && *arc.Draft != "" {
		status = StatusDraftReady
	}
	draft := ""
	if arc.Draft != nil {
		draft = *arc.Draft
	}
	transcript := ""
	if arc.Transcript != nil {
		transcript = *arc.Transcript
	}
	if _, err := s.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Status     string  `db:"status"`
			Transcript string  `db:"transcript"`
			Draft      string  `db:"draft"`
			Checkpoint *string `db:"checkpoint"`
		}{Status: status, Transcript: transcript, Draft: draft, Checkpoint: nil}); err != nil {
		return "", fmt.Errorf("story: 回滚失败: %w", err)
	}
	_ = row
	return status, nil
}

// Bible 设定库文档列表。
func (s *Service) Bible(ctx context.Context, userID, storyID int64) ([]BibleDoc, error) {
	if _, err := s.getOwned(ctx, userID, storyID); err != nil {
		return nil, err
	}
	var rows []BibleDoc
	err := s.db.Builder().Table("bible_docs").
		Where("story_id", "=", storyID).
		OrderBy("id", "ASC").
		Find(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("story: 设定查询失败: %w", err)
	}
	return rows, nil
}

// SetStoryStatus 更新故事状态（初始化流水线失败标记用）。
func (s *Service) SetStoryStatus(ctx context.Context, storyID int64, status string) error {
	_, err := s.db.Builder().Table("stories").Where("id", "=", storyID).
		Update(ctx, struct {
			Status string `db:"status"`
		}{Status: status})
	if err != nil {
		return fmt.Errorf("story: 状态更新失败: %w", err)
	}
	return nil
}
