package knowledge

import (
	"sort"
	"strconv"
	"strings"

	"github.com/sagerlabs/awesome/tft/knowledge/contracts"
	"github.com/sagerlabs/awesome/tft/knowledge/models"
)

// ════════════════════════════════════════════════════════════════════════════
// 阵容画布 / 版本梯队构建器
//
// 输入：knowledge.Store 里的 MetaComp（MetaTFT 统计）+ ChampionProfile（费用）。
// 输出：contracts.CompCanvas / contracts.CompBoard。
//
// 诚实边界（见 contracts/canvas.go 顶部原则）：
//   - "最终成型"阶段 = 真实数据（Source=data）
//   - "前期过渡 / 中期"阶段 = 用阵容内低费卡推导（Source=derived），只是
//     "这套阵容里哪些便宜卡可以先上"，不是统计意义上的过渡阵容
//   - 站位 / 阵容码 / 变阵 / 运营文案 / 装备理由：知识库没有，不产出
// ════════════════════════════════════════════════════════════════════════════

const (
	boardRows = 4
	boardCols = 7
	// derivedStageMinUnits 推导阶段至少要有这么多张卡才值得展示。
	derivedStageMinUnits = 4
)

var tierRank = map[string]int{"S": 0, "A": 1, "B": 2, "C": 3, "D": 4}

func tierOrder(tier string) int {
	if rank, ok := tierRank[strings.ToUpper(strings.TrimSpace(tier))]; ok {
		return rank
	}
	return 99
}

// levelDisplay 把 MetaTFT 的节奏原值翻成中文展示；未知原值原样返回。
func levelDisplay(level string) string {
	raw := strings.TrimSpace(level)
	switch strings.ToLower(raw) {
	case "fast 8":
		return "速 8 成型"
	case "fast 9":
		return "速 9 成型"
	case "standard":
		return "标准节奏"
	case "":
		return ""
	}
	if n, ok := strings.CutPrefix(strings.ToLower(raw), "lvl "); ok {
		if _, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return strings.TrimSpace(n) + " 级成型"
		}
	}
	return raw
}

// unitCostByName 查英雄费用：优先 champion_profiles，其次 champions 表；未知返回 0。
func unitCostByName(s *Store, name string) int {
	if s == nil {
		return 0
	}
	if profile, ok := s.GetChampionProfileByName(name); ok && profile != nil && profile.Cost > 0 {
		return profile.Cost
	}
	if champion, ok := s.GetChampionByName(name); ok && champion != nil && champion.Cost > 0 {
		return champion.Cost
	}
	return 0
}

// canvasUnits 把 MetaComp 的 units / stars / builds / build_items 组装成画布弈子。
func canvasUnits(s *Store, mc *models.MetaComp) []contracts.CanvasUnit {
	starRank := make(map[string]int, len(mc.Stars))
	for i, name := range mc.Stars {
		name = strings.TrimSpace(name)
		if name != "" {
			if _, exists := starRank[name]; !exists {
				starRank[name] = i + 1
			}
		}
	}

	buildsByUnit := make(map[string]models.CompBuild, len(mc.Builds))
	for _, build := range mc.Builds {
		if name := strings.TrimSpace(build.Unit); name != "" {
			buildsByUnit[name] = build
		}
	}

	units := make([]contracts.CanvasUnit, 0, len(mc.Units))
	for _, raw := range mc.Units {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		unit := contracts.CanvasUnit{
			Name:         name,
			Cost:         unitCostByName(s, name),
			StarPriority: starRank[name],
		}
		if build, ok := buildsByUnit[name]; ok {
			unit.Role = "核心"
			unit.Items = canvasItems(build, mc.BuildItems)
		}
		units = append(units, unit)
	}
	return units
}

// canvasItems 组装某核心位的装备：优先级分来自 build.priority_scores，
// 携带率来自 build_items（全阵容口径）。
func canvasItems(build models.CompBuild, buildItems map[string]models.BuildItem) []contracts.CanvasItem {
	if len(build.Items) == 0 {
		return nil
	}
	items := make([]contracts.CanvasItem, 0, len(build.Items))
	for _, name := range build.Items {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		item := contracts.CanvasItem{Item: name, Priority: build.PriorityScores[name]}
		if bi, ok := buildItems[name]; ok && bi.Pcnt > 0 {
			item.UsageShare = bi.Pcnt
		}
		items = append(items, item)
	}
	// 有优先级分的排前面；同为 0 分保持原始顺序（stable）
	sort.SliceStable(items, func(i, j int) bool { return items[i].Priority > items[j].Priority })
	return items
}

func subtitleFromTraits(traits []contracts.TraitMarker) string {
	names := make([]string, 0, len(traits))
	seen := make(map[string]struct{}, len(traits))
	for _, t := range traits {
		name := strings.TrimSpace(t.Name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return strings.Join(names, " · ")
}

// derivedStage 用"费用 ≤ maxCost"的弈子推导一个过渡阶段。
// 卡不够（< derivedStageMinUnits）时放宽到 fallbackCost；仍不够则不产出该阶段。
func derivedStage(key, label string, units []contracts.CanvasUnit, maxCost, fallbackCost int, note string) (*contracts.CompStage, []string) {
	picked := pickByCost(units, maxCost)
	notes := []string{}
	if len(picked) < derivedStageMinUnits && fallbackCost > maxCost {
		picked = pickByCost(units, fallbackCost)
	}
	if len(picked) < derivedStageMinUnits {
		return nil, nil
	}
	// 费用未知的弈子无法参与推导（不能假设它便宜），这里不补入
	stage := &contracts.CompStage{
		Key:    key,
		Label:  label,
		Level:  "约 " + strconv.Itoa(len(picked)) + " 人口",
		Source: contracts.SourceDerived,
		Units:  picked,
	}
	notes = append(notes, note)
	return stage, notes
}

func pickByCost(units []contracts.CanvasUnit, maxCost int) []contracts.CanvasUnit {
	out := make([]contracts.CanvasUnit, 0, len(units))
	for _, u := range units {
		if u.Cost > 0 && u.Cost <= maxCost {
			out = append(out, u)
		}
	}
	return out
}

func avgDifficulty(comps []*models.MetaComp) float64 {
	sum, n := 0.0, 0
	for _, mc := range comps {
		if mc == nil {
			continue
		}
		sum += mc.Difficulty
		n++
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// BuildCompCanvas 构建单个阵容的画布数据。未命中的 clusterID 返回 false。
func BuildCompCanvas(s *Store, clusterID string) (*contracts.CompCanvas, bool) {
	if s == nil {
		return nil, false
	}
	mc, ok := s.GetMetaCompByID(strings.TrimSpace(clusterID))
	if !ok || mc == nil {
		return nil, false
	}

	traits := traitMarkersFromNames(mc.Traits)
	units := canvasUnits(s, mc)
	all := s.GetAllMetaComps()

	canvas := &contracts.CompCanvas{
		ClusterID:     mc.ClusterID,
		Name:          metaCompDisplayName(mc),
		Subtitle:      subtitleFromTraits(traits),
		Tier:          strings.TrimSpace(mc.Tier),
		Level:         strings.TrimSpace(mc.Levelling),
		LevelDisplay:  levelDisplay(mc.Levelling),
		Difficulty:    mc.Difficulty,
		DifficultyAvg: avgDifficulty(all),
		TFTSet:        mc.TFTSet,
		Stats: contracts.CompStats{
			SampleCount:  mc.Count,
			AvgPlacement: mc.AvgPlacement,
			Top4Rate:     mc.Top4Rate,
			WinRate:      mc.WinRate,
		},
		Board: contracts.BoardSpec{
			Rows: boardRows, Cols: boardCols, PositionSource: "unavailable",
		},
		Metadata: metadataFromMetaComp(mc),
	}
	canvas.DataNotes = []string{
		contracts.NotePositionUnavailable,
		contracts.NoteCompCodeUnavailable,
		contracts.NotePivotUnavailable,
		contracts.NoteEconTipUnavailable,
	}

	// 阶段顺序固定：前期 → 中期 → 大成（与原型 tabs 一致）
	if early, notes := derivedStage(contracts.StageEarly, "前期过渡", units, 2, 3, contracts.NoteStageEarlyDerived); early != nil {
		canvas.Stages = append(canvas.Stages, early)
		canvas.DataNotes = append(canvas.DataNotes, notes...)
	}
	if mid, notes := derivedStage(contracts.StageMid, "中期锁血", units, 4, 3, contracts.NoteStageMidDerived); mid != nil {
		canvas.Stages = append(canvas.Stages, mid)
		canvas.DataNotes = append(canvas.DataNotes, notes...)
	}
	canvas.Stages = append(canvas.Stages, &contracts.CompStage{
		Key:    contracts.StageLate,
		Label:  "最终成型",
		Level:  canvas.LevelDisplay,
		Source: contracts.SourceData,
		Traits: traits,
		Units:  units,
	})
	return canvas, true
}

// BuildCompBoard 构建版本梯队：按梯队（S→D）、再按平均排名排序。
// 低于样本门槛的阵容照常列出，由 SampleFloor 交给前端标注"样本不足"。
func BuildCompBoard(s *Store) *contracts.CompBoard {
	if s == nil {
		return &contracts.CompBoard{}
	}
	comps := s.GetAllMetaComps()
	board := &contracts.CompBoard{
		DifficultyAvg: avgDifficulty(comps),
		SampleFloor:   MinSampleFloorForStats,
	}
	entries := make([]contracts.CompBoardEntry, 0, len(comps))
	for _, mc := range comps {
		if mc == nil || strings.TrimSpace(mc.ClusterID) == "" {
			continue
		}
		if board.TFTSet == "" {
			board.TFTSet = mc.TFTSet
		}
		traits := traitMarkersFromNames(mc.Traits)
		traitNames := make([]string, 0, len(traits))
		for _, t := range traits {
			traitNames = append(traitNames, t.Name)
		}
		carries := make([]string, 0, len(mc.Builds))
		for _, b := range mc.Builds {
			if name := strings.TrimSpace(b.Unit); name != "" {
				carries = append(carries, name)
			}
		}
		entries = append(entries, contracts.CompBoardEntry{
			ClusterID:    mc.ClusterID,
			Name:         metaCompDisplayName(mc),
			Tier:         strings.TrimSpace(mc.Tier),
			Level:        strings.TrimSpace(mc.Levelling),
			LevelDisplay: levelDisplay(mc.Levelling),
			Difficulty:   mc.Difficulty,
			Stats: contracts.CompStats{
				SampleCount:  mc.Count,
				AvgPlacement: mc.AvgPlacement,
				Top4Rate:     mc.Top4Rate,
				WinRate:      mc.WinRate,
			},
			Traits:  traitNames,
			Carries: carries,
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		ri, rj := tierOrder(entries[i].Tier), tierOrder(entries[j].Tier)
		if ri != rj {
			return ri < rj
		}
		return entries[i].Stats.AvgPlacement < entries[j].Stats.AvgPlacement
	})
	board.Comps = entries
	return board
}

// CompCanvas 经 UnifiedStore 构建单个阵容画布；knowledge 未加载时返回 false。
func (s *UnifiedStore) CompCanvas(clusterID string) (*contracts.CompCanvas, bool) {
	if s == nil || s.knowledgeStore == nil {
		return nil, false
	}
	return BuildCompCanvas(s.knowledgeStore, clusterID)
}

// CompBoard 经 UnifiedStore 构建版本梯队。
func (s *UnifiedStore) CompBoard() *contracts.CompBoard {
	if s == nil || s.knowledgeStore == nil {
		return &contracts.CompBoard{}
	}
	return BuildCompBoard(s.knowledgeStore)
}
