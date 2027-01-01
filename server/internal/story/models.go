// Package story 实现故事领域：创建流水线、章节、演绎材料。
package story

// Materials 演绎材料（chapters.materials），对应方案 2.4。
type Materials struct {
	Chapter        int              `json:"chapter"`
	ChapterTitle   string           `json:"chapter_title"`
	DirectorBrief  DirectorBrief    `json:"director_brief"`
	Scenes         []Scene          `json:"scenes"`
	CharacterPlans []CharacterPlan  `json:"character_plans"`
	SupportingCast []SupportingCast `json:"supporting_cast"`
	Events         []StoryEvent     `json:"events"`
	UserEdits      []UserEdit       `json:"user_edits,omitempty"`
}

// DirectorBrief 导演对本章的剧情指令。
type DirectorBrief struct {
	Goal  string   `json:"goal"`
	Beats []string `json:"beats"`
	Tone  string   `json:"tone"`
}

// Scene 场景卡。
type Scene struct {
	ID          string `json:"id"`
	Location    string `json:"location"`
	Time        string `json:"time"`
	Environment string `json:"environment"`
	Atmosphere  string `json:"atmosphere"`
}

// CharacterPlan 角色本章计划（knows/must_not_know 防全知核心）。
type CharacterPlan struct {
	CharID           string   `json:"char_id"`
	Role             string   `json:"role"` // protagonist / supporting
	Scene            string   `json:"scene"`
	Intent           string   `json:"intent"`
	BehaviorTendency string   `json:"behavior_tendency"`
	Knows            []string `json:"knows"`
	MustNotKnow      []string `json:"must_not_know"`
}

// SupportingCast 动态配角声明。
type SupportingCast struct {
	CharID      string `json:"char_id"`
	SpawnScene  string `json:"spawn_scene"`
	RetireAfter string `json:"retire_after,omitempty"`
	CardSummary string `json:"card_summary"`
	Knows       string `json:"knows"`
}

// StoryEvent 关键事件与分支。
type StoryEvent struct {
	ID              string   `json:"id"`
	Trigger         string   `json:"trigger"`
	ExpectedOutcome string   `json:"expected_outcome"`
	Branches        []string `json:"branches"`
}

// UserEdit 用户修正记录（diff 追溯）。
type UserEdit struct {
	Field    string `json:"field"`
	Original string `json:"original"`
	Revised  string `json:"revised"`
	EditedAt string `json:"edited_at"`
}

// CharacterCard 角色卡（characters.card）。
type CharacterCard struct {
	CharID  string         `json:"char_id"`
	Name    string         `json:"name"`
	Persona string         `json:"persona"`
	Goal    string         `json:"goal"`
	Secrets []string       `json:"secrets"`
	State   map[string]any `json:"state,omitempty"`
}

// WorldInit world-builder 的产物。
type WorldInit struct {
	World         string          `json:"world"`
	PowerSystem   string          `json:"power_system"`
	Factions      string          `json:"factions"`
	Characters    []CharacterCard `json:"characters"`
	ProtagonistID string          `json:"protagonist_id"`
}

// OutlineInit outline-planner 的产物。
type OutlineInit struct {
	VolumeTitle string         `json:"volume_title"`
	Summary     string         `json:"summary"`
	Ch1         OutlineChapter `json:"ch1"`
}

// OutlineChapter 章纲中单章的规划。
type OutlineChapter struct {
	Title          string          `json:"title"`
	Brief          string          `json:"brief"`
	Scenes         []Scene         `json:"scenes"`
	CharacterPlans []CharacterPlan `json:"character_plans"`
	Events         []StoryEvent    `json:"events"`
}
