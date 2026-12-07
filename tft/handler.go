package tft

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"

	"github.com/sagerlabs/awesome/tft/agent"
	"github.com/sagerlabs/awesome/tft/data"
	"github.com/sagerlabs/awesome/tft/knowledge"
	"github.com/sagerlabs/awesome/tft/knowledge/contracts"
	"github.com/sagerlabs/awesome/tft/session"
	"github.com/sagerlabs/awesome/tft/sse"
	"github.com/sagerlabs/awesome/tft/trace"
)

// agentService 是 Handler 实际用到的 agent 能力面。
// 用接口而不是 *agent.Agent，让 HTTP 层可以在测试里用 stub 替换推理。
type agentService interface {
	Analyze(ctx context.Context, rawInput string) (*agent.GraphOutput, error)
	AnalyzeStream(ctx context.Context, rawInput string) (*schema.StreamReader[*agent.GraphOutput], error)
	NluAnalyze(ctx context.Context, rawInput string) (*agent.NluEnrichedContext, error)
	NluAnalyzeStream(ctx context.Context, rawInput string) (*schema.StreamReader[*agent.GraphOutput], error)
	RecordAdvice(ctx context.Context, userInput string, advice string, intent string)
}

// Handler TFT Copilot 的 HTTP 处理器
type Handler struct {
	ag     agentService
	store  *data.Store // 保留引用用于健康检查上报数据状态
	logger *logrus.Logger
	// canvas 阵容画布 / 版本梯队数据源；knowledge 未加载时为 nil（相关端点降级 503）
	canvas agent.CanvasProvider
}

// NewHandler 初始化 Handler，加载数据 + 编译 Graph
func NewHandler(ctx context.Context, logger *logrus.Logger) (*Handler, error) {
	logger.Info("开始初始化 TFT Handler")

	// 1. 加载数据
	logger.WithField("data_dir", data.GetDataDir()).Info("加载 TFT 数据文件")
	store, err := data.NewStore(data.GetDataDir())
	if err != nil {
		logger.WithError(err).Error("数据加载失败")
		return nil, fmt.Errorf("load tft data: %w", err)
	}
	logger.WithField("comp_count", len(store.AllComps())).Info("数据加载完成")

	// 国服官网阵容（作者推荐阵容：真实站位 + 运营文案，没有胜率统计）追加进检索索引；
	// 没有这个文件时按"未接入该数据源"处理，不报错。
	qqComps, err := data.LoadExtraCompsFile(filepath.Join(knowledge.GetKnowledgeDir(), "comps_qq_for_agent.json"))
	if err != nil {
		logger.WithError(err).Warn("国服官网阵容索引加载失败，跳过")
	} else if n := store.AddComps(qqComps); n > 0 {
		logger.WithField("qq_comp_count", n).Info("已追加国服官网阵容")
	}

	// 2. 初始化 Agent
	logger.Info("初始化 Eino Agent（编译 Graph + 加载 LLM）")

	// 从环境变量读链路追踪开关：TRACE=true 开启节点级耗时日志
	enableTrace := os.Getenv("TRACE") == "true"

	// DISABLE_LEGACY_GRAPH=true 跳过 legacy analyze graph 编译（主链路 NLU 不受影响）
	disableLegacyGraph := os.Getenv("DISABLE_LEGACY_GRAPH") == "true"

	a, err := agent.NewAgentWithConfig(ctx, store, &agent.AgentConfig{
		Logger:             logger,
		EnableTrace:        enableTrace,
		DisableLegacyGraph: disableLegacyGraph,
	})
	if err != nil {
		logger.WithError(err).Error("Agent 初始化失败")
		return nil, fmt.Errorf("init tft agent: %w", err)
	}
	logger.Info("TFT Handler 初始化完成")

	h := &Handler{ag: a, store: store, logger: logger}
	// 画布数据源来自 agent 持有的 knowledge store（接口断言失败则保持 nil）
	h.canvas = a.Canvas()
	if h.canvas == nil {
		logger.Warn("knowledge 未加载：阵容画布与版本梯队端点将返回 503")
	}
	return h, nil
}

// ── 请求/响应结构体 ────────────────────────────────────────────────────────────

type AnalyzeRequest struct {
	Input string `json:"input"`
	Plain bool   `json:"plain"` // true = data 字段直接输出纯文本，方便 curl 测试
}

type AnalyzeResponse struct {
	Success bool               `json:"success"`
	Data    *agent.GraphOutput `json:"data,omitempty"`
	Error   string             `json:"error,omitempty"`
}

// resolveLocale 语言地区缺省为 zh_cn；当前知识库只有中文，其他值只做留痕。
func resolveLocale(locale string) string {
	if strings.TrimSpace(strings.ToLower(locale)) == "" {
		return "zh_cn"
	}
	return strings.ToLower(strings.TrimSpace(locale))
}

type StreamChunk struct {
	Type    string `json:"type"`
	Content string `json:"content,omitempty"`
	Error   string `json:"error,omitempty"`
	// Meta 仅 done 事件携带：本次回答关联的阵容 + 追问建议（UI 画布联动）。
	Meta *contracts.StreamMeta `json:"meta,omitempty"`
	// Card 仅 comp_card 事件携带：知识检索命中的头号阵容完整画布。
	// 在 LLM 开始输出之前推送，前端右侧棋盘可以先渲染出来。
	Card *contracts.CompCanvas `json:"card,omitempty"`
}

type NluAnalyzeRequest struct {
	Input string `json:"input"`
	// SessionID scopes the coach feedback loop to one conversation. Clients that
	// want "you said X last turn" behaviour send a stable ID per conversation;
	// omitting it makes the request stateless (no cross-conversation memory).
	SessionID string `json:"session_id"`
	// Tags 局内快捷标签（win_streak / need_frontline / ad_surplus ...）。
	// 非空时知识检索按标签权重给候选阵容排序；未知标签忽略。
	Tags []string `json:"tags"`
	// Locale 语言地区，默认 zh_cn。
	Locale string `json:"locale"`
}

type NluAnalyzeResponse struct {
	Success bool           `json:"success"`
	Data    *agent.Context `json:"data,omitempty"`
	Error   string         `json:"error,omitempty"`
}

// ── 路由注册 ───────────────────────────────────────────────────────────────────

func (h *Handler) RegisterRoutes(e *gin.Engine) {
	group := e.Group("/v1")
	// Primary（主链路）：NLU + knowledge，当前推荐给前端和测试用例使用。
	group.POST("/tft/nlu", h.NluAnalyze)
	group.POST("/tft/nlu/stream", h.NluAnalyzeStream)

	// Legacy（历史兼容）：保留早期 analyze graph，方便对比和回归。
	// Deprecated: use /v1/tft/nlu and /v1/tft/nlu/stream instead.
	group.POST("/tft/analyze", h.deprecationMiddleware(), h.Analyze)
	group.POST("/tft/analyze/stream", h.deprecationMiddleware(), h.AnalyzeStream)
	group.GET("/tft/health", h.Health)

	// UI 画布（原型 tft_ai_web_ui.tsx 对应的后端能力）
	group.GET("/tft/modules", h.Modules)              // 模块注册表（侧栏导航）
	group.GET("/tft/comps", h.CompBoard)              // 版本梯队
	group.GET("/tft/comps/:cluster_id", h.CompCanvas) // 单阵容画布
	// 预留模块：端点先占位，统一返回 501 + 结构化说明
	group.GET("/tft/history", h.reservedModule("history"))
	group.GET("/tft/odds", h.reservedModule("odds"))
}

// ── POST /v1/tft/analyze ──────────────────────────────────────────────────────

func (h *Handler) Analyze(c *gin.Context) {
	log := h.logger

	var req AnalyzeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.WithError(err).Warn("请求体解析失败")
		c.JSON(http.StatusBadRequest, AnalyzeResponse{Success: false, Error: "invalid request body"})
		return
	}
	if req.Input == "" {
		log.Warn("input 字段为空")
		c.JSON(http.StatusBadRequest, AnalyzeResponse{Success: false, Error: "input is required"})
		return
	}

	// 1. 生成或获取trace_id
	traceID := c.GetHeader("X-Trace-ID")
	if traceID == "" {
		traceID = trace.NewTraceID()
	}

	// 2. 注入到context
	ctx := trace.WithTraceID(context.Background(), traceID)

	log.WithFields(logrus.Fields{
		"trace_id": traceID,
		"endpoint": "/v1/tft/analyze",
		"api_mode": "legacy",
		"input":    req.Input,
	}).Info("请求开始")
	start := time.Now()

	// 用独立 context，不受客户端断开影响
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	output, err := h.ag.Analyze(ctx, req.Input)
	if err != nil {
		if errors.Is(err, agent.ErrLegacyGraphDisabled) {
			c.JSON(http.StatusGone, AnalyzeResponse{Success: false, Error: "legacy analyze endpoint is disabled; use /v1/tft/nlu"})
			return
		}
		log.WithError(err).WithFields(logrus.Fields{
			"trace_id": traceID,
			"input":    req.Input,
			"elapsed":  time.Since(start).String(),
		}).Error("Agent 推理失败")
		c.JSON(http.StatusInternalServerError, AnalyzeResponse{Success: false, Error: err.Error()})
		return
	}

	log.WithFields(logrus.Fields{
		"trace_id":  traceID,
		"input":     req.Input,
		"elapsed":   time.Since(start).String(),
		"rec_count": len(output.Recommendations),
		"success":   true,
	}).Info("请求结束")

	c.JSON(http.StatusOK, AnalyzeResponse{Success: true, Data: output})
}

// ── POST /v1/tft/analyze/stream ───────────────────────────────────────────────

func (h *Handler) AnalyzeStream(c *gin.Context) {
	log := h.logger

	var req AnalyzeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.WithError(err).Warn("流式请求体解析失败")
		c.JSON(http.StatusBadRequest, AnalyzeResponse{Success: false, Error: "invalid request body"})
		return
	}
	if req.Input == "" {
		log.Warn("流式接口 input 字段为空")
		c.JSON(http.StatusBadRequest, AnalyzeResponse{Success: false, Error: "input is required"})
		return
	}

	// 1. 生成或获取trace_id
	traceID := c.GetHeader("X-Trace-ID")
	if traceID == "" {
		traceID = trace.NewTraceID()
	}

	// 2. 注入到context
	ctx := trace.WithTraceID(c.Request.Context(), traceID)

	log.WithFields(logrus.Fields{
		"trace_id": traceID,
		"endpoint": "/v1/tft/analyze/stream",
		"api_mode": "legacy",
		"input":    req.Input,
	}).Info("请求开始")

	// ── SSE panic 修复 ────────────────────────────────────────────────────────
	// gin 的 c.Writer 实现了 http.Flusher，但 sse.Server 内部直接断言
	// 提前检查，避免 panic，给客户端一个明确的错误
	if _, ok := c.Writer.(http.Flusher); !ok {
		log.Error("当前 ResponseWriter 不支持流式推送（不实现 http.Flusher）")
		c.JSON(http.StatusInternalServerError, AnalyzeResponse{
			Success: false, Error: "streaming not supported",
		})
		return
	}

	log.WithField("input", req.Input).Info("开始流式分析")

	reqLog := log.WithFields(logrus.Fields{
		"trace_id": traceID,
		"endpoint": "/v1/tft/analyze/stream",
	})

	var srv *sse.Server
	srv = sse.NewServer(
		sse.WithBufferSize(100),
		sse.WithOnConnect(func(_ chan *sse.Event) {
			// 流式接口保留 c.Request.Context()：客户端断开时级联取消推理
			go h.runStream(ctx, req.Input, req.Plain, srv, traceID, reqLog)
		}),
	)

	srv.ServeHTTP(c.Writer, c.Request)
}

// ── POST /v1/tft/nlu ──────────────────────────────────────────────────────

func (h *Handler) NluAnalyze(c *gin.Context) {
	log := h.logger

	var req NluAnalyzeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.WithError(err).Warn("NLU请求体解析失败")
		c.JSON(http.StatusBadRequest, NluAnalyzeResponse{Success: false, Error: "invalid request body"})
		return
	}
	if req.Input == "" {
		log.Warn("NLU input 字段为空")
		c.JSON(http.StatusBadRequest, NluAnalyzeResponse{Success: false, Error: "input is required"})
		return
	}

	// 1. 生成或获取trace_id
	traceID := c.GetHeader("X-Trace-ID")
	if traceID == "" {
		traceID = trace.NewTraceID()
	}

	// 2. 注入到context
	ctx := trace.WithTraceID(context.Background(), traceID)
	ctx = session.WithID(ctx, resolveSessionID(req.SessionID, c))
	ctx = agent.WithRequestTags(ctx, req.Tags, resolveLocale(req.Locale))

	log.WithFields(logrus.Fields{
		"trace_id": traceID,
		"endpoint": "/v1/tft/nlu",
		"api_mode": "primary",
		"input":    req.Input,
	}).Info("请求开始")
	start := time.Now()

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	result, err := h.ag.NluAnalyze(ctx, req.Input)
	if err != nil {
		log.WithError(err).WithFields(logrus.Fields{
			"trace_id": traceID,
			"input":    req.Input,
			"elapsed":  time.Since(start).String(),
		}).Error("NLU分析失败")
		c.JSON(http.StatusInternalServerError, NluAnalyzeResponse{Success: false, Error: err.Error()})
		return
	}

	log.WithFields(logrus.Fields{
		"trace_id": traceID,
		"input":    req.Input,
		"elapsed":  time.Since(start).String(),
		"intent":   result.Ctx.Intent,
		"success":  true,
	}).Info("请求结束")

	c.JSON(http.StatusOK, NluAnalyzeResponse{Success: true, Data: &result.Ctx})
}

// ── POST /v1/tft/nlu/stream ───────────────────────────────────────────────

func (h *Handler) NluAnalyzeStream(c *gin.Context) {
	log := h.logger

	var req NluAnalyzeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.WithError(err).Warn("NLU流式请求体解析失败")
		c.JSON(http.StatusBadRequest, NluAnalyzeResponse{Success: false, Error: "invalid request body"})
		return
	}
	if req.Input == "" {
		log.Warn("NLU流式接口 input 字段为空")
		c.JSON(http.StatusBadRequest, NluAnalyzeResponse{Success: false, Error: "input is required"})
		return
	}

	// 1. 生成或获取trace_id
	traceID := c.GetHeader("X-Trace-ID")
	if traceID == "" {
		traceID = trace.NewTraceID()
	}

	// 2. 注入到context
	ctx := trace.WithTraceID(c.Request.Context(), traceID)
	ctx = session.WithID(ctx, resolveSessionID(req.SessionID, c))
	ctx = agent.WithRequestTags(ctx, req.Tags, resolveLocale(req.Locale))

	log.WithFields(logrus.Fields{
		"trace_id": traceID,
		"endpoint": "/v1/tft/nlu/stream",
		"api_mode": "primary",
		"input":    req.Input,
	}).Info("请求开始")

	// 检查 ResponseWriter 是否支持流式推送
	if _, ok := c.Writer.(http.Flusher); !ok {
		log.Error("当前 ResponseWriter 不支持流式推送（不实现 http.Flusher）")
		c.JSON(http.StatusInternalServerError, NluAnalyzeResponse{
			Success: false, Error: "streaming not supported",
		})
		return
	}

	log.WithField("input", req.Input).Info("开始NLU流式分析")

	reqLog := log.WithFields(logrus.Fields{
		"trace_id": traceID,
		"endpoint": "/v1/tft/nlu/stream",
	})

	var srv *sse.Server
	srv = sse.NewServer(
		sse.WithBufferSize(100),
		sse.WithOnConnect(func(_ chan *sse.Event) {
			// 流式接口保留 c.Request.Context()：客户端断开时级联取消推理
			go h.runNluStream(ctx, req.Input, srv, traceID, reqLog)
		}),
	)

	srv.ServeHTTP(c.Writer, c.Request)
}

// ── SSE 终止 ─────────────────────────────────────────────────────────────────

// terminate 发布终止事件并主动结束这条流。
// sse.Server.ServeHTTP 只在客户端断开或收到 nil 时返回：一次性推理流发完
// done/error 后必须自己收尾，否则连接与 goroutine 会一直挂到客户端超时
// （浏览器收到 done 会主动断开，curl 等客户端则会挂死）。
// 先 Publish 再 Shutdown：缓冲中的终止事件会先于关闭产生的 nil 被接收。
func terminate(srv *sse.Server, event *sse.Event) {
	srv.Publish(event)
	srv.Shutdown()
}

// ── NLU流式推理 goroutine ────────────────────────────────────────────────────────

func (h *Handler) runNluStream(ctx context.Context, input string, srv *sse.Server, traceID string, reqLog *logrus.Entry) {
	log := reqLog.WithField("input", input)
	start := time.Now()
	tokenCount := 0
	totalChars := 0

	// 知识检索结果接收槽：data_lookup 节点写入，流结束时随 done 事件下发
	sink := agent.NewEnrichedSink()
	ctx = agent.WithEnrichedSink(ctx, sink)
	// comp_card 必须排在第一段文本之前：推送由独立 goroutine 完成，这里用一个
	// 完成信号约束顺序——首次输出文本、以及发出终止事件之前，都先等它给出结论。
	cardDone := make(chan struct{})
	go func() {
		defer close(cardDone)
		h.publishCompCard(ctx, sink, srv)
	}()
	cardReleased := false
	releaseCard := func() {
		if cardReleased {
			return
		}
		cardReleased = true
		sink.Close() // 从未检索到时解除它的等待（幂等）
		select {
		case <-cardDone:
		case <-time.After(time.Second): // 兜底，避免画布数据源异常卡住整条流
		}
	}
	defer releaseCard()

	sr, err := h.ag.NluAnalyzeStream(ctx, input)
	if err != nil {
		log.WithError(err).WithField("trace_id", traceID).Error("NLU流式推理启动失败")
		terminate(srv, buildEvent("error", StreamChunk{Type: "error", Error: err.Error()}, false))
		return
	}
	defer sr.Close()

	var buf strings.Builder // token 缓冲区
	var finalReply strings.Builder

	// flush 把缓冲区内容推送出去，然后清空
	flush := func() {
		releaseCard() // 文本之前先把阵容卡片发出去
		s := buf.String()
		if s == "" {
			return
		}
		srv.Publish(buildEvent("message", StreamChunk{Type: "token", Content: s}, false))
		buf.Reset()
	}

	for {
		output, err := sr.Recv()
		if err != nil {
			// 流结束前把缓冲区剩余内容推出去
			flush()
			if err == io.EOF {
				h.ag.RecordAdvice(ctx, input, finalReply.String(), "")
				log.WithFields(logrus.Fields{
					"trace_id":    traceID,
					"token_count": tokenCount,
					"total_chars": totalChars,
					"elapsed":     time.Since(start).String(),
					"success":     true,
				}).Info("请求结束")
				releaseCard()
				terminate(srv, buildEvent("done", StreamChunk{
					Type: "done",
					Meta: agent.BuildStreamMeta(sink.Get()),
				}, false))
			} else {
				log.WithError(err).WithFields(logrus.Fields{
					"trace_id":    traceID,
					"token_count": tokenCount,
					"total_chars": totalChars,
					"elapsed":     time.Since(start).String(),
				}).Error("NLU流式推理中断")
				terminate(srv, buildEvent("error", StreamChunk{Type: "error", Error: err.Error()}, false))
			}
			return
		}
		if output == nil || output.LLMAdvice == "" {
			continue
		}

		tokenCount++ // 每次收到LLM的chunk就算一个token
		totalChars += len(output.LLMAdvice)
		finalReply.WriteString(output.LLMAdvice)
		buf.WriteString(output.LLMAdvice)

		// 遇到标点或换行立即推送（自然断句，阅读体验好）
		// 或缓冲超过阈值也推送（防止长句一直不断句）
		last := output.LLMAdvice[len(output.LLMAdvice)-1]
		shouldFlush := buf.Len() >= flushThreshold || last == ':' || last == ' ' ||
			last == '.' || last == ',' || last == '!' || last == '?'

		if shouldFlush {
			flush()
		}
	}
}

// publishCompCard 知识检索一完成就把头号阵容作为 comp_card 事件推出去。
//
// 时序：data_lookup 节点先于 llm_refine，所以 comp_card 一定排在第一段
// 文本（message 事件）之前到达。知识检索没有命中阵容、或画布数据源不可用时
// 不发该事件，前端保持"等待阵容"的空态。只在请求上下文有效期间等待，
// 流结束后 sink.Close() 会解除阻塞，不留 goroutine。
func (h *Handler) publishCompCard(ctx context.Context, sink *agent.EnrichedSink, srv *sse.Server) {
	select {
	case <-sink.Ready():
	case <-ctx.Done():
		return
	}
	enriched := sink.Get()
	if enriched == nil || len(enriched.MatchedComps) == 0 || h.canvas == nil {
		return
	}
	clusterID := strings.TrimSpace(enriched.MatchedComps[0].ClusterID)
	if clusterID == "" {
		return
	}
	canvas, ok := h.canvas.CompCanvas(clusterID)
	if !ok || canvas == nil {
		return
	}
	srv.Publish(buildEvent("comp_card", StreamChunk{Type: "comp_card", Card: canvas}, false))
}

// ── GET /v1/tft/health ────────────────────────────────────────────────────────

func (h *Handler) Health(c *gin.Context) {
	// 数据是否加载成功：阵容数为 0 视为未就绪。
	compCount := 0
	if h.store != nil {
		compCount = len(h.store.AllComps())
	}
	status := "ok"
	code := http.StatusOK
	if compCount == 0 {
		status = "degraded"
		code = http.StatusServiceUnavailable
	}

	c.JSON(code, gin.H{
		"status":     status,
		"version":    Version,
		"git_commit": GitCommit,
		"build_time": BuildTime,
		"comp_count": compCount,
	})
}

// resolveSessionID picks the conversation ID from the request body, falling
// back to the X-Session-ID header. An empty result means "no conversation
// scope", which the feedback loop treats as stateless.
func resolveSessionID(bodyValue string, c *gin.Context) string {
	if id := strings.TrimSpace(bodyValue); id != "" {
		return id
	}
	return strings.TrimSpace(c.GetHeader("X-Session-ID"))
}

// deprecationMiddleware sets the Deprecation response header on legacy /analyze routes.
func (h *Handler) deprecationMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Deprecation", "true")
		c.Header("Sunset", "2026-12-31")
		c.Header("Link", `</v1/tft/nlu>; rel="successor-version"`)
		h.logger.WithField("path", c.Request.URL.Path).Warn("legacy /analyze endpoint called; migrate to /v1/tft/nlu")
		c.Next()
	}
}

// ── 流式推理 goroutine ────────────────────────────────────────────────────────

// flushThreshold 触发推送的条件：
// 缓冲累积超过此字数，或收到标点/换行时立即推送
const flushThreshold = 2 // 更小的缓冲，更快推出第一个可见 chunk

func (h *Handler) runStream(ctx context.Context, input string, plain bool, srv *sse.Server, traceID string, reqLog *logrus.Entry) {
	log := reqLog.WithField("input", input)
	start := time.Now()
	tokenCount := 0
	totalChars := 0

	sr, err := h.ag.AnalyzeStream(ctx, input)
	if err != nil {
		log.WithError(err).WithField("trace_id", traceID).Error("流式推理启动失败")
		terminate(srv, buildEvent("error", StreamChunk{Type: "error", Error: err.Error()}, plain))
		return
	}
	defer sr.Close()

	var buf strings.Builder // token 缓冲区

	// flush 把缓冲区内容推送出去，然后清空
	flush := func() {
		s := buf.String()
		if s == "" {
			return
		}
		srv.Publish(buildEvent("message", StreamChunk{Type: "token", Content: s}, plain))
		buf.Reset()
	}

	for {
		output, err := sr.Recv()
		if err != nil {
			// 流结束前把缓冲区剩余内容推出去
			flush()
			if err == io.EOF {
				log.WithFields(logrus.Fields{
					"trace_id":    traceID,
					"token_count": tokenCount,
					"total_chars": totalChars,
					"elapsed":     time.Since(start).String(),
					"success":     true,
				}).Info("请求结束")
				terminate(srv, buildEvent("done", StreamChunk{Type: "done"}, plain))
			} else {
				log.WithError(err).WithFields(logrus.Fields{
					"trace_id":    traceID,
					"token_count": tokenCount,
					"total_chars": totalChars,
					"elapsed":     time.Since(start).String(),
				}).Error("流式推理中断")
				terminate(srv, buildEvent("error", StreamChunk{Type: "error", Error: err.Error()}, plain))
			}
			return
		}
		if output == nil || output.LLMAdvice == "" {
			continue
		}

		tokenCount++ // 每次收到LLM的chunk就算一个token
		totalChars += len(output.LLMAdvice)
		buf.WriteString(output.LLMAdvice)

		// 遇到标点或换行立即推送（自然断句，阅读体验好）
		// 或缓冲超过阈值也推送（防止长句一直不断句）
		last := output.LLMAdvice[len(output.LLMAdvice)-1]
		shouldFlush := buf.Len() >= flushThreshold || last == ':' || last == ' ' ||
			last == '.' || last == ',' || last == '!' || last == '?'

		if shouldFlush {
			flush()
		}
	}
}

// ── SSE 事件构造 ──────────────────────────────────────────────────────────────

// buildEvent 构造 SSE 事件
// plain=false（默认）: data 字段是 JSON，前端用 JSON.parse(e.data).content 解析
// plain=true         : data 字段直接是纯文本，方便 curl / 终端测试
func buildEvent(eventType string, chunk StreamChunk, plain bool) *sse.Event {
	e := &sse.Event{Event: eventType}
	if plain {
		// 纯文本模式：done/error 事件输出对应提示，message 直接输出内容
		switch chunk.Type {
		case "token":
			e.Data = chunk.Content
		case "done":
			e.Data = ""
		case "error":
			e.Data = "[错误] " + chunk.Error
		}
	} else {
		_ = e.MarshalData(chunk)
	}
	return e
}
