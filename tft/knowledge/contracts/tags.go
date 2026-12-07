package contracts

import "strings"

// ════════════════════════════════════════════════════════════════════════════
// 标签体系（Phase 2：快捷标签直通）
//
// 两类标签，职责不同：
//   · 阵容属性标签（Comp Tags）：由数据管道按规则推导并写进 team_comps，
//     描述"这套阵容是什么类型"（法系、追三、前排弱……）。
//   · 局内态势标签（Request Tags）：前端快捷 Chip 随请求带来，描述"玩家现在
//     什么局面"（连胜、缺前排、大剑多……）。
//
// 请求标签进来后不替换原有检索，只给候选阵容加权排序：命中的标签越多、
// 权重越高越靠前；原有检索为空时才用标签单独召回。
// ════════════════════════════════════════════════════════════════════════════

// 阵容属性标签。
const (
	TagAPHeavy         = "ap_heavy"         // 核心出装以法强 / 法力装备为主
	TagADHeavy         = "ad_heavy"         // 核心出装以攻击 / 攻速装备为主
	TagHybridItems     = "hybrid_items"     // 法系物理混出
	TagFrontlineStrong = "frontline_strong" // 前排 ≥ 3
	TagFrontlineWeak   = "frontline_weak"   // 前排 ≤ 1
	TagReroll          = "reroll"           // 低人口追三
	TagFast8           = "fast8"            // 速 8
	TagFast9           = "fast9"            // 速 9
)

// 局内态势标签（前端快捷 Chip）。
const (
	TagWinStreak     = "win_streak"     // 连胜
	TagLoseStreak    = "lose_streak"    // 连败
	TagNeedFrontline = "need_frontline" // 缺前排
	TagADSurplus     = "ad_surplus"     // 大剑 / 攻速散件多
	TagAPSurplus     = "ap_surplus"     // 法强 / 眼泪散件多
)

// tagBoosts 局内态势标签 → 阵容属性标签的权重。未列出的属性标签权重为 0；
// 请求标签如果本身就是阵容属性标签（如直接传 ap_heavy），按 +2 计。
var tagBoosts = map[string]map[string]int{
	TagWinStreak:     {TagFast8: 2, TagFast9: 1},
	TagLoseStreak:    {TagReroll: 2},
	TagNeedFrontline: {TagFrontlineStrong: 2, TagFrontlineWeak: -2},
	TagADSurplus:     {TagADHeavy: 2, TagHybridItems: 1, TagAPHeavy: -2},
	TagAPSurplus:     {TagAPHeavy: 2, TagHybridItems: 1, TagADHeavy: -2},
}

var compTagSet = map[string]struct{}{
	TagAPHeavy: {}, TagADHeavy: {}, TagHybridItems: {}, TagFrontlineStrong: {},
	TagFrontlineWeak: {}, TagReroll: {}, TagFast8: {}, TagFast9: {},
}

// TagScore 计算一套阵容对请求标签的匹配分。请求标签为空时恒为 0。
func TagScore(compTags []string, requestTags []string) int {
	if len(requestTags) == 0 || len(compTags) == 0 {
		return 0
	}
	have := make(map[string]struct{}, len(compTags))
	for _, tag := range compTags {
		have[strings.TrimSpace(tag)] = struct{}{}
	}
	score := 0
	for _, raw := range requestTags {
		req := strings.TrimSpace(raw)
		if req == "" {
			continue
		}
		if _, isCompTag := compTagSet[req]; isCompTag {
			if _, ok := have[req]; ok {
				score += 2
			}
			continue
		}
		for compTag, weight := range tagBoosts[req] {
			if _, ok := have[compTag]; ok {
				score += weight
			}
		}
	}
	return score
}

// NormalizeTags 去空白、去重、丢弃未知标签。未知标签直接忽略而不是报错：
// 标签只影响排序，不应因为前端多传一个值就让请求失败。
func NormalizeTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		tag := strings.TrimSpace(strings.ToLower(raw))
		if tag == "" {
			continue
		}
		if _, isCompTag := compTagSet[tag]; !isCompTag {
			if _, isReqTag := tagBoosts[tag]; !isReqTag {
				continue
			}
		}
		if _, dup := seen[tag]; dup {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
