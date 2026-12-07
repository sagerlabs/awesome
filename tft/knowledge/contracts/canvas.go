package contracts

// ════════════════════════════════════════════════════════════════════════════
// 阵容画布协议（UI 原型 tft_ai_web_ui.tsx 的数据契约）
//
// 设计原则：
//   1. 每个字段都必须能追溯到真实数据；数据源暂缺的能力以 omitempty 预留，
//      并在 CompCanvas.DataNotes 里显式声明"未接入"，由前端如实展示。
//   2. 推导出来的内容（如由阵容内低费卡推导的过渡期阵容）必须标 Source=derived，
//      与 Source=data 的真实内容区分，前端打"推导"标。
//   3. 不在这里编造：站位坐标、阵容码、变阵关系、装备理由、运营提示语。
// ════════════════════════════════════════════════════════════════════════════

// 阶段 key（与原型 early / mid / late 一致）。
const (
	StageEarly = "early"
	StageMid   = "mid"
	StageLate  = "late"
)

// 数据来源标记。
const (
	SourceData    = "data"    // 直接来自知识库统计
	SourceDerived = "derived" // 由真实数据推导，非统计事实
)

// BoardPos 棋盘坐标。Row 0 为贴近敌方的前排，Row 3 为最后一排；Col 0–6。
// 当前知识库没有站位数据，仅作契约预留。
type BoardPos struct {
	Row int `json:"row"`
	Col int `json:"col"`
}

// BoardSpec 描述画布棋盘规格与站位数据可用性。
type BoardSpec struct {
	Rows int `json:"rows"`
	Cols int `json:"cols"`
	// PositionSource 站位来源：unavailable=无站位（前端自动排布）；
	// derived=数据管道按定位规则推导；qq=国服数据源。
	PositionSource string `json:"position_source"`
}

// PositionShift 防刺客等场景下的换位方案。预留：知识库暂无站位数据。
type PositionShift struct {
	Unit     string   `json:"unit"`
	Position BoardPos `json:"position"`
	Note     string   `json:"note,omitempty"`
}

// CanvasItem 阵容中某件装备的真实使用数据。
type CanvasItem struct {
	Item       string  `json:"item"`
	Priority   int     `json:"priority,omitempty"`    // 真实：build.priority_scores
	UsageShare float64 `json:"usage_share,omitempty"` // 真实：build_items.pcnt（携带率）
	Reason     string  `json:"reason,omitempty"`      // 预留：装备理由（数据源暂缺）
}

// CanvasUnit 画布上的一个弈子。
type CanvasUnit struct {
	Name string `json:"name"`
	Cost int    `json:"cost,omitempty"` // 真实：champion_profiles.cost；0 = 未知
	// StarPriority 追三优先级排名（1 = 最优先追三），来自 MetaComp.Stars 的顺序。
	StarPriority int          `json:"star_priority,omitempty"`
	Role         string       `json:"role,omitempty"`     // 有出装方案的核心位标 "核心"
	Position     *BoardPos    `json:"position,omitempty"` // 站位；来源见 CompCanvas.Board.PositionSource
	Note         string       `json:"note,omitempty"`     // 站位意图说明
	Items        []CanvasItem `json:"items,omitempty"`
	// Star 目标星级（2 = 二星成型，3 = 追三）。
	Star int `json:"star,omitempty"`
	// ChampionID 本地字典里的 Canonical / 资源 ID。
	ChampionID string `json:"champion_id,omitempty"`
}

// CompStage 某个阶段的阵容快照。
type CompStage struct {
	Key    string `json:"key"` // early | mid | late
	Label  string `json:"label"`
	Level  string `json:"level,omitempty"`
	Source string `json:"source"` // data | derived
	// EconTip 运营节奏提示。预留：知识库暂无逐阵容的运营文案。
	EconTip string        `json:"econ_tip,omitempty"`
	Traits  []TraitMarker `json:"traits,omitempty"`
	Units   []CanvasUnit  `json:"units"`
	// AntiAssassinShift 防刺客换位方案。预留：知识库暂无站位数据。
	AntiAssassinShift []PositionShift `json:"anti_assassin_shift,omitempty"`
}

// CompStats 阵容统计（样本量、平均排名、前四率、吃鸡率）。
type CompStats struct {
	SampleCount  int     `json:"sample_count"`
	AvgPlacement float64 `json:"avg_placement"`
	Top4Rate     float64 `json:"top4_rate"`
	WinRate      float64 `json:"win_rate"`
}

// PivotRef 变阵关系。预留：知识库暂无阵容间变阵关系。
type PivotRef struct {
	ClusterID string `json:"cluster_id"`
	Name      string `json:"name"`
	Label     string `json:"label,omitempty"`
}

// CompCanvas 单个阵容的完整画布数据。
type CompCanvas struct {
	ClusterID string `json:"cluster_id"`
	Name      string `json:"name"`
	Subtitle  string `json:"subtitle"`
	Tier      string `json:"tier"`
	// Level 成型人口/节奏（MetaTFT 原值，如 "lvl 7" / "Fast 8" / "Standard"）。
	Level string `json:"level,omitempty"`
	// LevelDisplay Level 的中文展示（"速 8 成型" 等），由后端统一映射。
	LevelDisplay string `json:"level_display,omitempty"`
	// Difficulty 难度系数原值（相对值，非绝对难度等级）。
	Difficulty    float64      `json:"difficulty,omitempty"`
	DifficultyAvg float64      `json:"difficulty_avg,omitempty"` // 版本内均值，供对比
	TFTSet        string       `json:"tft_set,omitempty"`
	Stats         CompStats    `json:"stats"`
	Stages        []*CompStage `json:"stages"`
	Pivot         *PivotRef    `json:"pivot,omitempty"`
	CompCode      string       `json:"comp_code,omitempty"` // 预留：游戏内阵容码
	Board         BoardSpec    `json:"board"`
	// 以下为作者推荐阵容（无胜率统计，Stats.SampleCount == 0）的署名与来源。
	Author          string `json:"author,omitempty"`
	SourceURL       string `json:"source_url,omitempty"`       // 数据来源页面
	DifficultyLabel string `json:"difficulty_label,omitempty"` // 来源给出的上手难度（如"简单"）
	Notes           string `json:"notes,omitempty"`            // 来源作者的运营思路
	// Tags 阵容属性标签（ap_heavy / reroll / fast8 ...）。
	Tags      []string           `json:"tags,omitempty"`
	DataNotes []string           `json:"data_notes,omitempty"` // 未接入能力的机器可读声明
	Metadata  *KnowledgeMetadata `json:"metadata,omitempty"`
}

// DataNotes 取值：前端据此决定隐藏/禁用哪些原型功能，而不是渲染假数据。
const (
	NotePositionUnavailable = "position_unavailable"  // 无站位坐标 → 棋盘自动排布
	NoteCompCodeUnavailable = "comp_code_unavailable" // 无阵容码 → 隐藏"复制阵容码"
	NotePivotUnavailable    = "pivot_unavailable"     // 无变阵关系 → 隐藏"变阵"按钮
	NoteEconTipUnavailable  = "econ_tip_unavailable"  // 无运营文案 → 不显示提示语
	NoteStageEarlyDerived   = "stage_early_derived"   // 前期阶段为推导
	NoteStageMidDerived     = "stage_mid_derived"     // 中期阶段为推导
)

// CompBoardEntry 版本梯队列表中的一行（真实统计）。
type CompBoardEntry struct {
	ClusterID    string    `json:"cluster_id"`
	Name         string    `json:"name"`
	Tier         string    `json:"tier"`
	Level        string    `json:"level,omitempty"`
	LevelDisplay string    `json:"level_display,omitempty"`
	Difficulty   float64   `json:"difficulty,omitempty"`
	Stats        CompStats `json:"stats"`
	Traits       []string  `json:"traits,omitempty"`
	Carries      []string  `json:"carries,omitempty"` // 有出装方案的核心弈子
	Tags         []string  `json:"tags,omitempty"`    // 阵容属性标签
	// Author 非空表示作者推荐阵容（Stats.SampleCount == 0，无胜率统计）。
	Author          string `json:"author,omitempty"`
	DifficultyLabel string `json:"difficulty_label,omitempty"`
}

// CompBoard 版本梯队（按梯队、平均排名排序）。
type CompBoard struct {
	TFTSet        string             `json:"tft_set,omitempty"`
	DifficultyAvg float64            `json:"difficulty_avg,omitempty"`
	SampleFloor   int                `json:"sample_floor,omitempty"`
	Metadata      *KnowledgeMetadata `json:"metadata,omitempty"`
	Comps         []CompBoardEntry   `json:"comps"`
}

// CompRef AI 回答所关联阵容的精简引用（随流式 done 事件下发）。
type CompRef struct {
	ClusterID string `json:"cluster_id"`
	Name      string `json:"name"`
	Tier      string `json:"tier,omitempty"`
	Level     string `json:"level,omitempty"`
}

// StreamMeta 流式回答结束时的结构化附件：关联阵容 + 追问建议。
type StreamMeta struct {
	Comps []CompRef `json:"comps,omitempty"`
	// Suggestions 追问建议。SuggestionSource 说明来源：
	//   template — 按命中的阵容用固定模板生成（当前实现）
	//   llm      — 由模型生成（预留）
	Suggestions      []string `json:"suggestions,omitempty"`
	SuggestionSource string   `json:"suggestion_source,omitempty"`
}

// ModuleStatus 模块成熟度。
const (
	ModuleReady   = "ready"   // 可用
	ModulePlanned = "planned" // 已规划，端点预留（返回 501）
)

// ModuleInfo 前端模块导航项。前端据此渲染侧栏，而不是把模块表写死。
type ModuleInfo struct {
	Key         string   `json:"key"` // assistant | meta | history | odds
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Features    []string `json:"features,omitempty"`
	Status      string   `json:"status"` // ready | planned
	Endpoint    string   `json:"endpoint,omitempty"`
}
