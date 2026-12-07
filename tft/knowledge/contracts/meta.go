package contracts

// MetaComp 是 knowledge 对外暴露的版本阵容协议。
type MetaComp struct {
	ClusterID    string               `json:"cluster_id" yaml:"cluster_id"`
	TFTSet       string               `json:"tft_set" yaml:"tft_set"`
	Metadata     *KnowledgeMetadata   `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	Units        []string             `json:"units" yaml:"units"`
	Traits       []string             `json:"traits" yaml:"traits"`
	Stars        []string             `json:"stars" yaml:"stars"`
	NameString   string               `json:"name_string" yaml:"name_string"`
	DisplayNames []DisplayName        `json:"display_names" yaml:"display_names"`
	Count        int                  `json:"count" yaml:"count"`
	AvgPlacement float64              `json:"avg_placement" yaml:"avg_placement"`
	Top4Rate     float64              `json:"top4_rate" yaml:"top4_rate"`
	WinRate      float64              `json:"win_rate" yaml:"win_rate"`
	Tier         string               `json:"tier" yaml:"tier"`
	Builds       []CompBuild          `json:"builds" yaml:"builds"`
	BuildItems   map[string]BuildItem `json:"build_items" yaml:"build_items"`
	Trends       []Trend              `json:"trends" yaml:"trends"`
	Levelling    string               `json:"levelling" yaml:"levelling"`
	Difficulty   float64              `json:"difficulty" yaml:"difficulty"`
	Plan         *CompPlan            `json:"plan,omitempty" yaml:"plan,omitempty"`
	Tags         []string             `json:"tags,omitempty" yaml:"tags,omitempty"`
	// 国服官网数据源的署名 / 出处 / 难度标签（新手推荐、高手进阶…）。Count=0 表示没有胜率统计。
	Author          string                 `json:"author,omitempty" yaml:"author,omitempty"`
	SourceURL       string                 `json:"source_url,omitempty" yaml:"source_url,omitempty"`
	DifficultyLabel string                 `json:"difficulty_label,omitempty" yaml:"difficulty_label,omitempty"`
	Description     string                 `json:"description,omitempty" yaml:"description,omitempty"`
	Limit           map[string]interface{} `json:"limit,omitempty" yaml:"limit,omitempty"`
}

// KnowledgeMetadata describes where and when a knowledge result was generated.
type KnowledgeMetadata struct {
	Version     string `json:"version,omitempty" yaml:"version,omitempty"`
	Source      string `json:"source,omitempty" yaml:"source,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
	SampleCount int    `json:"sample_count,omitempty" yaml:"sample_count,omitempty"`

	// DATA-01（ADR013）兼容扩展：版本身份投影。全部可选——旧数据/旧
	// 调用方不填不影响任何现有行为；完整结构定义在 tft/release/contracts
	//（版本结构只维护一份，此处仅为展示层投影）。
	// DataReleaseID 对应 DataManifest.data_release_id。
	DataReleaseID string `json:"data_release_id,omitempty" yaml:"data_release_id,omitempty"`
	// GamePatch 对应 DataScope.game_patch（补丁真相源，不从标题推导）。
	GamePatch string `json:"game_patch,omitempty" yaml:"game_patch,omitempty"`
	// Region 对应 DataScope.region（统计地区，与 locale 语言无关）。
	Region string `json:"region,omitempty" yaml:"region,omitempty"`
	// StatsWindowEnd 对应 SourceRecord.stats_window_end（统计窗口）。
	StatsWindowEnd string `json:"stats_window_end,omitempty" yaml:"stats_window_end,omitempty"`
	// SampleFloor 统一样本门槛（DATA-03）：基础推荐与 Meta 补充共用，
	// 低于该样本数的统计仅作参考展示，不作为排名/推荐依据。
	// 0 表示未声明（旧数据兼容）。
	SampleFloor int `json:"sample_floor,omitempty" yaml:"sample_floor,omitempty"`
}

// CompPlan describes a comp as stage-based board snapshots.
type CompPlan struct {
	ClusterID string `json:"cluster_id,omitempty" yaml:"cluster_id,omitempty"`
	Name      string `json:"name,omitempty" yaml:"name,omitempty"`
	Tier      string `json:"tier,omitempty" yaml:"tier,omitempty"`
	// Source 站位来源：derived（规则推导）| qq（国服数据源）。
	Source string `json:"source,omitempty" yaml:"source,omitempty"`
	// AntiAssassinBoard 防刺客变阵：相对最终成型的换位列表。
	AntiAssassinBoard []BoardShift   `json:"anti_assassin_board,omitempty" yaml:"anti_assassin_board,omitempty"`
	Final             BoardSnapshot  `json:"final" yaml:"final"`
	Early             *BoardSnapshot `json:"early,omitempty" yaml:"early,omitempty"`
	Middle            *BoardSnapshot `json:"middle,omitempty" yaml:"middle,omitempty"`
}

// BoardSnapshot represents a board state at a stage.
type BoardSnapshot struct {
	Level  string        `json:"level,omitempty" yaml:"level,omitempty"`
	Key    string        `json:"key,omitempty" yaml:"key,omitempty"`
	Label  string        `json:"label,omitempty" yaml:"label,omitempty"`
	Source string        `json:"source,omitempty" yaml:"source,omitempty"`
	Tip    string        `json:"tip,omitempty" yaml:"tip,omitempty"`
	Units  []BoardUnit   `json:"units" yaml:"units"`
	Traits []TraitMarker `json:"traits,omitempty" yaml:"traits,omitempty"`
}

type BoardUnit struct {
	Name     string   `json:"name" yaml:"name"`
	Items    []string `json:"items,omitempty" yaml:"items,omitempty"`
	IsCore   bool     `json:"is_core,omitempty" yaml:"is_core,omitempty"`
	Priority int      `json:"priority,omitempty" yaml:"priority,omitempty"`
	Row      int      `json:"row,omitempty" yaml:"row,omitempty"`
	Col      int      `json:"col,omitempty" yaml:"col,omitempty"`
	Star     int      `json:"star,omitempty" yaml:"star,omitempty"`
	Cost     int      `json:"cost,omitempty" yaml:"cost,omitempty"`
	// ChampionID 本地字典里的 Canonical / 资源 ID。
	ChampionID string `json:"champion_id,omitempty" yaml:"champion_id,omitempty"`
	Role       string `json:"role,omitempty" yaml:"role,omitempty"`
}

// BoardShift 防刺客变阵中被挪动的弈子。
type BoardShift struct {
	Unit    string `json:"unit" yaml:"unit"`
	Row     int    `json:"row" yaml:"row"`
	Col     int    `json:"col" yaml:"col"`
	FromRow int    `json:"from_row,omitempty" yaml:"from_row,omitempty"`
	FromCol int    `json:"from_col,omitempty" yaml:"from_col,omitempty"`
	Note    string `json:"note,omitempty" yaml:"note,omitempty"`
}

type TraitMarker struct {
	Name  string `json:"name" yaml:"name"`
	Count int    `json:"count,omitempty" yaml:"count,omitempty"`
	// Tier 羁绊档位（bronze / silver / gold / prismatic）。预留：当前 traits 数据源
	// 无档位信息，恒为空，前端按中性样式渲染。
	Tier string `json:"tier,omitempty" yaml:"tier,omitempty"`
}

type DisplayName struct {
	Name  string  `json:"name" yaml:"name"`
	Type  string  `json:"type" yaml:"type"`
	Score float64 `json:"score" yaml:"score"`
}

type CompBuild struct {
	Unit           string                 `json:"unit" yaml:"unit"`
	Items          []string               `json:"items" yaml:"items"`
	AvgPlacement   float64                `json:"avg_placement" yaml:"avg_placement"`
	Count          int                    `json:"count" yaml:"count"`
	Score          float64                `json:"score" yaml:"score"`
	PlaceChange    float64                `json:"place_change" yaml:"place_change"`
	PriorityScores map[string]int         `json:"priority_scores" yaml:"priority_scores"`
	Description    string                 `json:"description,omitempty" yaml:"description,omitempty"`
	Limit          map[string]interface{} `json:"limit,omitempty" yaml:"limit,omitempty"`
}

type BuildItem struct {
	ItemNames string  `json:"itemNames" yaml:"itemNames"`
	Count     int     `json:"count" yaml:"count"`
	Avg       float64 `json:"avg" yaml:"avg"`
	Pcnt      float64 `json:"pcnt" yaml:"pcnt"`
}

type Trend struct {
	Day      string  `json:"day" yaml:"day"`
	Count    int     `json:"count" yaml:"count"`
	Avg      float64 `json:"avg" yaml:"avg"`
	PickRate float64 `json:"pick_rate" yaml:"pick_rate"`
}

// MetaChampion 是 knowledge 对外暴露的版本英雄协议。
type MetaChampion struct {
	Name          string                 `json:"name" yaml:"name"`
	AppearInComps []CompAppearance       `json:"appear_in_comps" yaml:"appear_in_comps"`
	Builds        []ChampionBuild        `json:"builds" yaml:"builds"`
	Description   string                 `json:"description,omitempty" yaml:"description,omitempty"`
	Limit         map[string]interface{} `json:"limit,omitempty" yaml:"limit,omitempty"`
}

type CompAppearance struct {
	ClusterID    string  `json:"cluster_id" yaml:"cluster_id"`
	CompName     string  `json:"comp_name" yaml:"comp_name"`
	Tier         string  `json:"tier" yaml:"tier"`
	AvgPlacement float64 `json:"avg_placement" yaml:"avg_placement"`
}

type ChampionBuild struct {
	ClusterID     string                 `json:"cluster_id" yaml:"cluster_id"`
	CompName      string                 `json:"comp_name" yaml:"comp_name"`
	Items         []string               `json:"items" yaml:"items"`
	AvgPlacement  float64                `json:"avg_placement" yaml:"avg_placement"`
	Count         int                    `json:"count" yaml:"count"`
	PriorityScore map[string]int         `json:"priority_scores,omitempty" yaml:"priority_scores,omitempty"`
	Description   string                 `json:"description,omitempty" yaml:"description,omitempty"`
	Limit         map[string]interface{} `json:"limit,omitempty" yaml:"limit,omitempty"`
}

// MetaItem 是 knowledge 对外暴露的版本装备协议。
type MetaItem struct {
	Name         string                 `json:"name" yaml:"name"`
	PriorityList []ItemPriority         `json:"priority_list" yaml:"priority_list"`
	Description  string                 `json:"description,omitempty" yaml:"description,omitempty"`
	Limit        map[string]interface{} `json:"limit,omitempty" yaml:"limit,omitempty"`
}

type ItemPriority struct {
	ClusterID     string  `json:"cluster_id" yaml:"cluster_id"`
	CompName      string  `json:"comp_name" yaml:"comp_name"`
	CompTier      string  `json:"comp_tier" yaml:"comp_tier"`
	CompAvg       float64 `json:"comp_avg" yaml:"comp_avg"`
	Carry         string  `json:"carry" yaml:"carry"`
	PriorityScore int     `json:"priority_score" yaml:"priority_score"`
}
