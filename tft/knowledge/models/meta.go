package models

// MetaComp Meta阵容数据（来自MetaTFT）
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
	// Tags 阵容属性标签（ap_heavy / reroll / fast8 ...），由数据管道按规则推导。
	Tags []string `json:"tags,omitempty" yaml:"tags,omitempty"`
	// PositionSource 站位来源：derived=规则推导；qq=国服数据源；空=无站位数据。
	PositionSource string `json:"position_source,omitempty" yaml:"position_source,omitempty"`

	// 国服官网数据源（lol.qq.com/tft）的署名与出处；这类阵容是作者推荐，没有胜率统计（Count=0）。
	Author          string `json:"author,omitempty" yaml:"author,omitempty"`
	SourceURL       string `json:"source_url,omitempty" yaml:"source_url,omitempty"`
	DifficultyLabel string `json:"difficulty_label,omitempty" yaml:"difficulty_label,omitempty"`

	// 预留字段
	Description string                 `json:"description,omitempty" yaml:"description,omitempty"`
	Limit       map[string]interface{} `json:"limit,omitempty" yaml:"limit,omitempty"`
}

// KnowledgeMetadata 记录本条知识的版本、来源和样本可信度。
type KnowledgeMetadata struct {
	Version     string `json:"version,omitempty" yaml:"version,omitempty"`
	Source      string `json:"source,omitempty" yaml:"source,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
	SampleCount int    `json:"sample_count,omitempty" yaml:"sample_count,omitempty"`
}

// CompPlan 描述阵容从过渡到成型的棋盘计划。
type CompPlan struct {
	ClusterID string `json:"cluster_id,omitempty" yaml:"cluster_id,omitempty"`
	Name      string `json:"name,omitempty" yaml:"name,omitempty"`
	Tier      string `json:"tier,omitempty" yaml:"tier,omitempty"`
	// Source 站位来源：derived（规则推导）| qq（国服数据源）。由数据管道写入。
	Source string `json:"source,omitempty" yaml:"source,omitempty"`
	// AntiAssassinBoard 防刺客变阵：相对最终成型的换位列表（只列被挪动的弈子）。
	AntiAssassinBoard []BoardShift   `json:"anti_assassin_board,omitempty" yaml:"anti_assassin_board,omitempty"`
	Final             BoardSnapshot  `json:"final" yaml:"final"`
	Early             *BoardSnapshot `json:"early,omitempty" yaml:"early,omitempty"`
	Middle            *BoardSnapshot `json:"middle,omitempty" yaml:"middle,omitempty"`
}

// BoardSnapshot 是某个阶段的棋盘快照。
type BoardSnapshot struct {
	Level  string        `json:"level,omitempty" yaml:"level,omitempty"`
	Key    string        `json:"key,omitempty" yaml:"key,omitempty"`
	Label  string        `json:"label,omitempty" yaml:"label,omitempty"`
	Source string        `json:"source,omitempty" yaml:"source,omitempty"`
	Tip    string        `json:"tip,omitempty" yaml:"tip,omitempty"`
	Units  []BoardUnit   `json:"units,omitempty" yaml:"units,omitempty"`
	Traits []TraitMarker `json:"traits,omitempty" yaml:"traits,omitempty"`
}

// BoardUnit 是棋盘上的单位及其装备。
type BoardUnit struct {
	Name     string   `json:"name" yaml:"name"`
	Items    []string `json:"items,omitempty" yaml:"items,omitempty"`
	IsCore   bool     `json:"is_core,omitempty" yaml:"is_core,omitempty"`
	Priority int      `json:"priority,omitempty" yaml:"priority,omitempty"`
	// 棋盘坐标：Row 0 为贴近敌方的前排，Row 3 为最后一排；Col 0–6。
	Row int `json:"row,omitempty" yaml:"row,omitempty"`
	Col int `json:"col,omitempty" yaml:"col,omitempty"`
	// Star 目标星级（2 = 二星成型，3 = 追三）。
	Star int `json:"star,omitempty" yaml:"star,omitempty"`
	Cost int `json:"cost,omitempty" yaml:"cost,omitempty"`
	// ChampionID 本地字典里的 Canonical / 资源 ID（如 DA_18_Ahri）。
	ChampionID string `json:"champion_id,omitempty" yaml:"champion_id,omitempty"`
	// Role 定位：main_carry | carry | tank | support。
	Role string `json:"role,omitempty" yaml:"role,omitempty"`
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

// TraitMarker 是棋盘快照里的羁绊档位。
type TraitMarker struct {
	Name  string `json:"name" yaml:"name"`
	Count int    `json:"count,omitempty" yaml:"count,omitempty"`
}

// DisplayName 显示名称
type DisplayName struct {
	Name  string  `json:"name" yaml:"name"`
	Type  string  `json:"type" yaml:"type"`
	Score float64 `json:"score" yaml:"score"`
}

// CompBuild 阵容出装
type CompBuild struct {
	Unit           string         `json:"unit" yaml:"unit"`
	Items          []string       `json:"items" yaml:"items"`
	AvgPlacement   float64        `json:"avg_placement" yaml:"avg_placement"`
	Count          int            `json:"count" yaml:"count"`
	Score          float64        `json:"score" yaml:"score"`
	PlaceChange    float64        `json:"place_change" yaml:"place_change"`
	PriorityScores map[string]int `json:"priority_scores" yaml:"priority_scores"`

	// 预留字段
	Description string                 `json:"description,omitempty" yaml:"description,omitempty"`
	Limit       map[string]interface{} `json:"limit,omitempty" yaml:"limit,omitempty"`
}

// BuildItem 出装物品统计
type BuildItem struct {
	ItemNames string  `json:"itemNames" yaml:"itemNames"`
	Count     int     `json:"count" yaml:"count"`
	Avg       float64 `json:"avg" yaml:"avg"`
	Pcnt      float64 `json:"pcnt" yaml:"pcnt"`
}

// Trend 趋势数据
type Trend struct {
	Day      string  `json:"day" yaml:"day"`
	Count    int     `json:"count" yaml:"count"`
	Avg      float64 `json:"avg" yaml:"avg"`
	PickRate float64 `json:"pick_rate" yaml:"pick_rate"`
}

// MetaChampion Meta英雄数据
type MetaChampion struct {
	Name          string           `json:"name" yaml:"name"`
	AppearInComps []CompAppearance `json:"appear_in_comps" yaml:"appear_in_comps"`
	Builds        []ChampionBuild  `json:"builds" yaml:"builds"`

	// 预留字段
	Description string                 `json:"description,omitempty" yaml:"description,omitempty"`
	Limit       map[string]interface{} `json:"limit,omitempty" yaml:"limit,omitempty"`
}

// CompAppearance 英雄在阵容中的出现
type CompAppearance struct {
	ClusterID    string  `json:"cluster_id" yaml:"cluster_id"`
	CompName     string  `json:"comp_name" yaml:"comp_name"`
	Tier         string  `json:"tier" yaml:"tier"`
	AvgPlacement float64 `json:"avg_placement" yaml:"avg_placement"`
}

// ChampionBuild 英雄出装
type ChampionBuild struct {
	ClusterID     string         `json:"cluster_id" yaml:"cluster_id"`
	CompName      string         `json:"comp_name" yaml:"comp_name"`
	Items         []string       `json:"items" yaml:"items"`
	AvgPlacement  float64        `json:"avg_placement" yaml:"avg_placement"`
	Count         int            `json:"count" yaml:"count"`
	PriorityScore map[string]int `json:"priority_scores,omitempty" yaml:"priority_scores,omitempty"`

	// 预留字段
	Description string                 `json:"description,omitempty" yaml:"description,omitempty"`
	Limit       map[string]interface{} `json:"limit,omitempty" yaml:"limit,omitempty"`
}

// MetaItem Meta装备数据
type MetaItem struct {
	Name         string         `json:"name" yaml:"name"`
	PriorityList []ItemPriority `json:"priority_list" yaml:"priority_list"`

	// 预留字段
	Description string                 `json:"description,omitempty" yaml:"description,omitempty"`
	Limit       map[string]interface{} `json:"limit,omitempty" yaml:"limit,omitempty"`
}

// ItemPriority 装备优先级
type ItemPriority struct {
	ClusterID     string  `json:"cluster_id" yaml:"cluster_id"`
	CompName      string  `json:"comp_name" yaml:"comp_name"`
	CompTier      string  `json:"comp_tier" yaml:"comp_tier"`
	CompAvg       float64 `json:"comp_avg" yaml:"comp_avg"`
	Carry         string  `json:"carry" yaml:"carry"`
	PriorityScore int     `json:"priority_score" yaml:"priority_score"`
}
