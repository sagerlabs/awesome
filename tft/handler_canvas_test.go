package tft

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"

	"github.com/cloudwego/eino/schema"
	"github.com/sagerlabs/awesome/tft/agent"
	"github.com/sagerlabs/awesome/tft/knowledge/contracts"
)

// fakeCanvas 是 CanvasProvider 的测试桩。
type fakeCanvas struct{}

func (fakeCanvas) CompCanvas(clusterID string) (*contracts.CompCanvas, bool) {
	if clusterID != "426001" {
		return nil, false
	}
	return &contracts.CompCanvas{
		ClusterID: "426001",
		Name:      "永恒之森",
		Tier:      "S",
		Stages: []*contracts.CompStage{{
			Key: contracts.StageLate, Source: contracts.SourceData,
		}},
		Board:     contracts.BoardSpec{Rows: 4, Cols: 7, PositionSource: "unavailable"},
		DataNotes: []string{contracts.NotePositionUnavailable},
	}, true
}

func (fakeCanvas) CompBoard() *contracts.CompBoard {
	return &contracts.CompBoard{
		TFTSet:      "TFTSet18",
		SampleFloor: 200,
		Comps: []contracts.CompBoardEntry{
			{ClusterID: "426001", Name: "永恒之森", Tier: "S", Stats: contracts.CompStats{SampleCount: 16202}},
			{ClusterID: "426002", Name: "法师", Tier: "A", Stats: contracts.CompStats{SampleCount: 120}},
		},
	}
}

func getJSON(e *gin.Engine, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	return w
}

func TestModulesRegistry(t *testing.T) {
	w := getJSON(newTestRouter(&stubAgent{}), "/v1/tft/modules")
	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Modules         []contracts.ModuleInfo `json:"modules"`
		CanvasAvailable bool                   `json:"canvas_available"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Modules) != 4 {
		t.Fatalf("应有 4 个模块，got %d", len(resp.Modules))
	}
	want := map[string]string{
		"assistant": contracts.ModuleReady,
		"meta":      contracts.ModuleReady,
		"history":   contracts.ModulePlanned,
		"odds":      contracts.ModulePlanned,
	}
	for _, m := range resp.Modules {
		if want[m.Key] != m.Status {
			t.Errorf("模块 %s 状态应为 %s，got %s", m.Key, want[m.Key], m.Status)
		}
		if m.Name == "" || m.Endpoint == "" {
			t.Errorf("模块 %s 缺少 Name/Endpoint", m.Key)
		}
	}
	// 测试桩没有画布数据源
	if resp.CanvasAvailable {
		t.Error("stub agent 没有 canvas，canvas_available 应为 false")
	}
}

func newCanvasRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	h := &Handler{ag: &stubAgent{}, logger: logger, canvas: fakeCanvas{}}
	e := gin.New()
	h.RegisterRoutes(e)
	return e
}

func TestCompBoardAndCanvas(t *testing.T) {
	e := newCanvasRouter()

	w := getJSON(e, "/v1/tft/comps")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"cluster_id":"426001"`) {
		t.Fatalf("版本梯队应返回阵容列表，got %d: %s", w.Code, w.Body.String())
	}

	w = getJSON(e, "/v1/tft/comps/426001")
	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Success bool                  `json:"success"`
		Data    *contracts.CompCanvas `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.Success || resp.Data == nil || resp.Data.Name != "永恒之森" {
		t.Fatalf("画布数据错误：%+v", resp.Data)
	}
	if resp.Data.Board.PositionSource != "unavailable" {
		t.Errorf("无站位数据时 position_source 应为 unavailable，got %q", resp.Data.Board.PositionSource)
	}
}

func TestCompCanvasNotFound(t *testing.T) {
	w := getJSON(newCanvasRouter(), "/v1/tft/comps/nope")
	if w.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"comp_not_found"`) {
		t.Errorf("应返回结构化错误码，got %s", w.Body.String())
	}
}

func TestCanvasEndpointsDegradeWithoutKnowledge(t *testing.T) {
	e := newTestRouter(&stubAgent{}) // canvas == nil
	for _, path := range []string{"/v1/tft/comps", "/v1/tft/comps/426001"} {
		w := getJSON(e, path)
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s：knowledge 未加载应返回 503，got %d", path, w.Code)
		}
		if !strings.Contains(w.Body.String(), `"canvas_unavailable"`) {
			t.Errorf("%s：应返回 canvas_unavailable 错误码，got %s", path, w.Body.String())
		}
	}
}

func TestReservedModulesReturn501(t *testing.T) {
	e := newTestRouter(&stubAgent{})
	for _, key := range []string{"history", "odds"} {
		w := getJSON(e, "/v1/tft/"+key)
		if w.Code != http.StatusNotImplemented {
			t.Errorf("%s：预留模块应返回 501，got %d", key, w.Code)
		}
		if !strings.Contains(w.Body.String(), `"not_implemented"`) {
			t.Errorf("%s：应返回 not_implemented 错误码，got %s", key, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"module":"`+key+`"`) {
			t.Errorf("%s：响应应标明模块 key，got %s", key, w.Body.String())
		}
	}
}

func TestStreamDoneCarriesMeta(t *testing.T) {
	// stub agent 不经过 data_lookup 节点，sink 为空 → done 事件不带 meta，
	// 但必须是合法 JSON 且 type=done（前端兼容：meta 可缺省）
	w := postJSON(newTestRouter(&stubAgent{}), "/v1/tft/nlu/stream", `{"input":"hi"}`, nil)
	var chunk *StreamChunk
	for _, line := range strings.Split(w.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data:") || !strings.Contains(line, `"type":"done"`) {
			continue
		}
		var c StreamChunk
		if err := json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &c); err != nil {
			t.Fatalf("done 事件应为合法 JSON：%v (%s)", err, line)
		}
		chunk = &c
	}
	if chunk == nil {
		t.Fatalf("流应以 done 事件结束，got %s", w.Body.String())
	}
	if chunk.Type != "done" || chunk.Meta != nil {
		t.Errorf("stub 链路的 done 不应带 meta，got %+v", chunk)
	}
}

// stubWithTaggedStream 模拟 graph：data_lookup 先写入检索结果，再流出文本。
func taggedStreamAgent() *stubAgent {
	return &stubAgent{nluAnalyzeStreamFn: func(ctx context.Context, in string) (*schema.StreamReader[*agent.GraphOutput], error) {
		if sink := agent.EnrichedSinkFrom(ctx); sink != nil {
			sink.Capture(&agent.NluEnrichedContext{UserInput: in, MatchedComps: []contracts.CompSummary{{ClusterID: "426001", Name: "永恒之森", Tier: "S"}}})
		}
		return schema.StreamReaderFromArray([]*agent.GraphOutput{{LLMAdvice: "先"}, {LLMAdvice: "手"}}), nil
	}}
}

func newTaggedRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	h := &Handler{ag: taggedStreamAgent(), logger: logger, canvas: fakeCanvas{}}
	e := gin.New()
	h.RegisterRoutes(e)
	return e
}

// SSE 双事件流：comp_card 必须先于第一段文本到达，随后才是 message 与 done。
func TestStreamEmitsCompCardBeforeMessage(t *testing.T) {
	w := postJSON(newTaggedRouter(), "/v1/tft/nlu/stream", `{"input":"hi","tags":["win_streak"],"locale":"zh_cn"}`, nil)
	body := w.Body.String()
	cardIdx := strings.Index(body, "event: comp_card")
	msgIdx := strings.Index(body, "event: message")
	if cardIdx == -1 || msgIdx == -1 || cardIdx > msgIdx {
		t.Fatalf("应先 comp_card 后 message：\n%s", body)
	}
	var card StreamChunk
	for _, line := range strings.Split(body[:msgIdx], "\n") {
		if strings.HasPrefix(line, "data:") {
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &card); err != nil {
				t.Fatalf("comp_card 载荷应为合法 JSON：%v", err)
			}
		}
	}
	if card.Type != "comp_card" || card.Card == nil || card.Card.ClusterID != "426001" {
		t.Errorf("comp_card 载荷错误：%+v", card)
	}
	if !strings.Contains(body, `"type":"done"`) {
		t.Error("流应以 done 结束")
	}
}

func TestStreamRequestAcceptsTagsAndLocale(t *testing.T) {
	w := postJSON(newTaggedRouter(), "/v1/tft/nlu/stream", `{"input":"hi","tags":["unknown_tag"],"locale":"en_us"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("携带未知标签不应 400，got %d", w.Code)
	}
}

func TestStreamWithoutKnowledgeHitEmitsNoCompCard(t *testing.T) {
	// 默认 stubAgent 不经过 data_lookup，sink 为空 → 不应有 comp_card
	w := postJSON(newTestRouter(&stubAgent{}), "/v1/tft/nlu/stream", `{"input":"hi"}`, nil)
	if strings.Contains(w.Body.String(), "comp_card") {
		t.Error("没有命中阵容时不应推送 comp_card")
	}
}
