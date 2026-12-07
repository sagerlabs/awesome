package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/sagerlabs/awesome/tft/knowledge/contracts"
)

// ════════════════════════════════════════════════════════════════════════════
// 知识检索结果透出（UI 画布联动）
//
// 流式链路里 NLU → knowledge → LLM 三个节点在 graph 内部串起来，命中的阵容
// 在 data_lookup 节点算完后对 handler 不可见。EnrichedSink 是一个按请求
// 隔离的"接收槽"：handler 把它放进 context，data_lookup 节点把结果写进去，
// 流结束时 handler 取出来组装 StreamMeta（关联阵容 + 追问建议）。
// 走 context 而不是 Agent 字段，保证并发请求互不串扰。
// ════════════════════════════════════════════════════════════════════════════

// EnrichedSink 接收一次请求的知识检索结果。零值可用。
type EnrichedSink struct {
	mu       sync.Mutex
	enriched *NluEnrichedContext
}

type enrichedSinkKey struct{}

// WithEnrichedSink 把接收槽挂到 context 上，供 graph 的 data_lookup 节点写入。
func WithEnrichedSink(ctx context.Context, sink *EnrichedSink) context.Context {
	if sink == nil {
		return ctx
	}
	return context.WithValue(ctx, enrichedSinkKey{}, sink)
}

// EnrichedSinkFrom 取出 context 上的接收槽；没有则返回 nil。
func EnrichedSinkFrom(ctx context.Context) *EnrichedSink {
	sink, _ := ctx.Value(enrichedSinkKey{}).(*EnrichedSink)
	return sink
}

// NewEnrichedSink 创建一个空的接收槽。
func NewEnrichedSink() *EnrichedSink { return &EnrichedSink{} }

// Get 返回已写入的检索结果（可能为 nil）。
func (s *EnrichedSink) Get() *NluEnrichedContext {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enriched
}

// captureEnriched 由 data_lookup 节点调用：context 上有接收槽才写入。
func captureEnriched(ctx context.Context, result *NluEnrichedContext) {
	sink := EnrichedSinkFrom(ctx)
	if sink == nil || result == nil {
		return
	}
	sink.mu.Lock()
	sink.enriched = result
	sink.mu.Unlock()
}

// ── 追问建议 ────────────────────────────────────────────────────────────────

const (
	// maxStreamCompRefs 一条回答最多关联这么多阵容（画布只需头部几个）。
	maxStreamCompRefs        = 3
	suggestionSourceTemplate = "template"
)

// genericSuggestions 没有命中具体阵容时的通用追问。
var genericSuggestions = []string{
	"当前版本最强的三套阵容是什么？",
	"我有羊刀和珠光护手，可以玩什么？",
	"告诉我阶段、血量和装备，帮我判断这局怎么打",
}

// BuildStreamMeta 把知识检索结果压成随 done 事件下发的结构化附件。
//
// 追问建议当前用固定模板按命中的头号阵容生成（SuggestionSource=template），
// 内容只引用真实命中的阵容名，不由模型自由发挥；LLM 生成版为预留能力。
func BuildStreamMeta(enriched *NluEnrichedContext) *contracts.StreamMeta {
	if enriched == nil {
		return nil
	}
	meta := &contracts.StreamMeta{SuggestionSource: suggestionSourceTemplate}

	seen := make(map[string]struct{}, len(enriched.MatchedComps))
	for _, comp := range enriched.MatchedComps {
		id := strings.TrimSpace(comp.ClusterID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		meta.Comps = append(meta.Comps, contracts.CompRef{
			ClusterID: id,
			Name:      comp.Name,
			Tier:      comp.Tier,
			Level:     comp.Levelling,
		})
		if len(meta.Comps) >= maxStreamCompRefs {
			break
		}
	}

	if len(meta.Comps) == 0 {
		meta.Suggestions = append([]string(nil), genericSuggestions...)
		return meta
	}
	top := meta.Comps[0].Name
	if top == "" {
		top = "这套阵容"
	}
	meta.Suggestions = []string{
		fmt.Sprintf("「%s」D不到核心卡怎么变阵？", top),
		fmt.Sprintf("「%s」最怕什么阵容？", top),
		fmt.Sprintf("「%s」海克斯强化优先选什么？", top),
	}
	return meta
}
