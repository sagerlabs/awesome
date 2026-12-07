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

// tierRank 梯队排序权重。SS 只出现在国服作者推荐阵容的评级里（与 MetaTFT 按
// 胜率统计划分的 S/A/B/C/D 不是同一把尺子），所以只在作者推荐阵容内部比较。
var tierRank = map[string]int{"SS": -1, "S": 0, "A": 1, "B": 2, "C": 3, "D": 4}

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
		Metadata:  metadataFromMetaComp(mc),
		Author:    strings.TrimSpace(mc.Author),
		SourceURL: strings.TrimSpace(mc.SourceURL),
		// 运营文案：plan 的阶段提示之外，国服作者写的整体思路
		DifficultyLabel: strings.TrimSpace(mc.DifficultyLabel),
		Notes:           strings.TrimSpace(mc.Description),
	}
	canvas.DataNotes = []string{
		contracts.NotePositionUnavailable,
		contracts.NoteCompCodeUnavailable,
		contracts.NotePivotUnavailable,
		contracts.NoteEconTipUnavailable,
	}

	// 站位来源：数据管道写好的 plan（规则推导或国服数据源）优先；没有 plan 的
	// 旧数据保持 unavailable，由前端自动排布。
	if posSource := strings.TrimSpace(mc.PositionSource); posSource == "qq" || posSource == "derived" {
		canvas.Board.PositionSource = posSource
		canvas.DataNotes = removeNote(canvas.DataNotes, contracts.NotePositionUnavailable)
	}
	canvas.Tags = append([]string(nil), mc.Tags...)

	// 阶段顺序固定：前期 → 中期 → 大成（与原型 tabs 一致）
	plan := mc.Plan
	if plan != nil && len(plan.Final.Units) > 0 {
		canvas.Stages = stagesFromPlan(plan, units, traits, canvas.LevelDisplay)
		canvas.DataNotes = removeNote(canvas.DataNotes, contracts.NoteEconTipUnavailable)
		return canvas, true
	}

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

// stagesFromPlan 用数据管道写好的三阶段棋盘组装画布阶段。
// 弈子的出装统计（优先级分、携带率）仍来自 canvasUnits，站位 / 星级 / 定位
// 来自 plan。前期与中期是按费用挑出的推导阵容，Source 标 derived；只有国服
// 数据源的站位（plan.Source == "qq"）才算数据。
func stagesFromPlan(plan *models.CompPlan, units []contracts.CanvasUnit, traits []contracts.TraitMarker, finalLevelDisplay string) []*contracts.CompStage {
	stageSource := contracts.SourceDerived
	if strings.TrimSpace(plan.Source) == "qq" {
		stageSource = contracts.SourceData
	}
	order := []struct {
		key    string
		label  string
		snap   *models.BoardSnapshot
		note   string
		traits []contracts.TraitMarker
	}{
		{contracts.StageEarly, "前期过渡", plan.Early, contracts.NoteStageEarlyDerived, nil},
		{contracts.StageMid, "中期锁血", plan.Middle, contracts.NoteStageMidDerived, nil},
		{contracts.StageLate, "最终成型", &plan.Final, "", traits},
	}
	// plan 里可能带了自定义阶段名与阶段 key
	if lbl := strings.TrimSpace(plan.Final.Label); lbl != "" {
		order[2].label = lbl
	}

	stages := make([]*contracts.CompStage, 0, len(order))
	for _, item := range order {
		if item.snap == nil || len(item.snap.Units) == 0 {
			continue
		}
		source := stageSource
		if item.key == contracts.StageLate {
			source = contracts.SourceData // 成型名单本身始终是统计事实
		}
		stages = append(stages, &contracts.CompStage{
			Key:     item.key,
			Label:   stageLabel(item.snap, item.label),
			Level:   stageLevel(item.snap, item.key, finalLevelDisplay),
			Source:  source,
			EconTip: strings.TrimSpace(item.snap.Tip),
			Traits:  item.traits,
			Units:   placeUnits(item.snap.Units, units),
		})
	}
	if last := stages[len(stages)-1]; last != nil && len(plan.AntiAssassinBoard) > 0 {
		last.AntiAssassinShift = shiftsFromPlan(plan.AntiAssassinBoard)
	}
	return stages
}

func stageLabel(snap *models.BoardSnapshot, fallback string) string {
	if lbl := strings.TrimSpace(snap.Label); lbl != "" {
		return lbl
	}
	return fallback
}

// stageLevel 阶段目标人口：成型阶段用 MetaTFT 的节奏展示，其余阶段用 plan 里的人数。
func stageLevel(snap *models.BoardSnapshot, key, finalLevelDisplay string) string {
	if key == contracts.StageLate {
		return finalLevelDisplay
	}
	if n := strings.TrimSpace(snap.Level); n != "" {
		return n + " 人口"
	}
	return ""
}

// placeUnits 把 plan 里的站位、星级、定位合并到带出装统计的弈子上。
// plan 里有而统计名单里没有的弈子也会补上（出装信息为空）。
func placeUnits(board []models.BoardUnit, units []contracts.CanvasUnit) []contracts.CanvasUnit {
	byName := make(map[string]contracts.CanvasUnit, len(units))
	for _, u := range units {
		byName[u.Name] = u
	}
	out := make([]contracts.CanvasUnit, 0, len(board))
	seen := make(map[string]bool, len(board))
	for _, b := range board {
		name := strings.TrimSpace(b.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		u, ok := byName[name]
		if !ok {
			u = contracts.CanvasUnit{Name: name}
		}
		u.Position = &contracts.BoardPos{Row: b.Row, Col: b.Col}
		u.Star = b.Star
		if u.Cost == 0 {
			u.Cost = b.Cost
		}
		u.ChampionID = b.ChampionID
		u.Role = boardRole(b)
		out = append(out, u)
	}
	return out
}

// boardRole 把 plan 的定位翻成展示用角色。
func boardRole(b models.BoardUnit) string {
	switch strings.TrimSpace(b.Role) {
	case "main_carry":
		return "主 C"
	case "carry":
		return "核心"
	case "tank":
		if b.IsCore {
			return "核心前排"
		}
		return "前排"
	case "support":
		return "功能位"
	}
	if b.IsCore {
		return "核心"
	}
	return ""
}

func shiftsFromPlan(in []models.BoardShift) []contracts.PositionShift {
	out := make([]contracts.PositionShift, 0, len(in))
	for _, s := range in {
		out = append(out, contracts.PositionShift{
			Unit:     s.Unit,
			Position: contracts.BoardPos{Row: s.Row, Col: s.Col},
			Note:     s.Note,
		})
	}
	return out
}

func removeNote(notes []string, note string) []string {
	out := notes[:0]
	for _, n := range notes {
		if n != note {
			out = append(out, n)
		}
	}
	return out
}

// BuildCompBoard 构建版本梯队：先按梯队（S→D）、再按平均排名排序；没有胜率统计的
// 作者推荐阵容整体排在有统计的阵容之后，内部按来源评级（SS→S→A）排序。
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
		entry := contracts.CompBoardEntry{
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
			Tags:    append([]string(nil), mc.Tags...),
		}
		// 没有胜率统计的作者推荐阵容：带上署名，前端据此把统计显示为"—"
		if mc.Count == 0 {
			entry.Author = strings.TrimSpace(mc.Author)
			entry.DifficultyLabel = strings.TrimSpace(mc.DifficultyLabel)
		}
		entries = append(entries, entry)
	}
	// 有统计样本的阵容排在前面（按梯队、平均排名）；没有样本的作者推荐阵容
	// 整体排在后面，再按来源自己的评级排序。两类阵容的评级不是同一把尺子，
	// 交错排列会暗示"作者推荐的 S 级强于统计出的 A 级"，数据并不支持。
	sort.SliceStable(entries, func(i, j int) bool {
		zi, zj := entries[i].Stats.SampleCount == 0, entries[j].Stats.SampleCount == 0
		if zi != zj {
			return zj
		}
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
