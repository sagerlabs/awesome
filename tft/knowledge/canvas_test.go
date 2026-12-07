package knowledge

import (
	"testing"

	"github.com/sagerlabs/awesome/tft/knowledge/contracts"
	"github.com/sagerlabs/awesome/tft/knowledge/models"
)

// buildCanvasStore 构造一个最小知识库：两套阵容 + 英雄费用表。
func buildCanvasStore() *Store {
	s := NewStore()
	for name, cost := range map[string]int{
		"乐芙兰": 2, "伊泽瑞尔": 4, "慎": 1, "拉莫斯": 2, "奥恩": 4, "金克丝": 5, "莉莉娅": 3,
	} {
		s.AddChampionProfile(name, &models.ChampionProfile{Name: name, Cost: cost})
	}

	// 阵容 A：S 梯队，6 张卡里 3 张 ≤2 费 → 前期推导需放宽到 3 费才够 4 张
	s.AddMetaComp(&models.MetaComp{
		ClusterID:    "426001",
		TFTSet:       "TFTSet18",
		Units:        []string{"乐芙兰", "伊泽瑞尔", "慎", "拉莫斯", "奥恩", "金克丝"},
		Traits:       []string{"永恒之森 (4)", "法师 (2)"},
		Stars:        []string{"金克丝", "伊泽瑞尔"},
		NameString:   "DA_18_Elderwood, DA_18_Aphelios",
		DisplayNames: []models.DisplayName{{Name: "永恒之森", Type: "trait"}},
		Count:        16202,
		AvgPlacement: 3.4,
		Top4Rate:     0.61,
		WinRate:      0.15,
		Tier:         "S",
		Levelling:    "Fast 8",
		Difficulty:   0.05,
		Builds: []models.CompBuild{{
			Unit:           "金克丝",
			Items:          []string{"鬼索的狂暴之刃", "无尽之刃"},
			PriorityScores: map[string]int{"无尽之刃": 90, "鬼索的狂暴之刃": 70},
		}},
		BuildItems: map[string]models.BuildItem{
			"无尽之刃":    {ItemNames: "DA_18_InfinityEdge", Count: 8000, Pcnt: 0.8},
			"鬼索的狂暴之刃": {ItemNames: "DA_18_GuinsoosRageblade", Count: 5000, Pcnt: 0.5},
		},
	})
	// 阵容 B：A 梯队，全低费
	s.AddMetaComp(&models.MetaComp{
		ClusterID:    "426002",
		TFTSet:       "TFTSet18",
		Units:        []string{"乐芙兰", "慎", "拉莫斯", "莉莉娅"},
		Traits:       []string{"法师 (2)"},
		DisplayNames: []models.DisplayName{{Name: "法师", Type: "trait"}},
		Count:        120,
		AvgPlacement: 4.1,
		Top4Rate:     0.5,
		Tier:         "A",
		Levelling:    "lvl 7",
		Difficulty:   -0.05,
	})
	return s
}

func TestCompCanvasLateStageIsRealData(t *testing.T) {
	canvas, ok := BuildCompCanvas(buildCanvasStore(), "426001")
	if !ok {
		t.Fatal("阵容 426001 应存在")
	}
	if canvas.Name != "永恒之森" {
		t.Errorf("Name = %q，应为 display_names 拼接", canvas.Name)
	}
	if canvas.Tier != "S" || canvas.Stats.SampleCount != 16202 {
		t.Errorf("基础统计错误：tier=%q sample=%d", canvas.Tier, canvas.Stats.SampleCount)
	}
	if canvas.Level != "Fast 8" || canvas.LevelDisplay != "速 8 成型" {
		t.Errorf("节奏映射错误：%q / %q", canvas.Level, canvas.LevelDisplay)
	}
	if canvas.Subtitle != "永恒之森 · 法师" {
		t.Errorf("Subtitle = %q", canvas.Subtitle)
	}

	late := canvas.Stages[len(canvas.Stages)-1]
	if late.Key != contracts.StageLate || late.Source != contracts.SourceData {
		t.Errorf("最后阶段应为 late/data，got %s/%s", late.Key, late.Source)
	}
	if len(late.Units) != 6 {
		t.Fatalf("late 阶段应含全部 6 张卡，got %d", len(late.Units))
	}
	if len(late.Traits) != 2 || late.Traits[0].Count != 4 {
		t.Errorf("late 阶段羁绊应为真实值，got %+v", late.Traits)
	}

	// 费用来自 champion_profiles
	byName := map[string]contracts.CanvasUnit{}
	for _, u := range late.Units {
		byName[u.Name] = u
	}
	if byName["金克丝"].Cost != 5 || byName["慎"].Cost != 1 {
		t.Errorf("费用映射错误：金克丝=%d 慎=%d", byName["金克丝"].Cost, byName["慎"].Cost)
	}

	// 核心位装备：优先级分排序 + 携带率
	jinx := byName["金克丝"]
	if jinx.Role != "核心" || len(jinx.Items) != 2 {
		t.Fatalf("金克丝应为核心并带 2 件装备，got %+v", jinx)
	}
	if jinx.Items[0].Item != "无尽之刃" || jinx.Items[0].Priority != 90 || jinx.Items[0].UsageShare != 0.8 {
		t.Errorf("装备应按优先级分降序并带携带率，got %+v", jinx.Items[0])
	}
	if jinx.StarPriority != 1 {
		t.Errorf("追三优先级：金克丝应为 1，got %d", jinx.StarPriority)
	}
	if byName["伊泽瑞尔"].StarPriority != 2 {
		t.Errorf("追三优先级：伊泽瑞尔应为 2，got %d", byName["伊泽瑞尔"].StarPriority)
	}
}

func TestCompCanvasDerivedEarlyOmittedWhenTooFewCheapUnits(t *testing.T) {
	canvas, _ := BuildCompCanvas(buildCanvasStore(), "426001")
	for _, st := range canvas.Stages {
		if st.Key == contracts.StageEarly {
			t.Fatalf("≤3 费的卡只有 3 张（<4），不应产出 early 阶段，got %+v", st)
		}
	}
	for _, n := range canvas.DataNotes {
		if n == contracts.NoteStageEarlyDerived {
			t.Errorf("未产出 early 阶段却声明了 %s", n)
		}
	}
	// mid：≤4 费有 5 张（乐芙兰/伊泽瑞尔/慎/拉莫斯/奥恩）→ 应产出，且必须标 derived
	found := false
	for _, st := range canvas.Stages {
		if st.Key == contracts.StageMid {
			found = true
			if len(st.Units) != 5 {
				t.Errorf("mid 阶段应含 5 张 ≤4 费卡，got %d", len(st.Units))
			}
			if st.Source != contracts.SourceDerived {
				t.Errorf("mid 阶段为推导内容，Source 应为 derived，got %q", st.Source)
			}
			for _, u := range st.Units {
				if u.Cost == 0 || u.Cost > 4 {
					t.Errorf("mid 阶段只应含 ≤4 费且费用已知的弈子，got %s(cost=%d)", u.Name, u.Cost)
				}
			}
		}
	}
	if !found {
		t.Fatal("≤4 费有 5 张，应产出 mid 阶段")
	}
	noteMid := false
	for _, n := range canvas.DataNotes {
		if n == contracts.NoteStageMidDerived {
			noteMid = true
		}
	}
	if !noteMid {
		t.Errorf("产出了推导的 mid 阶段，DataNotes 应声明 %s", contracts.NoteStageMidDerived)
	}
}

func TestCompCanvasDeclaresUnavailableCapabilities(t *testing.T) {
	canvas, _ := BuildCompCanvas(buildCanvasStore(), "426001")
	want := map[string]bool{
		contracts.NotePositionUnavailable: false,
		contracts.NoteCompCodeUnavailable: false,
		contracts.NotePivotUnavailable:    false,
		contracts.NoteEconTipUnavailable:  false,
	}
	for _, n := range canvas.DataNotes {
		if _, ok := want[n]; ok {
			want[n] = true
		}
	}
	for n, got := range want {
		if !got {
			t.Errorf("DataNotes 应声明 %s", n)
		}
	}
	if canvas.CompCode != "" || canvas.Pivot != nil {
		t.Errorf("知识库没有阵容码/变阵数据，不应编造：%q %v", canvas.CompCode, canvas.Pivot)
	}
	if canvas.Board.PositionSource != "unavailable" || canvas.Board.Rows != 4 || canvas.Board.Cols != 7 {
		t.Errorf("棋盘规格错误：%+v", canvas.Board)
	}
	for _, st := range canvas.Stages {
		if st.EconTip != "" || len(st.AntiAssassinShift) != 0 {
			t.Errorf("%s 阶段不应编造运营文案/换位方案", st.Key)
		}
		for _, u := range st.Units {
			if u.Position != nil {
				t.Errorf("不应编造站位：%s %+v", u.Name, u.Position)
			}
			for _, it := range u.Items {
				if it.Reason != "" {
					t.Errorf("不应编造装备理由：%s", it.Item)
				}
			}
		}
	}
}

func TestCompCanvasUnknownOrEmpty(t *testing.T) {
	s := buildCanvasStore()
	if _, ok := BuildCompCanvas(s, "nope"); ok {
		t.Error("不存在的 clusterID 应返回 false")
	}
	if _, ok := BuildCompCanvas(nil, "426001"); ok {
		t.Error("nil store 应返回 false")
	}
	var us *UnifiedStore
	if _, ok := us.CompCanvas("426001"); ok {
		t.Error("nil UnifiedStore 应返回 false")
	}
	if b := us.CompBoard(); b == nil || len(b.Comps) != 0 {
		t.Error("nil UnifiedStore 应返回空榜单")
	}
}

func TestCompBoardSortedByTierThenPlacement(t *testing.T) {
	board := BuildCompBoard(buildCanvasStore())
	if board.TFTSet != "TFTSet18" || board.SampleFloor != MinSampleFloorForStats {
		t.Errorf("榜单元信息错误：set=%q floor=%d", board.TFTSet, board.SampleFloor)
	}
	if len(board.Comps) != 2 {
		t.Fatalf("应有 2 套阵容，got %d", len(board.Comps))
	}
	if board.Comps[0].ClusterID != "426001" || board.Comps[1].ClusterID != "426002" {
		t.Errorf("S 梯队应排在 A 梯队前：%+v", board.Comps)
	}
	if got := board.Comps[0].Carries; len(got) != 1 || got[0] != "金克丝" {
		t.Errorf("核心弈子错误：%v", got)
	}
	if board.Comps[1].Stats.SampleCount != 120 {
		t.Error("低样本阵容照常列出（由前端按 SampleFloor 标注）")
	}
	// 难度均值为两套阵容的平均
	if d := board.DifficultyAvg; d < -1e-9 || d > 1e-9 {
		t.Errorf("难度均值应为 (0.05 + -0.05)/2 = 0，got %v", d)
	}
}

func TestCompBoardAuthorCompsAfterRanked(t *testing.T) {
	s := buildCanvasStore()
	// 作者推荐阵容：评级 SS/S 但没有胜率统计 → 不能排在有统计的阵容前面
	s.AddMetaComp(&models.MetaComp{
		ClusterID: "qq1", TFTSet: "TFTSet18", Tier: "SS", Author: "某作者",
		Units: []string{"金克丝", "慎"}, PositionSource: "qq",
		Plan: &models.CompPlan{Final: models.BoardSnapshot{Units: []models.BoardUnit{{Name: "金克丝", Row: 3, Col: 3}}}},
	})
	s.AddMetaComp(&models.MetaComp{
		ClusterID: "qq2", TFTSet: "TFTSet18", Tier: "S", Author: "某作者",
		Units: []string{"乐芙兰", "慎"},
	})
	board := BuildCompBoard(s)
	want := []string{"426001", "426002", "qq1", "qq2"}
	if len(board.Comps) != len(want) {
		t.Fatalf("应有 %d 套阵容，got %d", len(want), len(board.Comps))
	}
	for i, id := range want {
		if board.Comps[i].ClusterID != id {
			t.Fatalf("排序错误：第 %d 个应为 %s，got %+v", i, id, board.Comps)
		}
	}
	if board.Comps[2].Author != "某作者" || board.Comps[2].Stats.SampleCount != 0 {
		t.Errorf("作者推荐阵容应带署名且样本为 0：%+v", board.Comps[2])
	}
	if board.Comps[0].Author != "" {
		t.Errorf("有统计的阵容不应标作者：%+v", board.Comps[0])
	}

	// 画布：作者、来源、难度、运营文案透出；零样本统计如实为 0，由前端显示"—"
	s.AddMetaComp(&models.MetaComp{
		ClusterID: "qq3", TFTSet: "TFTSet18", Tier: "S", Author: "云顶小猪",
		SourceURL: "https://lol.qq.com/tft/", DifficultyLabel: "高手进阶", Description: "先攒钱上九。",
		Units: []string{"乐芙兰", "慎"},
	})
	c, ok := BuildCompCanvas(s, "qq3")
	if !ok || c == nil {
		t.Fatal("作者推荐阵容应能构建画布")
	}
	if c.Author != "云顶小猪" || c.SourceURL != "https://lol.qq.com/tft/" || c.DifficultyLabel != "高手进阶" || c.Notes != "先攒钱上九。" {
		t.Errorf("画布署名信息错误：%+v", c)
	}
	if c.Stats.SampleCount != 0 {
		t.Errorf("作者推荐阵容不应有样本统计：%+v", c.Stats)
	}
}

func TestLevelDisplay(t *testing.T) {
	cases := map[string]string{
		"Fast 8":   "速 8 成型",
		"Fast 9":   "速 9 成型",
		"Standard": "标准节奏",
		"lvl 7":    "7 级成型",
		"lvl 10":   "10 级成型",
		"weird":    "weird",
		"":         "",
	}
	for in, want := range cases {
		if got := levelDisplay(in); got != want {
			t.Errorf("levelDisplay(%q) = %q, want %q", in, got, want)
		}
	}
}
