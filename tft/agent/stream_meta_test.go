package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/sagerlabs/awesome/tft/knowledge/contracts"
)

func TestBuildStreamMetaFromMatchedComps(t *testing.T) {
	enriched := &NluEnrichedContext{MatchedComps: []contracts.CompSummary{
		{ClusterID: "426001", Name: "永恒之森", Tier: "S", Levelling: "Fast 8"},
		{ClusterID: "426001", Name: "永恒之森", Tier: "S"}, // 重复 cluster_id 应去重
		{ClusterID: "426002", Name: "法师", Tier: "A"},
		{ClusterID: "", Name: "无 ID"}, // 无 cluster_id 的条目无法定位画布，跳过
	}}
	meta := BuildStreamMeta(enriched)
	if len(meta.Comps) != 2 {
		t.Fatalf("应关联 2 套阵容（去重、跳过空 ID），got %d: %+v", len(meta.Comps), meta.Comps)
	}
	if meta.Comps[0].Name != "永恒之森" || meta.Comps[0].Level != "Fast 8" {
		t.Errorf("首个关联阵容错误：%+v", meta.Comps[0])
	}
	if meta.SuggestionSource != "template" {
		t.Errorf("追问来源应标明 template，got %q", meta.SuggestionSource)
	}
	if len(meta.Suggestions) != 3 {
		t.Fatalf("应有 3 条追问建议，got %d", len(meta.Suggestions))
	}
	for _, s := range meta.Suggestions {
		if !strings.Contains(s, "永恒之森") {
			t.Errorf("追问应引用命中的头号阵容：%q", s)
		}
	}
}

func TestBuildStreamMetaCapsCompRefs(t *testing.T) {
	enriched := &NluEnrichedContext{}
	for i := 0; i < 6; i++ {
		enriched.MatchedComps = append(enriched.MatchedComps, contracts.CompSummary{
			ClusterID: strings.Repeat("x", i+1), Name: "c", Tier: "B",
		})
	}
	if got := len(BuildStreamMeta(enriched).Comps); got != maxStreamCompRefs {
		t.Errorf("最多关联 %d 套阵容，got %d", maxStreamCompRefs, got)
	}
}

func TestBuildStreamMetaWithoutCompsUsesGeneric(t *testing.T) {
	meta := BuildStreamMeta(&NluEnrichedContext{})
	if len(meta.Comps) != 0 {
		t.Errorf("未命中阵容时不应编造关联阵容：%+v", meta.Comps)
	}
	if len(meta.Suggestions) != len(genericSuggestions) {
		t.Errorf("未命中阵容时应给通用追问，got %v", meta.Suggestions)
	}
	if BuildStreamMeta(nil) != nil {
		t.Error("nil 结果应返回 nil（done 事件不带 meta）")
	}
}

func TestEnrichedSinkCapture(t *testing.T) {
	// 没挂 sink 的 context：capture 不 panic、不生效
	captureEnriched(context.Background(), &NluEnrichedContext{UserInput: "x"})

	sink := NewEnrichedSink()
	ctx := WithEnrichedSink(context.Background(), sink)
	if sink.Get() != nil {
		t.Fatal("初始应为空")
	}
	want := &NluEnrichedContext{UserInput: "3-2 6级"}
	captureEnriched(ctx, want)
	if got := sink.Get(); got != want {
		t.Errorf("capture 后应能取回同一结果，got %+v", got)
	}
	if other := EnrichedSinkFrom(context.Background()); other != nil {
		t.Error("未挂载的 context 不应取到 sink")
	}
}

func TestRequestTagsPassThrough(t *testing.T) {
	ctx := WithRequestTags(context.Background(), []string{"win_streak"}, "zh_cn")
	got := requestTagsFrom(ctx)
	if len(got.tags) != 1 || got.locale != "zh_cn" {
		t.Errorf("requestTagsFrom = %+v", got)
	}
	if got := requestTagsFrom(context.Background()); got.tags != nil || got.locale != "" {
		t.Errorf("未设置时应为零值，got %+v", got)
	}
}

func TestEnrichedSinkReadySignalsOnceAndCloseUnblocks(t *testing.T) {
	sink := NewEnrichedSink()
	sink.Capture(&NluEnrichedContext{UserInput: "x"})
	select {
	case <-sink.Ready():
	default:
		t.Fatal("Capture 后 Ready 应已触发")
	}
	if sink.Get() == nil || sink.Get().UserInput != "x" {
		t.Error("Capture 应写入结果")
	}
	// 从未 Capture 的 sink：Close 后 Ready 也要解除阻塞
	empty := NewEnrichedSink()
	empty.Close()
	select {
	case <-empty.Ready():
	default:
		t.Fatal("Close 后 Ready 应解除阻塞")
	}
}
