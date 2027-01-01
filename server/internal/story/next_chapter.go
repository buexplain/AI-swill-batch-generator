package story

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"story/internal/llm"
)

// DraftNextChapter 在最后一章定稿后，由导演起草下一章的演绎材料。
// 幂等规则：
//   - 最后一章未定稿 → 拒绝
//   - 下一章已存在且非失败残留 → 拒绝（ErrNextExists）
//   - 下一章存在但状态是 planned/material_failed（上次起草失败）→ 复用该行重试
func (s *Service) DraftNextChapter(ctx context.Context, client *llm.Client, models llm.Models, userID, storyID int64) (int64, error) {
	if _, err := s.getOwned(ctx, userID, storyID); err != nil {
		return 0, err
	}
	var chapters []ChapterFull
	if err := s.db.Builder().Table("chapters").
		Where("story_id", "=", storyID).
		OrderBy("num", "ASC").
		Find(ctx, &chapters); err != nil {
		return 0, fmt.Errorf("story: 章节查询失败: %w", err)
	}
	if len(chapters) == 0 {
		return 0, errors.New("story: 故事尚未初始化完成")
	}
	last := chapters[len(chapters)-1]
	if last.Status != StatusFinal {
		return 0, fmt.Errorf("story: 最后一章（第%d章）尚未定稿，无法起草下一章", last.Num)
	}
	nextNum := last.Num + 1
	var reuse *ChapterFull
	for i := range chapters {
		if chapters[i].Num == nextNum {
			if chapters[i].Status != StatusPlanned && chapters[i].Status != StatusMaterialGen && chapters[i].Status != "material_failed" {
				return 0, ErrNextExists
			}
			reuse = &chapters[i]
		}
	}

	// 装配材料：设定库 + 卷纲 + 大事记 + 上一章结局摘要 + 角色卡 + 上一章个人流水。
	world, _ := s.bibleDoc(ctx, storyID, "world")
	outline, _ := s.bibleDoc(ctx, storyID, "volume-1")
	eventsLedger, _ := s.bibleDoc(ctx, storyID, "events-ledger")
	power, _ := s.bibleDoc(ctx, storyID, "power-system")
	factions, _ := s.bibleDoc(ctx, storyID, "factions")

	type cardRow struct {
		Card string `db:"card"`
	}
	var raws []cardRow
	_ = s.db.Builder().Table("characters").Where("story_id", "=", storyID).Find(ctx, &raws)
	var cards []CharacterCard
	for _, r := range raws {
		var c CharacterCard
		if err := json.Unmarshal([]byte(r.Card), &c); err == nil {
			cards = append(cards, c)
		}
	}

	ledger := s.ledgerDigest(ctx, storyID, last.Num)
	prevDigest := truncate(derefOrEmpty(last.Draft), 1200)
	if prevDigest == "" {
		prevDigest = truncate(derefOrEmpty(last.Transcript), 1200)
	}

	tpl, err := s.registry.Get("chapter-planner")
	if err != nil {
		return 0, err
	}
	input := fmt.Sprintf(
		"【卷纲】\n%s\n\n【世界观】\n%s\n\n【力量体系】\n%s\n\n【势力】\n%s\n\n【大事记（含此前每章实际结局）】\n%s\n\n【角色卡】\n%s\n\n【第%d章《%s》结局摘要】\n%s\n\n【第%d章个人流水账】\n%s\n\n请规划第%d章。",
		outline, world, power, factions, truncate(eventsLedger, 3000),
		charactersDigest(cards), last.Num, last.Title, prevDigest, last.Num, ledger, nextNum,
	)

	// 占位行：让前端立刻看到「材料生成中」。
	title := fmt.Sprintf("第%d章", nextNum)
	status := StatusMaterialGen
	if reuse != nil {
		title = reuse.Title
	}
	var chapterID int64
	if reuse != nil {
		chapterID = reuse.ID
		if _, err := s.db.Builder().Table("chapters").Where("id", "=", chapterID).
			Update(ctx, struct {
				Status string `db:"status"`
			}{Status: status}); err != nil {
			return 0, fmt.Errorf("story: 章节状态更新失败: %w", err)
		}
	} else {
		chapterID, err = s.db.Builder().Table("chapters").InsertGetId(ctx, struct {
			StoryID int64  `db:"story_id"`
			Num     int    `db:"num"`
			Title   string `db:"title"`
			Status  string `db:"status"`
		}{StoryID: storyID, Num: nextNum, Title: title, Status: status})
		if err != nil {
			return 0, fmt.Errorf("story: 章节行创建失败: %w", err)
		}
	}

	fail := func(err error) (int64, error) {
		_, _ = s.db.Builder().Table("chapters").Where("id", "=", chapterID).
			Update(ctx, struct {
				Status string `db:"status"`
			}{Status: "material_failed"})
		return chapterID, err
	}

	planRaw, usage, err := client.Chat(ctx, llm.Call{
		Model: models.Strong,
		Messages: []llm.Message{
			{Role: "system", Content: tpl.System},
			{Role: "user", Content: input},
		},
		JSONMode: true,
	})
	if err != nil {
		return fail(fmt.Errorf("story: 下一章章纲生成失败: %w", err))
	}
	recordUsage(ctx, s.db, userID, storyID, "director", models.Strong, tpl.Version, usage)

	plan, err := parseJSON[OutlineChapter](planRaw)
	if err != nil {
		return fail(fmt.Errorf("story: 下一章章纲解析失败: %w", err))
	}
	if plan.Title == "" {
		plan.Title = title
	}

	materials := Materials{
		Chapter:        nextNum,
		ChapterTitle:   plan.Title,
		DirectorBrief:  DirectorBrief{Goal: plan.Brief, Beats: []string{"承接", "推进", "转折", "收束"}, Tone: "承接上一章结局，节奏渐紧"},
		Scenes:         plan.Scenes,
		CharacterPlans: plan.CharacterPlans,
		Events:         plan.Events,
	}
	for i := range materials.Scenes {
		if materials.Scenes[i].ID == "" {
			materials.Scenes[i].ID = fmt.Sprintf("s%d", i+1)
		}
	}
	for i := range materials.Events {
		if materials.Events[i].ID == "" {
			materials.Events[i].ID = fmt.Sprintf("e%d", i+1)
		}
	}
	data, err := json.Marshal(materials)
	if err != nil {
		return fail(fmt.Errorf("story: 材料序列化失败: %w", err))
	}
	if _, err := s.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Title     string `db:"title"`
			Status    string `db:"status"`
			Materials string `db:"materials"`
		}{Title: plan.Title, Status: StatusMaterialReady, Materials: string(data)}); err != nil {
		return 0, fmt.Errorf("story: 下一章材料写入失败: %w", err)
	}
	return chapterID, nil
}

// ErrNextExists 下一章已存在且不可重试。
var ErrNextExists = errors.New("story: 下一章已存在")

// GetChapterRow 读取章节行（内部用途：定稿自动起草定位 story_id）。
func (s *Service) GetChapterRow(ctx context.Context, chapterID int64) (*ChapterFull, error) {
	var row ChapterFull
	err := s.db.Builder().Table("chapters").Where("id", "=", chapterID).First(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("story: 章节查询失败: %w", err)
	}
	return &row, nil
}

// bibleDoc 读取单篇设定。
func (s *Service) bibleDoc(ctx context.Context, storyID int64, name string) (string, error) {
	var row BibleDoc
	err := s.db.Builder().Table("bible_docs").
		Where("story_id", "=", storyID).
		Where("name", "=", name).
		First(ctx, &row)
	if err != nil {
		return "", err
	}
	return row.Content, nil
}

// ledgerDigest 上一章的个人流水摘要（角色视角连续性的关键输入）。
func (s *Service) ledgerDigest(ctx context.Context, storyID int64, chapter int) string {
	var rows []struct {
		CharID  string `db:"char_id"`
		Summary string `db:"summary"`
	}
	_ = s.db.Builder().Table("character_ledger").
		Where("story_id", "=", storyID).
		Where("chapter", "=", chapter).
		Find(ctx, &rows)
	out := ""
	for _, r := range rows {
		out += fmt.Sprintf("- %s：%s\n", r.CharID, truncate(r.Summary, 300))
	}
	return out
}
