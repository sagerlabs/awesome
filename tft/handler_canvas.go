package tft

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/sagerlabs/awesome/tft/knowledge/contracts"
)

// ════════════════════════════════════════════════════════════════════════════
// UI 画布端点（对应前端原型 tft_ai_web_ui.tsx 的模块化侧栏 + 阵容画布）
//
//   GET /v1/tft/modules          模块注册表：前端据此渲染侧栏，不把模块表写死
//   GET /v1/tft/comps            版本梯队（真实统计，按梯队/平均排名排序）
//   GET /v1/tft/comps/:cluster_id 单阵容画布（阶段 / 羁绊 / 弈子 / 出装）
//   GET /v1/tft/history          预留：对局复盘（501）
//   GET /v1/tft/odds             预留：D 牌概率器（501）
// ════════════════════════════════════════════════════════════════════════════

// moduleRegistry 模块表。ready 的模块有真实端点；planned 的只占位。
var moduleRegistry = []contracts.ModuleInfo{
	{
		Key:   "assistant",
		Name:  "AI 阵容助手",
		Title: "局内 AI 教练",
		Description: "描述阶段、血量、装备或备战席，生成当前版本的吃分阵容与过渡思路；" +
			"回答右侧的阵容画布同步展示弈子、出装与阶段。",
		Status:   contracts.ModuleReady,
		Endpoint: "/v1/tft/nlu/stream",
	},
	{
		Key:         "meta",
		Name:        "版本梯队",
		Title:       "版本梯队 · 全阵容强度榜",
		Description: "当前补丁全阵容的平均排名 / 前四率 / 吃鸡率，点击任意阵容载入右侧战术画布。",
		Features:    []string{"按梯队与平均排名排序", "样本不足的阵容单独标注", "一键载入阵容画布"},
		Status:      contracts.ModuleReady,
		Endpoint:    "/v1/tft/comps",
	},
	{
		Key:         "history",
		Name:        "对局复盘",
		Title:       "对局复盘与 AI 决策诊断",
		Description: "规划中：接入对局数据后，自动复盘每回合 D 牌时机、经济曲线偏差与关键战败的站位失误。",
		Features:    []string{"回合级经济偏差", "关键海克斯选择对比", "一键导入对局继续提问"},
		Status:      contracts.ModulePlanned,
		Endpoint:    "/v1/tft/history",
	},
	{
		Key:         "odds",
		Name:        "D牌概率器",
		Title:       "动态卡池余量 & D 牌概率计算器",
		Description: "规划中：结合当前人口、同行卡牌数量与备战席库存，计算追三的期望金币消耗。",
		Features:    []string{"各费用卡池概率曲线", "追三期望金币模拟", "梭哈风险评估"},
		Status:      contracts.ModulePlanned,
		Endpoint:    "/v1/tft/odds",
	},
}

func findModule(key string) (contracts.ModuleInfo, bool) {
	for _, m := range moduleRegistry {
		if m.Key == key {
			return m, true
		}
	}
	return contracts.ModuleInfo{}, false
}

// apiError 统一的结构化错误体。
type apiError struct {
	Code   string `json:"code"`
	Module string `json:"module,omitempty"`
	Error  string `json:"error"`
}

// ── GET /v1/tft/modules ──────────────────────────────────────────────────────

// Modules 返回模块注册表。
func (h *Handler) Modules(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"modules": moduleRegistry,
		// 画布数据源是否可用：不可用时 meta/assistant 的画布区域需降级展示
		"canvas_available": h.canvas != nil,
	})
}

// ── GET /v1/tft/comps ────────────────────────────────────────────────────────

// CompBoard 返回版本梯队。
func (h *Handler) CompBoard(c *gin.Context) {
	if h.canvas == nil {
		c.JSON(http.StatusServiceUnavailable, apiError{
			Code: "canvas_unavailable", Error: "knowledge store not loaded",
		})
		return
	}
	board := h.canvas.CompBoard()
	if board == nil {
		board = &contracts.CompBoard{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": board})
}

// ── GET /v1/tft/comps/:cluster_id ────────────────────────────────────────────

// CompCanvas 返回单个阵容的画布数据。
func (h *Handler) CompCanvas(c *gin.Context) {
	if h.canvas == nil {
		c.JSON(http.StatusServiceUnavailable, apiError{
			Code: "canvas_unavailable", Error: "knowledge store not loaded",
		})
		return
	}
	clusterID := c.Param("cluster_id")
	canvas, ok := h.canvas.CompCanvas(clusterID)
	if !ok {
		c.JSON(http.StatusNotFound, apiError{
			Code: "comp_not_found", Error: "no comp with cluster_id " + clusterID,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": canvas})
}

// ── 预留模块 ─────────────────────────────────────────────────────────────────

// reservedModule 返回一个固定 501 的处理器，并在响应体里说明模块状态，
// 让前端能区分"未实现"与"出错"。
func (h *Handler) reservedModule(key string) gin.HandlerFunc {
	return func(c *gin.Context) {
		module, ok := findModule(key)
		if !ok {
			c.JSON(http.StatusNotFound, apiError{Code: "module_not_found", Error: "unknown module " + key})
			return
		}
		c.JSON(http.StatusNotImplemented, gin.H{
			"success": false,
			"error": apiError{
				Code:   "not_implemented",
				Module: module.Key,
				Error:  "module " + module.Key + " is planned but not implemented yet",
			},
			"module": module,
		})
	}
}
