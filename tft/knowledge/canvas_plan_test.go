package knowledge

import (
	"encoding/json"
	"testing"

	"github.com/sagerlabs/awesome/tft/knowledge/contracts"
	"github.com/sagerlabs/awesome/tft/knowledge/models"
)

// withPlan 给阵容 A 挂上数据管道写好的三阶段棋盘。
func withPlan(s *Store) *Store {
	mc, _ := s.GetMetaCompByID("426001")
	mc.Tags = []string{"fast8", "ad_heavy"}
	mc.PositionSource = "derived"
	mc.Plan = &models.CompPlan{
		ClusterID: "426001", Source: "derived",
		Final: models.BoardSnapshot{Level: "8", Label: "最终成型", Tip: "大成站位", Units: []models.BoardUnit{
			{Name: "金克丝", Row: 3, Col: 0, Star: 3, Cost: 5, ChampionID: "DA_18_Jinx", Role: "main_carry", IsCore: true},
			{Name: "慎", Row: 0, Col: 3, Star: 2, Role: "tank"},
			{Name: "奥恩", Row: 0, Col: 2, Star: 2, Role: "tank", IsCore: true},
		}},
		Early: &models.BoardSnapshot{Level: "5", Label: "前期过渡", Units: []models.BoardUnit{
			{Name: "慎", Row: 0, Col: 3, Star: 2}, {Name: "拉莫斯", Row: 1, Col: 3, Star: 2},
			{Name: "乐芙兰", Row: 3, Col: 3, Star: 2}, {Name: "伊泽瑞尔", Row: 2, Col: 3, Star: 2},
		}},
		AntiAssassinBoard: []models.BoardShift{{Unit: "慎", Row: 3, Col: 1, FromRow: 0, FromCol: 3, Note: "挡刺客"}},
	}
	s.AddMetaComp(mc)
	return s
}

func TestCompCanvasUsesPlanPositions(t *testing.T) {
	canvas, ok := BuildCompCanvas(withPlan(buildCanvasStore()), "426001")
	if !ok {
		t.Fatal("阵容 426001 应存在")
	}
	if canvas.Board.PositionSource != "derived" {
		t.Errorf("position_source = %q, want derived", canvas.Board.PositionSource)
	}
	if hasNote(canvas.DataNotes, contracts.NotePositionUnavailable) {
		t.Error("已有站位数据时不应再声明 position_unavailable")
	}
	if len(canvas.Tags) != 2 || canvas.Tags[0] != "fast8" {
		t.Errorf("Tags = %v", canvas.Tags)
	}
	if len(canvas.Stages) != 2 { // early + late；没有 middle
		t.Fatalf("stages = %d, want 2", len(canvas.Stages))
	}
	final := canvas.Stages[1]
	if final.Key != contracts.StageLate || final.Source != contracts.SourceData {
		t.Errorf("最终阶段应为真实数据：%+v", final.Key)
	}
	if final.Level != "速 8 成型" {
		t.Errorf("成型阶段人口应沿用节奏展示，got %q", final.Level)
	}
	if len(final.AntiAssassinShift) != 1 || final.AntiAssassinShift[0].Unit != "慎" {
		t.Errorf("防刺客变阵丢失：%+v", final.AntiAssassinShift)
	}
	if len(final.Units) != 3 {
		t.Fatalf("最终阶段弈子应以 plan 为准，got %d", len(final.Units))
	}
	jinx := final.Units[0]
	if jinx.Position == nil || jinx.Position.Row != 3 || jinx.Position.Col != 0 {
		t.Errorf("主 C 站位错误：%+v", jinx.Position)
	}
	if jinx.Role != "主 C" || jinx.Star != 3 || jinx.ChampionID != "DA_18_Jinx" {
		t.Errorf("主 C 的定位/星级/ID 错误：%+v", jinx)
	}
	// 出装统计仍来自 builds
	if len(jinx.Items) != 2 || jinx.Items[0].Item != "无尽之刃" {
		t.Errorf("主 C 出装应保留统计：%+v", jinx.Items)
	}
	early := canvas.Stages[0]
	if early.Source != contracts.SourceDerived || early.Level != "5 人口" {
		t.Errorf("前期应为推导阶段：%s / %q", early.Source, early.Level)
	}
}

func TestCompCanvasWithoutPlanKeepsFallback(t *testing.T) {
	canvas, _ := BuildCompCanvas(buildCanvasStore(), "426001")
	if canvas.Board.PositionSource != "unavailable" {
		t.Errorf("无 plan 时 position_source = %q", canvas.Board.PositionSource)
	}
	if canvas.Stages[len(canvas.Stages)-1].Units[0].Position != nil {
		t.Error("无 plan 时不应凭空生成站位")
	}
}

func TestPlanJSONRoundTripKeepsPositions(t *testing.T) {
	planComp, _ := withPlan(buildCanvasStore()).GetMetaCompByID("426001")
	raw, err := json.Marshal(planComp.Plan)
	if err != nil {
		t.Fatal(err)
	}
	var back models.CompPlan
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Final.Units[0].Row != 3 || back.Final.Units[0].Col != 0 || back.AntiAssassinBoard[0].Unit != "慎" {
		t.Errorf("plan 序列化丢字段：%s", raw)
	}
}

func TestTagRankingReordersMatchedComps(t *testing.T) {
	store := withPlan(buildCanvasStore())
	other, _ := store.GetMetaCompByID("426002")
	other.Tags = []string{"reroll"}
	store.AddMetaComp(other)

	us, err := NewUnifiedStore(nil, store, &ToolConfig{EnableMeta: true})
	if err != nil {
		t.Fatal(err)
	}

	resp := &contracts.QueryNLUResponse{MatchedComps: []contracts.CompSummary{
		{ClusterID: "426001"}, {ClusterID: "426002"},
	}}
	// 连败 → 偏好追三阵容：426002 应排到前面
	us.applyTagRanking(resp, []string{"lose_streak"})
	if resp.MatchedComps[0].ClusterID != "426002" {
		t.Errorf("标签加权后首位 = %s, want 426002", resp.MatchedComps[0].ClusterID)
	}
	// 无标签：顺序不变
	resp = &contracts.QueryNLUResponse{MatchedComps: []contracts.CompSummary{{ClusterID: "426001"}, {ClusterID: "426002"}}}
	us.applyTagRanking(resp, nil)
	if resp.MatchedComps[0].ClusterID != "426001" {
		t.Error("无标签时不应重排")
	}
	// 原本无命中：按标签召回
	resp = &contracts.QueryNLUResponse{}
	us.applyTagRanking(resp, []string{"ad_surplus"})
	if len(resp.MatchedComps) != 1 || resp.MatchedComps[0].ClusterID != "426001" {
		t.Errorf("标签召回结果 = %+v", resp.MatchedComps)
	}
}

func hasNote(notes []string, note string) bool {
	for _, n := range notes {
		if n == note {
			return true
		}
	}
	return false
}
