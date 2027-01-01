package engine

import (
	"context"
	"encoding/json"
	"fmt"

	"story/internal/llm"
	"story/internal/story"
)

// Checkpoint 演绎断点（对应方案 2.5）。
type Checkpoint struct {
	ChapterID int64     `json:"chapter_id"`
	BeatIndex int       `json:"beat_index"`
	Rounds    []Round   `json:"rounds"`
	Meta      CheckMeta `json:"meta"`
}

// CheckMeta 本次演绎使用的模型与模板版本。
type CheckMeta struct {
	LLMRouting     map[string]string `json:"llm_routing"`
	PromptVersions map[string]string `json:"prompt_versions"`
}

// Round 一轮演绎的完整记录。
type Round struct {
	Index   int     `json:"index"`
	Beat    string  `json:"beat"`
	Scene   string  `json:"scene"`
	Entries []Entry `json:"entries"`
}

// Entry 单条流水：角色发言（含上下文快照）或世界引擎裁决。
type Entry struct {
	Agent         string   `json:"agent"`
	Intent        string   `json:"intent,omitempty"`
	KnowsSnapshot []string `json:"knows_snapshot,omitempty"`
	Line          string   `json:"line,omitempty"`
	Verdict       string   `json:"verdict,omitempty"`
	Reason        string   `json:"reason,omitempty"`
}

// SettleResult ledger-settler 的产物。
type SettleResult struct {
	Ledger []struct {
		CharID              string   `json:"char_id"`
		Summary             string   `json:"summary"`
		KnowsGained         []string `json:"knows_gained"`
		RelationshipChanges []string `json:"relationship_changes"`
	} `json:"ledger"`
	CharacterUpdates []struct {
		CharID     string         `json:"char_id"`
		StatePatch map[string]any `json:"state_patch"`
		SecretsAdd []string       `json:"secrets_add"`
	} `json:"character_updates"`
	EventsLedgerAppend string `json:"events_ledger_append"`
}

// run 演绎主流程：轮转 → transcript → 成文 → 章末结算。
func (e *Engine) run(ctx context.Context, userID, storyID, chapterID int64, resume bool, ctrl *Control) error {
	row, err := e.loadChapter(ctx, userID, storyID, chapterID)
	if err != nil {
		return err
	}
	var mats story.Materials
	if err := json.Unmarshal([]byte(row.Materials), &mats); err != nil {
		return fmt.Errorf("engine: 材料解析失败: %w", err)
	}
	cards, err := e.loadCharacterCards(ctx, storyID)
	if err != nil {
		return err
	}
	powerSystem, err := e.loadBible(ctx, storyID, "power-system")
	if err != nil {
		return err
	}

	// 恢复或初始化断点。
	var cp Checkpoint
	if resume && row.Checkpoint != nil && *row.Checkpoint != "" {
		if err := json.Unmarshal([]byte(*row.Checkpoint), &cp); err != nil {
			return fmt.Errorf("engine: checkpoint 解析失败: %w", err)
		}
	} else {
		// 重演覆盖保护：旧 transcript/draft 归档后再开始新一轮演绎。
		if err := e.archiveExisting(ctx, chapterID, row); err != nil {
			return err
		}
		cp = Checkpoint{ChapterID: chapterID, Meta: CheckMeta{
			LLMRouting: map[string]string{}, PromptVersions: map[string]string{},
		}}
	}

	resolved, err := e.factory.ClientFor(ctx, userID)
	if err != nil {
		return err
	}

	// 状态 → simulating。
	if err := e.setStatus(ctx, chapterID, story.StatusSimulating); err != nil {
		return err
	}

	// 1. 逐节拍轮转演绎。
	beats := mats.DirectorBrief.Beats
	if len(beats) == 0 {
		beats = []string{"开场", "推进", "收束"}
	}
	for beatIdx := cp.BeatIndex; beatIdx < len(beats); beatIdx++ {
		beat := beats[beatIdx]
		scene := sceneOf(mats, beatIdx)
		round := Round{Index: len(cp.Rounds) + 1, Beat: beat, Scene: sceneDigest(scene)}

		e.hub.Broadcast(chapterID, Event{Type: "round_start", Round: round.Index, Beat: beatIdx})

		for _, plan := range mats.CharacterPlans {
			if stopOrPause(ctx, e, ctrl, chapterID, &cp) {
				return nil // 已落 checkpoint 并广播终态
			}
			card := cards[plan.CharID]
			if card == nil {
				continue
			}
			entry, err := e.runActor(ctx, resolved, card, plan, scene, beat, cp.Rounds, userID, storyID, chapterID)
			if err != nil {
				return e.haltWithError(ctx, chapterID, "角色演绎失败", err)
			}
			round.Entries = append(round.Entries, *entry)
		}

		// 世界引擎裁决。
		verdictEntry, err := e.runWorldEngine(ctx, resolved, userID, storyID, powerSystem, mats, scene, beat, round)
		if err != nil {
			return e.haltWithError(ctx, chapterID, "世界引擎裁决失败", err)
		}
		round.Entries = append(round.Entries, *verdictEntry)

		// round_end：落 checkpoint。
		cp.Rounds = append(cp.Rounds, round)
		cp.BeatIndex = beatIdx + 1
		if err := e.saveCheckpoint(ctx, chapterID, cp); err != nil {
			return err
		}
		e.hub.Broadcast(chapterID, Event{Type: "round_end", Round: round.Index})
	}

	// 2. transcript 落库。
	transcript, err := json.MarshalIndent(cp.Rounds, "", "  ")
	if err != nil {
		return fmt.Errorf("engine: 流水序列化失败: %w", err)
	}
	if err := e.setStatus(ctx, chapterID, story.StatusTranscriptDone); err != nil {
		return err
	}
	if _, err := e.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Transcript string `db:"transcript"`
		}{Transcript: string(transcript)}); err != nil {
		return fmt.Errorf("engine: 流水落库失败: %w", err)
	}

	// 3. 叙事者成文。
	if err := e.setStatus(ctx, chapterID, story.StatusDraftGenerating); err != nil {
		return err
	}
	draft, err := e.runNarrator(ctx, resolved, row.Num, mats, string(transcript), userID, storyID, chapterID)
	if err != nil {
		return e.haltWithError(ctx, chapterID, "成文失败", err)
	}
	if err := e.setStatus(ctx, chapterID, story.StatusDraftReady); err != nil {
		return err
	}
	if _, err := e.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Draft string `db:"draft"`
		}{Draft: draft}); err != nil {
		return fmt.Errorf("engine: 正文落库失败: %w", err)
	}

	// 4. 档案官章末结算（失败不阻断主流程，记日志）。
	if err := e.settle(ctx, resolved, userID, storyID, row.Num, mats, cards, string(transcript)); err != nil {
		slogError("章末结算失败（不阻断）", err)
	}

	e.hub.Broadcast(chapterID, Event{Type: "chapter_done", Content: "演绎完成，正文已生成"})
	return nil
}

// stopOrPause 检查运行旗标：命中时落 checkpoint、广播终态并返回 true。
func stopOrPause(_ context.Context, e *Engine, ctrl *Control, chapterID int64, cp *Checkpoint) bool {
	if !ctrl.Paused.Load() && !ctrl.Stop.Load() {
		return false
	}
	status := story.StatusPaused
	msg := "已暂停，断点已保存"
	if ctrl.Stop.Load() {
		msg = "已停止，断点已保存"
	}
	_ = e.setStatus(context.Background(), chapterID, status)
	_ = e.saveCheckpoint(context.Background(), chapterID, *cp)
	e.hub.Broadcast(chapterID, Event{Type: "paused", Message: msg})
	return true
}

// haltWithError 落 checkpoint + 置 paused + 广播错误。
func (e *Engine) haltWithError(ctx context.Context, chapterID int64, msg string, err error) error {
	status := story.StatusPaused
	_, _ = e.db.Builder().Table("chapters").Where("id", "=", chapterID).
		Update(ctx, struct {
			Status string `db:"status"`
		}{Status: status})
	return fmt.Errorf("%s: %w", msg, err)
}

// runActor 单个角色的本轮演绎（流式打字机）。
func (e *Engine) runActor(ctx context.Context, resolved *llm.Resolved, card *story.CharacterCard,
	plan story.CharacterPlan, scene story.Scene, beat string, rounds []Round,
	userID, storyID, chapterID int64) (*Entry, error) {

	tpl, err := e.registry.Get("character-actor")
	if err != nil {
		return nil, err
	}

	turnID := fmt.Sprintf("t-%d", len(rounds)+1)
	e.hub.Broadcast(chapterID, Event{Type: "agent_turn_start", TurnID: turnID, Agent: plan.CharID})

	userPrompt := fmt.Sprintf(
		"场景：%s\n当前节拍：%s\n\n你的角色卡：\n姓名：%s\n性格：%s\n目标：%s\n你的秘密（绝不主动透露给不相关的人）：%s\n\n"+
			"本章你的意图：%s\n行为倾向：%s\n\n你知道的事：%s\n\n你必须不知道的事（任何情况下不得提及或暗示）：%s\n\n"+
			"此前发生的事：%s\n\n请输出你在这个节拍的台词与动作。",
		sceneDigest(scene), beat, card.Name, card.Persona, card.Goal,
		joinOrDefault(card.Secrets, "（无）"),
		plan.Intent, plan.BehaviorTendency,
		joinOrDefault(plan.Knows, "（仅日常见闻）"),
		joinOrDefault(plan.MustNotKnow, "（无）"),
		roundsDigest(rounds, 3))

	call := llm.Call{
		Model:       modelsFor(resolved, plan.Role == "protagonist"),
		Messages:    []llm.Message{{Role: "system", Content: tpl.System}, {Role: "user", Content: userPrompt}},
		Temperature: 0.9,
		MaxTokens:   800,
	}
	line, usage, err := resolved.Client.ChatStream(ctx, call, func(delta string) {
		e.hub.Broadcast(chapterID, Event{Type: "agent_delta", TurnID: turnID, Agent: plan.CharID, Delta: delta})
	})
	if err != nil {
		e.hub.Broadcast(chapterID, Event{Type: "agent_turn_end", TurnID: turnID, Agent: plan.CharID, Message: "调用失败"})
		return nil, fmt.Errorf("actor %s: %w", plan.CharID, err)
	}
	recordEngineUsage(ctx, e.db, userID, storyID, plan.CharID, call.Model, tpl.Version, usage)
	e.hub.Broadcast(chapterID, Event{Type: "agent_turn_end", TurnID: turnID, Agent: plan.CharID, Content: line})

	return &Entry{
		Agent: plan.CharID, Intent: plan.Intent,
		KnowsSnapshot: plan.Knows, Line: line,
	}, nil
}
