package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"story/internal/llm"
	"story/internal/story"
)

// runWorldEngine 世界引擎裁决本轮（JSON 输出）。
func (e *Engine) runWorldEngine(ctx context.Context, resolved *llm.Resolved, userID, storyID int64,
	powerSystem string, mats story.Materials, scene story.Scene, beat string, round Round) (*Entry, error) {

	tpl, err := e.registry.Get("world-engine")
	if err != nil {
		return nil, err
	}

	var entriesDesc strings.Builder
	for _, en := range round.Entries {
		if en.Line != "" {
			entriesDesc.WriteString(fmt.Sprintf("[%s] %s\n", en.Agent, firstLine(en.Line, 120)))
		}
	}
	eventsDesc := ""
	for _, ev := range mats.Events {
		eventsDesc += fmt.Sprintf("- %s（预期：%s）\n", ev.Trigger, ev.ExpectedOutcome)
	}

	userPrompt := fmt.Sprintf(
		"当前节拍：%s\n场景：%s\n\n力量体系（裁决依据）：%s\n\n本章事件清单：\n%s\n\n本轮角色行动：\n%s\n\n请裁决本轮行动的成败与事件走向。",
		beat, sceneDigest(scene), truncateText(powerSystem, 1200), eventsDesc, entriesDesc.String())

	call := llm.Call{
		Model:     resolved.Models.Fast,
		Messages:  []llm.Message{{Role: "system", Content: tpl.System}, {Role: "user", Content: userPrompt}},
		JSONMode:  true,
		MaxTokens: 500,
	}
	raw, usage, err := resolved.Client.Chat(ctx, call)
	if err != nil {
		return nil, fmt.Errorf("world-engine: %w", err)
	}
	recordEngineUsage(ctx, e.db, userID, storyID, "world-engine", call.Model, tpl.Version, usage)

	var out struct {
		Verdict  string `json:"verdict"`
		Reason   string `json:"reason"`
		NextHint string `json:"next_hint"`
	}
	if err := json.Unmarshal([]byte(stripFence(raw)), &out); err != nil {
		return &Entry{Agent: "world-engine", Verdict: "裁决解析失败，默认放行", Reason: raw}, nil
	}
	return &Entry{Agent: "world-engine", Verdict: out.Verdict, Reason: out.Reason}, nil
}

// runNarrator 叙事者把流水改写为文学正文（流式）。
func (e *Engine) runNarrator(ctx context.Context, resolved *llm.Resolved, num int,
	mats story.Materials, transcript string, userID, storyID, chapterID int64) (string, error) {

	tpl, err := e.registry.Get("narrator")
	if err != nil {
		return "", err
	}
	turnID := "narrator"
	e.hub.Broadcast(chapterID, Event{Type: "agent_turn_start", TurnID: turnID, Agent: "narrator"})

	userPrompt := fmt.Sprintf(
		"文风指令：%s\n本章标题：第%d章 %s\n基调：%s\n\n以下是本章演绎流水（JSON）：\n%s\n\n请改写为文学正文。",
		mats.DirectorBrief.Tone, num, mats.ChapterTitle, mats.DirectorBrief.Tone,
		truncateText(transcript, 8000))

	call := llm.Call{
		Model:       resolved.Models.Strong,
		Messages:    []llm.Message{{Role: "system", Content: tpl.System}, {Role: "user", Content: userPrompt}},
		Temperature: 0.8,
		MaxTokens:   4096,
	}
	draft, usage, err := resolved.Client.ChatStream(ctx, call, func(delta string) {
		e.hub.Broadcast(chapterID, Event{Type: "agent_delta", TurnID: turnID, Agent: "narrator", Delta: delta})
	})
	if err != nil {
		e.hub.Broadcast(chapterID, Event{Type: "agent_turn_end", TurnID: turnID, Agent: "narrator", Message: "成文失败"})
		return "", fmt.Errorf("narrator: %w", err)
	}
	recordEngineUsage(ctx, e.db, userID, storyID, "narrator", call.Model, tpl.Version, usage)
	e.hub.Broadcast(chapterID, Event{Type: "agent_turn_end", TurnID: turnID, Agent: "narrator", Content: draft})
	return draft, nil
}

// settle 档案官章末结算：角色卡更新、个人流水账、大事记追加。
func (e *Engine) settle(ctx context.Context, resolved *llm.Resolved, userID, storyID int64, chapterNum int,
	mats story.Materials, cards map[string]*story.CharacterCard, transcript string) error {

	tpl, err := e.registry.Get("ledger-settler")
	if err != nil {
		return err
	}
	var cardsDesc strings.Builder
	for _, plan := range mats.CharacterPlans {
		if c := cards[plan.CharID]; c != nil {
			cardsDesc.WriteString(fmt.Sprintf("- %s（%s）：%s\n", plan.CharID, c.Name, c.Persona))
		}
	}

	userPrompt := fmt.Sprintf(
		"出场角色：\n%s\n\n本章演绎流水：\n%s\n\n请结算本章记忆账本。",
		cardsDesc.String(), truncateText(transcript, 8000))

	call := llm.Call{
		Model:     resolved.Models.Fast,
		Messages:  []llm.Message{{Role: "system", Content: tpl.System}, {Role: "user", Content: userPrompt}},
		JSONMode:  true,
		MaxTokens: 2000,
	}
	raw, usage, err := resolved.Client.Chat(ctx, call)
	if err != nil {
		return fmt.Errorf("ledger-settler: %w", err)
	}
	recordEngineUsage(ctx, e.db, userID, storyID, "archive-keeper", call.Model, tpl.Version, usage)

	var out SettleResult
	if err := json.Unmarshal([]byte(stripFence(raw)), &out); err != nil {
		return fmt.Errorf("ledger-settler: JSON 解析失败: %w", err)
	}
	return e.applySettle(ctx, userID, storyID, chapterNum, out)
}

// applySettle 把结算结果写库。
func (e *Engine) applySettle(ctx context.Context, userID, storyID int64, chapterNum int, out SettleResult) error {
	for _, l := range out.Ledger {
		detail, _ := json.Marshal(map[string]any{
			"knows_gained":         l.KnowsGained,
			"relationship_changes": l.RelationshipChanges,
		})
		row := struct {
			StoryID int64  `db:"story_id"`
			CharID  string `db:"char_id"`
			Chapter int    `db:"chapter"`
			Summary string `db:"summary"`
			Detail  string `db:"detail"`
		}{StoryID: storyID, CharID: l.CharID, Chapter: chapterNum, Summary: l.Summary, Detail: string(detail)}
		if _, err := e.db.Builder().Table("character_ledger").Insert(ctx, row); err != nil {
			return fmt.Errorf("engine: 写入流水账失败: %w", err)
		}
	}
	for _, u := range out.CharacterUpdates {
		if c := e.loadCharacterCard(ctx, storyID, u.CharID); c != nil {
			if c.State == nil {
				c.State = map[string]any{}
			}
			for k, v := range u.StatePatch {
				c.State[k] = v
			}
			c.Secrets = append(c.Secrets, u.SecretsAdd...)
			if card, merr := json.Marshal(c); merr == nil {
				_, _ = e.db.Builder().Table("characters").
					Where("story_id", "=", storyID).
					Where("char_id", "=", u.CharID).
					Update(ctx, struct {
						Card string `db:"card"`
					}{Card: string(card)})
			}
		}
	}
	if out.EventsLedgerAppend != "" {
		if err := e.appendEventsLedger(ctx, storyID, chapterNum, out.EventsLedgerAppend); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) loadCharacterCard(ctx context.Context, storyID int64, charID string) *story.CharacterCard {
	var row struct {
		Card string `db:"card"`
	}
	if err := e.db.Builder().Table("characters").
		Where("story_id", "=", storyID).
		Where("char_id", "=", charID).
		First(ctx, &row); err != nil {
		return nil
	}
	var card story.CharacterCard
	if err := json.Unmarshal([]byte(row.Card), &card); err != nil {
		return nil
	}
	return &card
}

// appendEventsLedger 追加大事记。
func (e *Engine) appendEventsLedger(ctx context.Context, storyID int64, chapterNum int, entry string) error {
	existing, _ := e.loadBible(ctx, storyID, "events-ledger")
	content := entry
	if existing != "" {
		content = existing + "\n\n## 第" + fmt.Sprint(chapterNum) + "章\n" + entry
	} else {
		content = "## 第" + fmt.Sprint(chapterNum) + "章\n" + entry
	}
	row := struct {
		StoryID int64  `db:"story_id"`
		Name    string `db:"name"`
		Content string `db:"content"`
	}{StoryID: storyID, Name: "events-ledger", Content: content}
	_, err := e.db.Builder().Table("bible_docs").Insert(ctx, row)
	if err == nil {
		return nil
	}
	// 已存在则更新（UNIQUE 冲突）。
	_, err = e.db.Builder().Table("bible_docs").
		Where("story_id", "=", storyID).
		Where("name", "=", "events-ledger").
		Update(ctx, struct {
			Content string `db:"content"`
		}{Content: content})
	if err != nil {
		return fmt.Errorf("engine: 大事记更新失败: %w", err)
	}
	return nil
}

func stripFence(raw string) string {
	t := strings.TrimSpace(raw)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	t = strings.TrimSuffix(t, "```")
	return strings.TrimSpace(t)
}

func truncateText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "……"
}
