package story

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/buexplain/zckg/zcdb"

	"story/internal/agent"
	"story/internal/llm"
)

// 章节状态。
const (
	StatusPlanned         = "planned"
	StatusMaterialGen     = "material_generating"
	StatusMaterialReady   = "material_ready"
	StatusSimulating      = "simulating"
	StatusPaused          = "paused"
	StatusTranscriptDone  = "transcript_done"
	StatusDraftGenerating = "draft_generating"
	StatusDraftReady      = "draft_ready"
	StatusFinal           = "final"
)

// Service 故事领域服务。
type Service struct {
	db       *zcdb.DBDao
	registry *agent.Registry
	now      func() time.Time
}

// NewService 构造。
func NewService(db *zcdb.DBDao, registry *agent.Registry) *Service {
	return &Service{db: db, registry: registry, now: time.Now}
}

// CreateReq 创建故事向导入参。
type CreateReq struct {
	Title       string           `json:"title"`
	Genre       string           `json:"genre"`
	StyleGuide  string           `json:"style_guide"`
	BibleInput  string           `json:"bible_input,omitempty"` // 已有设定粘贴
	Protagonist CharacterInput   `json:"protagonist"`
	Supporting  []CharacterInput `json:"supporting,omitempty"`
}

// CharacterInput 用户输入的角色卡。
type CharacterInput struct {
	Name    string `json:"name"`
	Persona string `json:"persona"`
	Goal    string `json:"goal"`
}

// Create 写入故事主行并返回 ID；初始化流水线由调用方异步触发。
func (s *Service) Create(ctx context.Context, userID int64, req CreateReq) (int64, error) {
	protagonistID := "char-protagonist"
	row := struct {
		UserID      int64  `db:"user_id"`
		Title       string `db:"title"`
		Genre       string `db:"genre"`
		StyleGuide  string `db:"style_guide"`
		Status      string `db:"status"`
		Mode        string `db:"mode"`
		Protagonist string `db:"protagonist_id"`
		Budget      int    `db:"budget_per_chapter"`
		LlmConfig   string `db:"llm_config"`
	}{
		UserID:      userID,
		Title:       req.Title,
		Genre:       req.Genre,
		StyleGuide:  req.StyleGuide,
		Status:      "init",
		Mode:        "manual",
		Protagonist: protagonistID,
		Budget:      200000,
		LlmConfig:   "{}",
	}
	id, err := s.db.Builder().Table("stories").InsertGetId(ctx, row)
	if err != nil {
		return 0, fmt.Errorf("story: 创建失败: %w", err)
	}
	return id, nil
}

// Get 读取故事元数据。
func (s *Service) Get(ctx context.Context, userID, id int64) (*StoryRow, error) {
	row, err := s.getOwned(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	return row, nil
}

// StoryRow stories 行视图。
type StoryRow struct {
	ID               int64  `db:"id"`
	UserID           int64  `db:"user_id"`
	Title            string `db:"title"`
	Genre            string `db:"genre"`
	StyleGuide       string `db:"style_guide"`
	Status           string `db:"status"`
	Mode             string `db:"mode"`
	CurrentChapter   int    `db:"current_chapter"`
	ProtagonistID    string `db:"protagonist_id"`
	BudgetPerChapter int    `db:"budget_per_chapter"`
}

// List 用户的故事列表。
func (s *Service) List(ctx context.Context, userID int64) ([]StoryRow, error) {
	var rows []StoryRow
	err := s.db.Builder().Table("stories").
		Where("user_id", "=", userID).
		OrderBy("id", "DESC").
		Find(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("story: 列表查询失败: %w", err)
	}
	return rows, nil
}

// getOwned 校验归属并读取故事行。
func (s *Service) getOwned(ctx context.Context, userID, storyID int64) (*StoryRow, error) {
	var row StoryRow
	err := s.db.Builder().Table("stories").
		Where("id", "=", storyID).
		Where("user_id", "=", userID).
		First(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("story: 查询失败: %w", err)
	}
	return &row, nil
}

// ErrNotFound 资源不存在或不属于当前用户。
var ErrNotFound = errors.New("story: 资源不存在")

// InitPipeline 初始化流水线：world-builder → outline-planner → 第 1 章材料。
// 在独立 goroutine 中执行；失败时把 chapter 状态留在 planned 供用户重试。
func (s *Service) InitPipeline(ctx context.Context, client *llm.Client, models llm.Models, userID, storyID int64, req CreateReq) error {
	// 1. world-builder：世界观 + 角色卡。
	tpl, err := s.registry.Get("world-builder")
	if err != nil {
		return err
	}
	input := fmt.Sprintf("书名：%s\n题材：%s\n文风：%s\n主角设定：%s（%s）",
		req.Title, req.Genre, req.StyleGuide, req.Protagonist.Name, req.Protagonist.Persona)
	if req.BibleInput != "" {
		input += "\n用户已有设定（必须尊重）：\n" + truncate(req.BibleInput, 4000)
	}
	for _, sp := range req.Supporting {
		input += fmt.Sprintf("\n核心配角：%s（%s）", sp.Name, sp.Persona)
	}

	worldRaw, usage, err := client.Chat(ctx, llm.Call{
		Model: models.Strong,
		Messages: []llm.Message{
			{Role: "system", Content: tpl.System},
			{Role: "user", Content: input},
		},
		JSONMode: true,
	})
	if err != nil {
		return fmt.Errorf("story: 世界观生成失败: %w", err)
	}
	recordUsage(ctx, s.db, userID, storyID, "director", models.Strong, tpl.Version, usage)

	world, err := parseJSON[WorldInit](worldRaw)
	if err != nil {
		return fmt.Errorf("story: 世界观 JSON 解析失败: %w", err)
	}
	if err := s.saveWorld(ctx, storyID, world); err != nil {
		return err
	}

	// 2. outline-planner：卷纲 + 第 1 章材料。
	tpl, err = s.registry.Get("outline-planner")
	if err != nil {
		return err
	}
	planRaw, usage, err := client.Chat(ctx, llm.Call{
		Model: models.Strong,
		Messages: []llm.Message{
			{Role: "system", Content: tpl.System},
			{Role: "user", Content: input + "\n\n世界观设定：\n" + truncate(world.World, 1500) + "\n\n角色卡：\n" + charactersDigest(world.Characters)},
		},
		JSONMode: true,
	})
	if err != nil {
		return fmt.Errorf("story: 章纲生成失败: %w", err)
	}
	recordUsage(ctx, s.db, userID, storyID, "director", models.Strong, tpl.Version, usage)

	plan, err := parseJSON[OutlineInit](planRaw)
	if err != nil {
		return fmt.Errorf("story: 章纲 JSON 解析失败: %w", err)
	}
	if err := s.saveOutlineAndChapter1(ctx, storyID, plan); err != nil {
		return err
	}
	// 流水线全部成功后转入 active，前端的 init 轮询由此收敛。
	if err := s.SetStoryStatus(ctx, storyID, "active"); err != nil {
		return err
	}
	return nil
}

// saveWorld 写入设定库与角色卡。
func (s *Service) saveWorld(ctx context.Context, storyID int64, w WorldInit) error {
	docs := []struct {
		Name    string `db:"name"`
		Content string `db:"content"`
	}{
		{"world", w.World}, {"power-system", w.PowerSystem}, {"factions", w.Factions},
	}
	for _, d := range docs {
		if _, err := s.db.Builder().Table("bible_docs").Insert(ctx, struct {
			StoryID int64  `db:"story_id"`
			Name    string `db:"name"`
			Content string `db:"content"`
		}{StoryID: storyID, Name: d.Name, Content: d.Content}); err != nil {
			return fmt.Errorf("story: 写入设定 %s 失败: %w", d.Name, err)
		}
	}
	for _, c := range w.Characters {
		card, err := json.Marshal(c)
		if err != nil {
			return fmt.Errorf("story: 角色卡序列化失败: %w", err)
		}
		if _, err := s.db.Builder().Table("characters").Insert(ctx, struct {
			StoryID int64  `db:"story_id"`
			CharID  string `db:"char_id"`
			Card    string `db:"card"`
		}{StoryID: storyID, CharID: c.CharID, Card: string(card)}); err != nil {
			return fmt.Errorf("story: 写入角色 %s 失败: %w", c.CharID, err)
		}
	}
	// 校正主角 id。
	if _, err := s.db.Builder().Table("stories").Where("id", "=", storyID).
		Update(ctx, struct {
			ProtagonistID  string `db:"protagonist_id"`
			CurrentChapter int    `db:"current_chapter"`
		}{ProtagonistID: w.ProtagonistID, CurrentChapter: 1}); err != nil {
		return fmt.Errorf("story: 更新主角失败: %w", err)
	}
	return nil
}

// saveOutlineAndChapter1 写入卷纲并落第 1 章材料（material_ready）。
func (s *Service) saveOutlineAndChapter1(ctx context.Context, storyID int64, p OutlineInit) error {
	if _, err := s.db.Builder().Table("bible_docs").Insert(ctx, struct {
		StoryID int64  `db:"story_id"`
		Name    string `db:"name"`
		Content string `db:"content"`
	}{StoryID: storyID, Name: "volume-1", Content: p.Summary}); err != nil {
		return fmt.Errorf("story: 写入卷纲失败: %w", err)
	}

	materials := Materials{
		Chapter:        1,
		ChapterTitle:   p.Ch1.Title,
		DirectorBrief:  DirectorBrief{Goal: p.Ch1.Brief, Beats: []string{"开场", "推进", "收束"}, Tone: "铺垫章，节奏舒缓，结尾留钩子"},
		Scenes:         p.Ch1.Scenes,
		CharacterPlans: p.Ch1.CharacterPlans,
		Events:         p.Ch1.Events,
	}
	for i := range materials.Scenes {
		if materials.Scenes[i].ID == "" {
			materials.Scenes[i].ID = fmt.Sprintf("s%d", i+1)
		}
	}
	data, err := json.Marshal(materials)
	if err != nil {
		return fmt.Errorf("story: 材料序列化失败: %w", err)
	}
	ch := struct {
		StoryID   int64  `db:"story_id"`
		Num       int    `db:"num"`
		Title     string `db:"title"`
		Status    string `db:"status"`
		Materials string `db:"materials"`
	}{StoryID: storyID, Num: 1, Title: p.Ch1.Title, Status: StatusMaterialReady, Materials: string(data)}
	if _, err := s.db.Builder().Table("chapters").Insert(ctx, ch); err != nil {
		return fmt.Errorf("story: 写入第 1 章失败: %w", err)
	}
	return nil
}

// recordUsage 是 usage.Meter.Record 的局部代理（避免包循环依赖）。
func recordUsage(ctx context.Context, db *zcdb.DBDao, userID, storyID int64, agentName, model, promptVersion string, u llm.Usage) {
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

// parseJSON 剥掉可能的 ``` 围栏后解析 JSON。
func parseJSON[T any](raw string) (T, error) {
	var out T
	text := strings.TrimSpace(raw)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return out, fmt.Errorf("story: %w", err)
	}
	return out, nil
}

// charactersDigest 生成角色卡摘要（供 prompt 注入）。
func charactersDigest(cards []CharacterCard) string {
	var b strings.Builder
	for _, c := range cards {
		b.WriteString(fmt.Sprintf("- %s（%s）：%s；目标：%s；秘密：%s\n",
			c.CharID, c.Name, c.Persona, c.Goal, strings.Join(c.Secrets, "、")))
	}
	return b.String()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "……"
}
