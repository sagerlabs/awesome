// TFT Copilot 前端逻辑 —— 模块工作台（导航栏 + 对话流 + 阵容画布）
// 经典 script 加载（非 module），兼容三种运行环境：
//   - 浏览器（Go 内嵌静态资源 / 直接打开）
//   - Electron 覆盖层（window.electronAPI）
//   - Wails 桌面窗（window.go.main.App）
//
// 页面状态（都落在 body 的 data-* 上，CSS 据此切换）：
//   data-layout  web | compact | pet（见 setLayout）
//   data-view    assistant | meta | history | odds（当前模块，见 setView）
// SSE 双事件流（POST /v1/tft/nlu/stream）：
//   event: comp_card  知识检索命中后立即到达，载荷是头号阵容的完整画布
//   event: message    随后的流式文本
//   event: done / error
//
//   data-pane    split | chat | canvas（窄屏下对话/画布二选一，见 setPane）
//
// 数据诚实边界：画布只渲染 /v1/tft/comps/:id 返回的真实字段。
//   站位 / 阵容码 / 变阵 / 运营文案 / 装备理由 在知识库里不存在，
//   后端以 data_notes 声明，前端据此隐藏或禁用对应功能，不渲染假数据。

'use strict'

// ── 运行环境检测 ──────────────────────────────────────────────────────────
const IS_WAILS = typeof window !== 'undefined' && !!window.go
if (IS_WAILS) document.body.classList.add('wails')

// ── 布局模式 ──────────────────────────────────────────────────────────────
const LAYOUTS = ['web', 'compact', 'pet']
let LAYOUT = 'web'

function setLayout(mode) {
    if (!LAYOUTS.includes(mode)) mode = 'web'
    LAYOUT = mode
    document.body.dataset.layout = mode
}
// 桌宠形态的外部挂接点（未来桌面壳调用）
window.TFTSetLayout = setLayout

function initLayout() {
    const param = new URLSearchParams(location.search).get('layout')
    if (param) { setLayout(param); return }
    // Wails / Electron 覆盖层默认紧凑小窗
    if (IS_WAILS || window.electronAPI) { setLayout('compact'); return }
    setLayout('web')
}
initLayout()

const isNarrow = () => window.innerWidth < 900

// ── 配置加载 ──────────────────────────────────────────────────────────────
// Electron：经 IPC 读写用户数据目录的 config.json
// 浏览器：localStorage 优先，其次 fetch ./config.json；
//         都没有时自动探测（当前页同源 → localhost:8080）
let API_BASE = 'http://localhost:8080'

const urlOf = (path) => `${API_BASE}${path}`
const nluStreamURL = () => urlOf('/v1/tft/nlu/stream')
const healthURL    = () => urlOf('/v1/tft/health')
const modulesURL   = () => urlOf('/v1/tft/modules')
const compsURL     = () => urlOf('/v1/tft/comps')
const compURL      = (id) => urlOf('/v1/tft/comps/' + encodeURIComponent(id))

function applyConfig(cfg) {
    if (cfg && cfg.api_base) API_BASE = String(cfg.api_base).replace(/\/+$/, '')
}

// 返回 true 表示读到了用户保存的配置（此时跳过自动探测）
async function loadConfig() {
    if (window.electronAPI) {
        const cfg = await window.electronAPI.getConfig()
        applyConfig(cfg)
        return !!(cfg && cfg.api_base)
    }
    const saved = localStorage.getItem('tft_api_base')
    if (saved) { applyConfig({ api_base: saved }); return true }
    try {
        const res = await fetch('./config.json')
        if (res.ok) {
            const cfg = await res.json()
            applyConfig(cfg)
            return !!(cfg && cfg.api_base)
        }
    } catch (e) {
        console.log('config.json 未找到，使用自动探测')
    }
    return false
}

// 自动探测后端：优先当前页同源（Go 内嵌部署），其次 localhost:8080（本地开发）。
// 503 也算命中：服务存在，只是数据未加载（degraded）。
async function detectBase() {
    const candidates = []
    if (/^https?:$/.test(location.protocol)) candidates.push(location.origin)
    if (!candidates.includes('http://localhost:8080')) candidates.push('http://localhost:8080')
    for (const base of candidates) {
        try {
            const res = await fetch(`${base}/v1/tft/health`, { signal: AbortSignal.timeout(3000) })
            if (res.ok || res.status === 503) { API_BASE = base; return }
        } catch (e) { /* 尝试下一个候选 */ }
    }
    if (candidates.length) API_BASE = candidates[0]
}

// ── 多会话存储 ────────────────────────────────────────────────────────────
// 每个会话一个独立 session_id（后端教练反馈闭环按 session 隔离）。
// 结构：{ id, title, sessionId, created, updated,
//         messages: [{role, content, ts, meta?: {comps, suggestions}}] }
const STORE_KEY = 'tft_conversations_v1'
const RAIL_KEY  = 'tft_rail_closed'

let conversations = []
let activeId = null

function uid() {
    if (window.crypto && crypto.randomUUID) return crypto.randomUUID()
    return 'id-' + Date.now() + '-' + Math.random().toString(36).slice(2, 10)
}

function loadConvs() {
    try {
        const raw = localStorage.getItem(STORE_KEY)
        if (raw) {
            const data = JSON.parse(raw)
            if (Array.isArray(data)) conversations = data
        }
    } catch (e) { conversations = [] }
    conversations.sort((a, b) => b.updated - a.updated)
}

function saveConvs() {
    try { localStorage.setItem(STORE_KEY, JSON.stringify(conversations)) } catch (e) { /* 存储满 */ }
}

function getConv(id) { return conversations.find((c) => c.id === id) }

function createConv() {
    const conv = {
        id: uid(),
        title: '新对局',
        sessionId: uid(),
        created: Date.now(),
        updated: Date.now(),
        messages: [],
    }
    conversations.unshift(conv)
    activeId = conv.id
    saveConvs()
    return conv
}

function ensureActiveConv() {
    return getConv(activeId) || createConv()
}

function pushMsg(role, content, extra) {
    const conv = ensureActiveConv()
    const m = { role, content, ts: Date.now() }
    if (extra && extra.meta) m.meta = extra.meta
    conv.messages.push(m)
    conv.updated = Date.now()
    // 首条用户消息自动生成标题
    if (role === 'user' && conv.title === '新对局') {
        conv.title = content.length > 18 ? content.slice(0, 18) + '…' : content
    }
    saveConvs()
    return conv
}

function deleteConv(id) {
    const idx = conversations.findIndex((c) => c.id === id)
    if (idx === -1) return
    conversations.splice(idx, 1)
    if (activeId === id) activeId = conversations.length ? conversations[0].id : null
    saveConvs()
}

// ── 图标（内联 SVG，描边跟随文字色；CSP 无 unsafe-inline 也可用） ──────────
const ICON = (d, extra = '') =>
    `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"${extra}>${d}</svg>`

const ICONS = {
    crown: ICON('<path d="M4 18h16l1-10-5 4-4-7-4 7-5-4z"/><path d="M5 21h14"/>', ' stroke-width="2"'),
    cube:  ICON('<path d="M12 3l8 4.5v9L12 21l-8-4.5v-9z"/><path d="M12 12l8-4.5M12 12v9M12 12L4 7.5"/>'),
    star:  ICON('<path d="M12 3.5l2.6 5.4 5.9.8-4.3 4.1 1 5.9L12 17l-5.2 2.7 1-5.9L3.5 9.7l5.9-.8z"/>'),
    link:  ICON('<path d="M9 4l4.5 2.6v5.2L9 14.4 4.5 11.8V6.6z"/><path d="M15 9.6l4.5 2.6v5.2L15 20l-4.5-2.6v-5.2z"/>'),
    bolt:  ICON('<path d="M13 3L5 14h6l-1 7 8-11h-6z"/>'),
    arrow: ICON('<path d="M5 12h14M13 6l6 6-6 6"/>'),
    x:     ICON('<path d="M6 6l12 12M18 6L6 18"/>', ' stroke-width="2"'),
    send:  ICON('<path d="M22 2L11 13"/><path d="M22 2l-7 20-4-9-9-4z"/>', ' stroke-width="2"'),
    stop:  '<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="7" y="7" width="10" height="10" rx="1.5" fill="currentColor"/></svg>',
    // 模块图标
    bot:    ICON('<rect x="5" y="8" width="14" height="11" rx="2"/><path d="M12 4v4M9 13h.01M15 13h.01"/>'),
    trend:  ICON('<path d="M4 17l5-5 4 3 7-8"/><path d="M15 7h5v5"/>'),
    clock:  ICON('<path d="M3.5 12a8.5 8.5 0 1 0 2.5-6L3.5 8.5"/><path d="M3.5 4v4.5H8"/><path d="M12 8v4.5l3 2"/>'),
    calc:   ICON('<rect x="5" y="3" width="14" height="18" rx="2"/><path d="M9 7h6M9 12h.01M12 12h.01M15 12h.01M9 16h.01M12 16h.01M15 16h.01"/>'),
    layers: ICON('<path d="M12 3l9 5-9 5-9-5z"/><path d="M3 13l9 5 9-5"/>'),
    spark:  ICON('<path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z"/>'),
    info:   ICON('<circle cx="12" cy="12" r="8.5"/><path d="M12 11v5M12 8h.01"/>'),
    copy:   ICON('<rect x="9" y="9" width="11" height="11" rx="1.5"/><path d="M5 15V5h10"/>'),
    download: ICON('<path d="M12 4v11M7 11l5 5 5-5M5 20h14"/>'),
    ask:    ICON('<path d="M20 11a8 8 0 0 1-11.6 7.2L4 20l1.8-4.4A8 8 0 1 1 20 11z"/>'),
    target: ICON('<circle cx="12" cy="12" r="7"/><path d="M12 3v3M12 18v3M3 12h3M18 12h3"/>'),
    refresh: ICON('<path d="M21 12a9 9 0 1 1-2.6-6.4"/><path d="M21 4v5h-5"/>'),
    check:  ICON('<path d="M5 12.5l4.5 4.5L19 7.5"/>', ' stroke-width="2.4"'),
    shield: ICON('<path d="M12 3l7 3v6c0 4.5-3 7.5-7 9-4-1.5-7-4.5-7-9V6z"/>'),
    swords: ICON('<path d="M14.5 17.5L3 6V3h3l11.5 11.5"/><path d="M13 19l6-6"/><path d="M16 16l4 4"/><path d="M19 21l2-2"/><path d="M9.5 17.5L21 6V3h-3L6.5 14.5"/><path d="M11 19l-6-6"/><path d="M8 16l-4 4"/><path d="M5 21l-2-2"/>'),
}

// ── 静态文案与数据 ────────────────────────────────────────────────────────
// 能力条目（对应 README 能力范围；点击填入输入框）
const CAP_CARDS = [
    { icon: ICONS.crown, name: '版本阵容', desc: '当前版本强势阵容与环境解读', q: '当前版本最强的三套阵容是什么？' },
    { icon: ICONS.cube,  name: '装备规划', desc: '有羊刀 / 珠光护手，能玩什么', q: '我有羊刀和珠光护手，可以玩什么？' },
    { icon: ICONS.star,  name: '英雄评估', desc: '几费卡谁能 C、打工强度', q: '四费卡谁能C？' },
    { icon: ICONS.link,  name: '羁绊搭配', desc: '海魔人、未来战士怎么搭', q: '海魔人能玩吗？' },
    { icon: ICONS.bolt,  name: '局内决策', desc: '告诉我局面，给你老玩家建议', q: '3-2，6级，40血，有剑魔羊刀，能不能冲海魔人？', coach: true },
]

// 局内高频快捷标签：点击后把说明文字作为提问发送，同时携带 tags。
// 后端按标签权重给候选阵容排序（contracts/tags.go），前端无需自己筛。
const QUICK_CHIPS = [
    { label: '连胜速8', tags: ['win_streak'], prompt: '目前5连胜经济很好，刚升7人口，怎么规划速8锁血？' },
    { label: '连败卖血', tags: ['lose_streak'], prompt: '3-2血量只剩52了，连败开局求推荐一套4-1能直接锁血的阵容' },
    { label: '前排太脆', tags: ['need_frontline'], prompt: '现在后排输出够但前排一碰就碎，怎么调整前排羁绊和站位？' },
    { label: '大剑/攻速多', tags: ['ad_surplus'], prompt: '3-2 羊刀大剑开局，备战席有2星小炮，走哪套路线？' },
    { label: '大棒/眼泪多', tags: ['ap_surplus'], prompt: '野怪爆了好多大棒和眼泪，法系装备溢出了玩什么？' },
]
const TAG_LABELS = {
    ap_heavy: '法系', ad_heavy: '物理', hybrid_items: '混出装', frontline_strong: '前排厚',
    frontline_weak: '前排薄', reroll: '追三', fast8: '速 8', fast9: '速 9',
}

// 局面快填（对应后端 NLU 的 game_stage / level / gold / hp 结构化解析）
const COACH_GROUPS = [
    { name: '阶段', tokens: ['2-1', '2-7', '3-2', '4-1', '4-7', '5-1'] },
    { name: '等级', tokens: ['5级', '6级', '7级', '8级', '9级'] },
    { name: '经济', tokens: ['10金', '20金', '30金', '40金', '50金'] },
    { name: '血量', tokens: ['80血', '60血', '40血', '20血', '个位数'] },
]

// 模块注册表拉不到时的静态兜底（正常情况下由 /v1/tft/modules 驱动）
const FALLBACK_MODULES = [
    { key: 'assistant', name: 'AI 阵容助手', title: '局内 AI 教练', status: 'ready' },
    { key: 'meta', name: '版本梯队', title: '版本梯队 · 全阵容强度榜', status: 'ready' },
    { key: 'history', name: '对局复盘', title: '对局复盘与 AI 决策诊断', status: 'planned', description: '规划中：接入对局数据后自动复盘。', features: [] },
    { key: 'odds', name: 'D牌概率器', title: '动态卡池余量 & D 牌概率计算器', status: 'planned', description: '规划中：结合人口与卡池计算追三期望。', features: [] },
]

const MODULE_ICONS = { assistant: ICONS.bot, meta: ICONS.trend, history: ICONS.clock, odds: ICONS.calc }

// ── DOM 引用 ──────────────────────────────────────────────────────────────
const $ = (id) => document.getElementById(id)
const appEl         = $('app')
const rail          = $('rail')
const railNav       = $('rail-nav')
const railToggle    = $('rail-toggle')
const sideMask      = $('side-mask')
const sideToggle    = $('side-toggle')
const topbarTitle   = $('topbar-title')
const topbarDot     = $('topbar-dot')
const paneSwitch    = $('pane-switch')
const minimizeBtn   = $('minimize-btn')
const historyBtn    = $('history-btn')
const historyPop    = $('history-pop')
const scrollEl      = $('scroll')
const welcomeEl     = $('welcome')
const capCardsEl    = $('cap-cards')
const welcomeMeta   = $('welcome-meta')
const messages      = $('messages')
const quickRow      = $('quick-row')
const input         = $('chat-input')
const sendBtn       = $('send-btn')
const composer      = $('composer')
const coachToggle   = $('coach-toggle')
const coachGroups   = $('coach-groups')
const newchatBtn    = $('newchat-btn')
const canvasSyncEl  = $('canvas-sync')
const canvasHead    = $('canvas-head')
const canvasBody    = $('canvas-body')
const canvasFoot    = $('canvas-foot')
const viewMeta      = $('view-meta')
const viewPlaceholder = $('view-placeholder')
const convListEl    = $('conv-list')
const settingsBtn   = $('settings-btn')
const settingsModal = $('settings-modal')
const settingsClose = $('settings-close')
const apiInput      = $('api-input')
const settingsSave  = $('settings-save')
const connText      = $('conn-text')
const connSub       = $('conn-sub')
const statusDot     = $('status-dot')
const healthStatus  = $('health-status')
const healthVersion = $('health-version')
const healthComps   = $('health-comps')
const toastEl       = $('toast')

// ── 通用工具 ──────────────────────────────────────────────────────────────
function escHtml(str) {
    return String(str).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

function el(tag, cls, text) {
    const node = document.createElement(tag)
    if (cls) node.className = cls
    if (text != null) node.textContent = text
    return node
}

function fmtTime(ts) {
    const d = ts ? new Date(ts) : new Date()
    return String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0')
}

const pct = (v) => (typeof v === 'number' ? (v * 100).toFixed(1) + '%' : '—')
const num = (v, d = 2) => (typeof v === 'number' ? v.toFixed(d) : '—')
const cnt = (v) => (typeof v === 'number' ? v.toLocaleString('en-US') : '—')
// 只放行 http(s) 外链（来源链接等），避免把非网络地址写进 href
const isHTTPUrl = (u) => { try { const x = new URL(String(u)); return x.protocol === 'http:' || x.protocol === 'https:' } catch { return false } }

let toastTimer = null
function toast(msg) {
    toastEl.innerHTML = `${ICONS.check}<span>${escHtml(msg)}</span>`
    toastEl.hidden = false
    if (toastTimer) clearTimeout(toastTimer)
    toastTimer = setTimeout(() => { toastEl.hidden = true }, 2400)
}

// ── 连接健康检查 ──────────────────────────────────────────────────────────
// 后端 GET /v1/tft/health 返回 {status, version, git_commit, build_time, comp_count}；
// 数据未加载时返回 503 + status=degraded。
let lastHealth = null

function setConn(state, data) {
    const dotCls = 'status-dot dot-' + (state === 'connecting' ? 'connecting' : state)
    statusDot.className = dotCls
    topbarDot.className = 'status-dot topbar-dot ' + dotCls.replace('status-dot ', '')

    let main = '连接中…', sub = ''
    switch (state) {
        case 'online':
            main = '已连接'
            sub = data && data.comp_count != null ? `${data.comp_count} 套阵容` : '运行中'
            break
        case 'local':
            main = '本地引擎'; sub = '桌面模式'
            break
        case 'degraded':
            main = '服务降级'; sub = '数据未加载'
            break
        case 'offline':
            main = '未连接'; sub = '点设置检查服务器'
            break
    }
    connText.textContent = main
    connSub.textContent = sub
    renderSettingsHealth()
    renderWelcomeMeta(state, data)
}

function renderWelcomeMeta(state, data) {
    if (!welcomeMeta) return
    if (state === 'online' && data) {
        const ver = [data.version, data.git_commit].filter(Boolean).join(' · ')
        welcomeMeta.textContent = `知识库已就绪：${data.comp_count} 套阵容${ver ? ' · ' + ver : ''}`
    } else if (state === 'local') {
        welcomeMeta.textContent = '本地引擎运行中'
    } else if (state === 'offline') {
        welcomeMeta.textContent = `未连接到后端（${API_BASE}），在导航栏底部的设置里检查服务器`
    } else {
        welcomeMeta.textContent = ''
    }
}

function renderSettingsHealth() {
    if (!healthStatus) return
    if (IS_WAILS) {
        healthStatus.textContent = '本地引擎'
        healthStatus.className = 'ok'
        healthVersion.textContent = '—'
        healthComps.textContent = '—'
        return
    }
    if (!lastHealth) {
        healthStatus.textContent = '未连接'
        healthStatus.className = 'bad'
        healthVersion.textContent = '—'
        healthComps.textContent = '—'
        return
    }
    const ok = lastHealth.status === 'ok'
    healthStatus.textContent = ok ? '正常' : '降级'
    healthStatus.className = ok ? 'ok' : 'warn'
    healthVersion.textContent = [lastHealth.version, lastHealth.git_commit].filter(Boolean).join(' · ') || '—'
    healthComps.textContent = lastHealth.comp_count != null ? String(lastHealth.comp_count) : '—'
}

async function checkHealth() {
    if (IS_WAILS) { setConn('local'); return }
    try {
        const res = await fetch(healthURL(), { signal: AbortSignal.timeout(5000) })
        let data = null
        try { data = await res.json() } catch (e) { /* 非 JSON 响应 */ }
        if (data && data.status === 'ok') {
            lastHealth = data
            setConn('online', data)
        } else if (data && data.status === 'degraded') {
            lastHealth = data
            setConn('degraded', data)
        } else {
            lastHealth = null
            setConn('offline')
        }
    } catch (e) {
        lastHealth = null
        setConn('offline')
    }
}

// ── 模块导航栏 ────────────────────────────────────────────────────────────
let MODULES = FALLBACK_MODULES
let canvasAvailable = true

async function loadModules() {
    if (IS_WAILS) { renderRailNav(); return }
    try {
        const res = await fetch(modulesURL(), { signal: AbortSignal.timeout(5000) })
        if (!res.ok) throw new Error('HTTP ' + res.status)
        const data = await res.json()
        if (data && Array.isArray(data.modules) && data.modules.length) {
            MODULES = data.modules
            canvasAvailable = data.canvas_available !== false
        }
    } catch (e) {
        // 老版本后端没有 /v1/tft/modules：退回静态表，画布端点各自降级
        canvasAvailable = false
    }
    renderRailNav()
}

function moduleOf(key) {
    return MODULES.find((m) => m.key === key) || null
}

function renderRailNav() {
    railNav.innerHTML = ''
    const ready = MODULES.filter((m) => m.status === 'ready')
    const planned = MODULES.filter((m) => m.status !== 'ready')

    const addItem = (mod) => {
        const item = document.createElement('button')
        item.type = 'button'
        const ready = mod.status === 'ready'
        item.className = 'rail-item' + (ready ? '' : ' planned')
        item.dataset.key = mod.key
        item.title = mod.title || mod.name
        const icon = MODULE_ICONS[mod.key] || ICONS.cube
        const badge = ready
            ? '<span class="rail-dot"></span>'
            : '<span class="rail-badge">Soon</span>'
        item.innerHTML = `${icon}<span class="rail-item-name">${escHtml(mod.name)}</span>${badge}`
        item.addEventListener('click', () => setView(mod.key))
        railNav.appendChild(item)
    }

    ready.forEach(addItem)
    if (planned.length) railNav.appendChild(el('div', 'rail-label', '未来扩展模块'))
    planned.forEach(addItem)
    markActiveRail()
}

function markActiveRail() {
    const view = document.body.dataset.view
    railNav.querySelectorAll('.rail-item').forEach((n) => {
        n.classList.toggle('active', n.dataset.key === view)
    })
}

// 切换模块视图
function setView(key) {
    const mod = moduleOf(key)
    if (!mod) return
    document.body.dataset.view = key
    topbarTitle.textContent = mod.title || mod.name
    markActiveRail()
    closeRailDrawer()

    if (key === 'meta') {
        renderMetaView()
    } else if (mod.status !== 'ready') {
        renderPlaceholder(mod)
    } else if (!IS_WAILS) {
        input.focus()
    }
}

// ── 导航栏折叠 / 抽屉 ─────────────────────────────────────────────────────
function initRailState() {
    try { appEl.classList.toggle('rail-closed', localStorage.getItem(RAIL_KEY) === '1') } catch (e) { /* ignore */ }
}

function closeRailDrawer() {
    appEl.classList.remove('rail-open')
}

railToggle.addEventListener('click', () => {
    if (isNarrow()) { closeRailDrawer(); return }
    const closed = appEl.classList.toggle('rail-closed')
    try { localStorage.setItem(RAIL_KEY, closed ? '1' : '0') } catch (e) { /* ignore */ }
})

sideToggle.addEventListener('click', () => appEl.classList.toggle('rail-open'))
sideMask.addEventListener('click', closeRailDrawer)

// ── 历史对话弹层 ──────────────────────────────────────────────────────────
function toggleHistoryPop(force) {
    const show = typeof force === 'boolean' ? force : historyPop.hidden
    historyPop.hidden = !show
    historyBtn.setAttribute('aria-expanded', String(show))
    if (show) renderConvList()
}
historyBtn.addEventListener('click', (e) => { e.stopPropagation(); toggleHistoryPop() })
document.addEventListener('click', (e) => {
    if (!historyPop.hidden && !historyPop.contains(e.target)) toggleHistoryPop(false)
})

function renderConvList() {
    convListEl.innerHTML = ''
    if (!conversations.length) {
        convListEl.appendChild(el('div', 'conv-empty', '暂无历史对局'))
        return
    }
    conversations
        .slice()
        .sort((a, b) => b.updated - a.updated)
        .forEach((conv) => {
            const item = document.createElement('button')
            item.type = 'button'
            item.className = 'conv-item' + (conv.id === activeId ? ' active' : '')
            item.dataset.id = conv.id
            item.innerHTML = `
                <span class="conv-title">${escHtml(conv.title)}</span>
                <span class="conv-del" data-del="${conv.id}" title="删除对话">${ICONS.x}</span>`
            convListEl.appendChild(item)
        })
}

convListEl.addEventListener('click', (e) => {
    const del = e.target.closest('[data-del]')
    if (del) {
        e.stopPropagation()
        if (isStreaming && del.dataset.del === activeId) stopStreaming()
        deleteConv(del.dataset.del)
        renderConvList()
        renderActiveConv()
        return
    }
    const item = e.target.closest('.conv-item')
    if (item && item.dataset.id !== activeId) {
        if (isStreaming) stopStreaming()
        activeId = item.dataset.id
        toggleHistoryPop(false)
        setView('assistant')
        renderConvList()
        renderActiveConv()
        if (!IS_WAILS) input.focus()
    }
})

// ── 当前会话渲染 ──────────────────────────────────────────────────────────
function renderActiveConv() {
    const conv = getConv(activeId)
    messages.innerHTML = ''
    stickBottom = true

    if (!conv || !conv.messages.length) {
        welcomeEl.classList.remove('hide')
        return
    }
    welcomeEl.classList.add('hide')
    conv.messages.forEach((m) => {
        if (m.role === 'ai') addMessageDOM('ai', m.content, { md: true, ts: m.ts, meta: m.meta })
        else addMessageDOM('user', m.content, { ts: m.ts })
    })
    scrollToBottom(true)
    restoreCanvasFromConv(conv)
}

// 回到历史对局时，把画布恢复到最近一条回答关联的阵容（没有则保持空白）
function restoreCanvasFromConv(conv) {
    for (let i = conv.messages.length - 1; i >= 0; i--) {
        const m = conv.messages[i]
        const comps = m.role === 'ai' && m.meta && Array.isArray(m.meta.comps) ? m.meta.comps : null
        const first = comps && comps.find((c) => c && c.cluster_id)
        if (first) {
            canvasSyncEl.classList.add('has')
            canvasSyncEl.textContent = `画布已同步：${comps.map((c) => c.name).filter(Boolean).join(' / ')}`
            loadCanvas(first.cluster_id)
            return
        }
    }
    // 这局对话没有关联过阵容：清掉上一局留下的画布
    if (currentCanvas) {
        currentCanvas = null
        canvasReqSeq++
        canvasSyncEl.classList.remove('has')
        canvasSyncEl.textContent = ''
        renderCanvasEmpty()
    }
}

function newChat() {
    if (isStreaming) stopStreaming()
    createConv()
    renderConvList()
    renderActiveConv()
    input.value = ''
    autoResize()
    setView('assistant')
    if (isNarrow()) setPane('chat')
    if (!IS_WAILS) input.focus()
    toast('已开启新对局，之前的对话保留在历史记录里')
}

newchatBtn.addEventListener('click', newChat)

// ── 欢迎页能力卡 / 快捷标签 / 局面快填 ────────────────────────────────────
function buildCapCards() {
    capCardsEl.innerHTML = ''
    CAP_CARDS.forEach((c) => {
        const card = document.createElement('button')
        card.type = 'button'
        card.className = 'cap-card'
        card.innerHTML = `
            <span class="cap-icon">${c.icon}</span>
            <span class="cap-text">
                <span class="cap-name">${c.name}</span>
                <span class="cap-desc">${c.desc}</span>
            </span>
            <span class="cap-arrow">${ICONS.arrow}</span>`
        card.addEventListener('click', () => {
            fillInput(c.q)
            if (c.coach && !composer.classList.contains('coach-open')) toggleCoach()
        })
        capCardsEl.appendChild(card)
    })
}

function buildQuickRow() {
    quickRow.innerHTML = ''
    quickRow.appendChild(el('span', 'quick-label', '快捷标签:'))
    QUICK_CHIPS.forEach((c) => {
        const chip = el('button', 'quick-chip', c.label)
        chip.type = 'button'
        chip.title = c.prompt
        chip.addEventListener('click', () => sendMessage({ text: c.prompt, tags: c.tags }))
        quickRow.appendChild(chip)
    })
}

function buildCoach() {
    COACH_GROUPS.forEach((g) => {
        const group = document.createElement('div')
        group.className = 'coach-group'

        const label = document.createElement('span')
        label.className = 'coach-label'
        label.textContent = g.name

        const chips = document.createElement('div')
        chips.className = 'coach-chips'
        g.tokens.forEach((tok) => {
            const c = document.createElement('button')
            c.type = 'button'
            c.className = 'coach-chip'
            c.textContent = tok
            c.dataset.tok = tok
            chips.appendChild(c)
        })

        group.append(label, chips)
        coachGroups.appendChild(group)
    })
}

function toggleCoach() {
    const open = composer.classList.toggle('coach-open')
    coachToggle.classList.toggle('active', open)
    coachToggle.setAttribute('aria-expanded', String(open))
}

coachToggle.addEventListener('click', toggleCoach)

coachGroups.addEventListener('click', (e) => {
    const chip = e.target.closest('.coach-chip')
    if (chip) insertSituation(chip.dataset.tok)
})

// 以"，"连接局面片段，拼出 "3-2，6级，40血，" 这样的输入
function insertSituation(tok) {
    const cur = input.value
    const sep = cur && !/[，,？?\s]$/.test(cur) ? '，' : ''
    input.value = cur + sep + tok + '，'
    input.focus()
    autoResize()
}

function fillInput(text) {
    input.value = text
    input.focus()
    autoResize()
}

// ── 消息渲染 ──────────────────────────────────────────────────────────────
let stickBottom = true   // 用户上翻浏览历史时，不再强制滚动到底部

scrollEl.addEventListener('scroll', () => {
    stickBottom = scrollEl.scrollHeight - scrollEl.scrollTop - scrollEl.clientHeight < 80
}, { passive: true })

function scrollToBottom(force) {
    if (force || stickBottom) scrollEl.scrollTop = scrollEl.scrollHeight
}

// Markdown 渲染（marked 由 index.html 头部加载，本地 vendor 优先，
// 失败时降级为纯文本实现；输出统一过 TFTSanitize 白名单清洗）
// FIX-04：XSS 防线——所有 innerHTML 赋值前必须经过本函数。
function renderMd(text) {
    const cleaned = String(text)
        .replace(/\n{3,}/g, '\n\n')
        .replace(/^\s+|\s+$/g, '')
    let html
    if (typeof marked !== 'undefined' && marked && typeof marked.parse === 'function') {
        html = marked.parse(cleaned)
    } else if (typeof window._markedFallback === 'function') {
        html = window._markedFallback(cleaned)
    } else {
        // 兜底：全链路都缺失时退化为纯转义，绝不让未清洗 HTML 直达 innerHTML
        html = escHtml(cleaned).replace(/\n/g, '<br>')
    }
    if (typeof window.TFTSanitize === 'function') {
        return window.TFTSanitize(html)
    }
    // 清洗器异常缺失（理论上不会发生：本地 vendor 随二进制 embed）
    // 退化为转义文本，宁可丢格式也不注入
    return escHtml(html)
}

// 回答附带的关联阵容 + 追问建议（流式 done.meta）。纯 DOM 构建。
// 关联阵容渲染成气泡内的"右侧画布已同步"行（原型样式），追问建议渲染成气泡下的胶囊。
function appendExtras(bodyEl, meta) {
    if (!meta) return
    const comps = (Array.isArray(meta.comps) ? meta.comps : []).filter((c) => c && c.cluster_id)
    const suggs = Array.isArray(meta.suggestions) ? meta.suggestions : []
    if (!comps.length && !suggs.length) return

    const bubble = bodyEl.querySelector('.msg-bubble')
    if (comps.length && bubble) {
        const rows = el('div', 'sync-rows')
        comps.forEach((c, i) => {
            const row = el('button', 'sync-row')
            row.type = 'button'
            row.dataset.comp = c.cluster_id
            row.title = '在阵容画布中查看'
            const prefix = i === 0 ? '右侧画布已同步：' : '备选阵容：'
            row.innerHTML = `<span class="sync-name">${ICONS.layers}<span>${prefix}${escHtml(c.name || c.cluster_id)}</span></span>` +
                (c.tier ? `<span class="sync-tier">${escHtml(c.tier)}</span>` : '') +
                `<span class="sync-go">查看 →</span>`
            rows.appendChild(row)
        })
        bubble.appendChild(rows)
    }

    if (suggs.length) {
        const wrap = el('div', 'msg-extras')
        suggs.forEach((s) => {
            const chip = el('button', 'sugg-chip', s)
            chip.type = 'button'
            chip.dataset.sugg = s
            wrap.appendChild(chip)
        })
        const metaEl = bodyEl.querySelector('.msg-meta')
        if (metaEl) bodyEl.insertBefore(wrap, metaEl)
        else bodyEl.appendChild(wrap)
    }
}

// 纯 DOM 消息（不写存储）；返回气泡元素
function addMessageDOM(role, text, opts = {}) {
    const div = document.createElement('div')
    div.className = `msg ${role}`
    const isAI = role === 'ai'
    // 姓名行：AI = 紫色小图标 + Tactician AI；用户 = 你 · 局内指令
    const who = isAI
        ? `<span class="msg-ico">${ICONS.bot}</span><span class="msg-who">Tactician AI</span>`
        : '<span class="msg-who">你 · 局内指令</span>'
    const copyBtn = isAI ? '<button class="copy-btn" title="复制回答">复制</button>' : ''
    div.innerHTML = `
        <div class="msg-head">${who}<span class="msg-time">${fmtTime(opts.ts)}</span></div>
        <div class="msg-body">
            <div class="msg-bubble"></div>
            <div class="msg-meta">${copyBtn}</div>
        </div>`

    const bubbleEl = div.querySelector('.msg-bubble')
    if (opts.md) {
        bubbleEl.classList.add('md')
        bubbleEl.innerHTML = renderMd(text)
    } else {
        bubbleEl.textContent = text
    }
    if (opts.meta) appendExtras(div.querySelector('.msg-body'), opts.meta)

    messages.appendChild(div)
    scrollToBottom(role === 'user')
    return bubbleEl
}

// 复制 / 重试 / 关联阵容 / 追问（事件委托）
messages.addEventListener('click', (e) => {
    const row = e.target.closest('.sync-row')
    if (row) { openComp(row.dataset.comp); return }
    const sugg = e.target.closest('.sugg-chip')
    if (sugg && !isStreaming) { sendMessage(sugg.dataset.sugg); return }
    if (e.target.classList.contains('copy-btn')) {
        const body = e.target.closest('.msg-body')
        copyText(body.querySelector('.msg-bubble').innerText, e.target)
    } else if (e.target.classList.contains('retry-btn')) {
        const q = e.target.dataset.q
        if (q && !isStreaming) sendMessage(q)
    }
})

function copyText(text, btn) {
    const target = btn.querySelector('span') || btn
    const orig = target.textContent
    const done = () => { target.textContent = '已复制'; setTimeout(() => { target.textContent = orig }, 1200) }
    if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(done).catch(() => {})
    } else {
        const ta = document.createElement('textarea')
        ta.value = text
        ta.style.position = 'fixed'
        ta.style.opacity = '0'
        document.body.appendChild(ta)
        ta.select()
        try { document.execCommand('copy'); done() } catch (e) { /* 忽略 */ }
        ta.remove()
    }
}

// 流式思考提示（原型：紫描边气泡 + 转圈图标 + 一句话状态）
function showTyping() {
    const div = document.createElement('div')
    div.className = 'msg ai'
    div.id = 'typing'
    div.innerHTML = `
        <div class="msg-body">
            <div class="msg-bubble typing-bubble">${ICONS.refresh}<span>正在推演当前版本最优阵容与过渡路线...</span></div>
        </div>`
    messages.appendChild(div)
    scrollToBottom(true)
    return div
}

function hideTyping() {
    const typ = $('typing')
    if (typ) typ.remove()
}

// ── SSE 行解析 ────────────────────────────────────────────────────────────
// 一条事件 = 可选的 "event: <name>" 行 + 若干 "data:" 行。
// 只把 JSON.parse 包进 try/catch：解析失败跳过该行；
// 解析成功后的业务错误（type=error）必须抛给上层展示，不能被吞掉。
function parseSSELine(line, pendingEvent) {
    if (line.startsWith('event:')) return { event: line.slice(6).trim(), data: null }
    if (!line.startsWith('data:')) return null
    const raw = line.slice(5).trim()
    if (!raw) return null
    try {
        return { event: pendingEvent, data: JSON.parse(raw) }
    } catch (e) {
        return null // 非 JSON 行（注释/心跳），跳过
    }
}

// 接收 comp_card：知识检索已命中，直接用载荷渲染画布（不必等回答结束再请求）
function handleCompCard(card) {
    if (!card || !card.cluster_id) return
    currentCanvas = card
    canvasReqSeq++ // 作废还在路上的 /comps/:id 请求
    const stages = card.stages || []
    activeStageKey = stages.length ? stages[stages.length - 1].key : 'late'
    selectedUnitName = null
    antiAssassinOn = false
    renderCanvas()
    canvasSyncEl.classList.add('has')
    canvasSyncEl.textContent = `画布已同步：${card.name || card.cluster_id}`
}

// ── 发送 / 停止 ───────────────────────────────────────────────────────────
let isStreaming = false
let abortCtl    = null
let lastQuery   = ''
let lastQueryTags = []

function setStreamingUI(streaming) {
    isStreaming = streaming
    if (IS_WAILS) {
        // Wails 一次性返回，无法中止，流式期间禁用发送按钮
        sendBtn.disabled = streaming
        return
    }
    sendBtn.classList.toggle('stop', streaming)
    const label = streaming ? '停止' : '生成'
    sendBtn.innerHTML = `<span class="send-label">${label}</span>${streaming ? ICONS.stop : ICONS.send}`
    sendBtn.title = streaming ? '停止生成' : '生成'
    sendBtn.setAttribute('aria-label', streaming ? '停止生成' : '生成')
}

function stopStreaming() {
    if (abortCtl) abortCtl.abort()
}

// rawText 可以是字符串，或 { text, tags }（快捷标签 Chip 走后者）
async function sendMessage(rawText) {
    const isTagged = rawText && typeof rawText === 'object'
    const text = String(isTagged ? rawText.text : (typeof rawText === 'string' ? rawText : input.value)).trim()
    if (!text || isStreaming) return
    lastQuery = text
    lastQueryTags = isTagged && Array.isArray(rawText.tags) ? rawText.tags : []

    const conv = ensureActiveConv()
    welcomeEl.classList.add('hide')
    if (document.body.dataset.view !== 'assistant') setView('assistant')
    if (isNarrow()) setPane('chat')

    // 用户消息：DOM + 存储
    addMessageDOM('user', text)
    pushMsg('user', text)
    renderConvList()

    input.value = ''
    autoResize()
    if (!IS_WAILS) input.focus()

    setStreamingUI(true)
    const typingEl = showTyping()

    let aiBubble = null
    let fullText = ''
    let streamMeta = null

    try {
        if (IS_WAILS) {
            // ── Wails 模式：Go binding 一次性返回 ──────────────────────
            typingEl.remove()
            aiBubble = addMessageDOM('ai', '')

            const result = await window.go.main.App.Analyze(text)
            fullText = result
            aiBubble.classList.add('md')
            aiBubble.innerHTML = renderMd(fullText.replace(/\n\s*\n/g, '\n\n'))
            scrollToBottom(true)
        } else {
            // ── HTTP SSE 模式：流式逐 chunk 显示 ────────────────────────
            abortCtl = new AbortController()
            const signals = [abortCtl.signal]
            if (typeof AbortSignal.timeout === 'function') signals.push(AbortSignal.timeout(90000))
            const signal = (typeof AbortSignal.any === 'function')
                ? AbortSignal.any(signals)
                : abortCtl.signal

            const response = await fetch(nluStreamURL(), {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ input: text, session_id: conv.sessionId, tags: lastQueryTags, locale: 'zh_cn' }),
                signal,
            })

            if (!response.ok) throw new Error(`HTTP ${response.status}`)

            const reader  = response.body.getReader()
            const decoder = new TextDecoder()
            let   buffer  = ''
            let streamDone = false
            let   pendingEvent = 'message'

            while (!streamDone) {
                const { done, value } = await reader.read()
                if (done) break

                buffer += decoder.decode(value, { stream: true })
                const lines = buffer.split('\n')
                buffer = lines.pop()

                for (const line of lines) {
                    const parsed = parseSSELine(line, pendingEvent)
                    if (!parsed) continue
                    if (parsed.data === null) { pendingEvent = parsed.event || 'message'; continue }
                    const chunk = parsed.data
                    if (parsed.event === 'comp_card') { handleCompCard(chunk.card); continue }

                    if (chunk.type === 'token' && chunk.content) {
                        if (!aiBubble) {
                            typingEl.remove()
                            aiBubble = addMessageDOM('ai', '')
                            aiBubble.classList.add('streaming')
                        }
                        fullText += chunk.content
                        aiBubble.textContent = fullText
                        scrollToBottom()
                    } else if (chunk.type === 'done') {
                        streamMeta = chunk.meta || null
                        streamDone = true
                        break
                    } else if (chunk.type === 'error') {
                        throw new Error(chunk.error || '推理出错')
                    }
                }
            }

            if (aiBubble && fullText) {
                aiBubble.classList.remove('streaming')
                aiBubble.classList.add('md')
                aiBubble.innerHTML = renderMd(fullText)
                scrollToBottom()
            }
        }

        if (aiBubble && fullText) {
            pushMsg('ai', fullText, { meta: streamMeta })
            appendExtras(aiBubble.closest('.msg-body'), streamMeta)
            if (streamMeta && Array.isArray(streamMeta.comps) && streamMeta.comps.length) {
                applyStreamComps(streamMeta.comps)
            }
        } else if (!aiBubble) {
            hideTyping()
            const fallback = '暂时没有找到合适的推荐，请尝试提供更多英雄或装备信息。'
            addMessageDOM('ai', fallback)
            pushMsg('ai', fallback)
        }
        renderConvList()
    } catch (err) {
        hideTyping()
        if (aiBubble && fullText) {
            // 已输出部分内容：保留并标注中断
            aiBubble.classList.remove('streaming')
            aiBubble.classList.add('md')
            aiBubble.innerHTML = renderMd(fullText + '\n\n*(连接中断)*')
            pushMsg('ai', fullText + '\n\n*(连接中断)*')
        } else if (err.name === 'AbortError') {
            addMessageDOM('ai', '已停止生成。')
            pushMsg('ai', '已停止生成。')
        } else {
            showErrorBubble(err)
            pushMsg('ai', `**连接失败**：${err.message}`)
        }
        renderConvList()
    } finally {
        setStreamingUI(false)
        abortCtl = null
        // 一次请求后刷新一次健康状态（失败时及时变红）
        checkHealth()
    }
}

// 错误气泡：Markdown 说明 + 重试按钮
function showErrorBubble(err) {
    const msg = err.name === 'TimeoutError' ? '请求超时（90s）' : err.message
    const bubbleEl = addMessageDOM('ai',
        `**连接失败**：${escHtml(msg)}\n\n请检查服务器是否启动：\`${API_BASE}\``,
        { md: true })
    const body = bubbleEl.closest('.msg-body')
    const btn = document.createElement('button')
    btn.className = 'retry-btn'
    btn.textContent = '↻ 重试'
    btn.dataset.q = lastQuery
    body.querySelector('.msg-meta').appendChild(btn)
}

sendBtn.addEventListener('click', () => {
    if (isStreaming) { stopStreaming(); return }
    sendMessage()
})

// ── 面板切换（窄屏：对话 / 画布 二选一） ─────────────────────────────────
function setPane(pane) {
    document.body.dataset.pane = pane
    paneSwitch.querySelectorAll('[data-pane]').forEach((b) => {
        b.setAttribute('aria-selected', String(b.dataset.pane === pane))
    })
}
paneSwitch.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-pane]')
    if (btn) setPane(btn.dataset.pane)
})

// ── 版本梯队（真实统计） ──────────────────────────────────────────────────
let boardCache = null
let boardLoadedAt = 0
let metaTier = 'ALL'

async function fetchBoard() {
    // 60s 内复用缓存：切模块来回点时不重复请求
    if (boardCache && Date.now() - boardLoadedAt < 60000) return boardCache
    const res = await fetch(compsURL(), { signal: AbortSignal.timeout(8000) })
    const json = await res.json().catch(() => null)
    if (!res.ok || !json || !json.data) {
        const code = json && json.error && json.error.code
        const err = new Error(code || ('HTTP ' + res.status))
        err.code = code
        throw err
    }
    boardCache = json.data
    boardLoadedAt = Date.now()
    return boardCache
}

async function renderMetaView() {
    const mod = moduleOf('meta')
    viewMeta.innerHTML = ''
    const page = el('div', 'module-page')
    page.appendChild(el('div', 'board-empty', '正在加载版本梯队…'))
    viewMeta.appendChild(page)
    try {
        const board = await fetchBoard()
        buildMetaPage(page, board, mod)
    } catch (err) {
        page.innerHTML = ''
        const box = el('div', 'board-empty')
        box.appendChild(el('div', '', err.code === 'canvas_unavailable'
            ? '知识库尚未加载完成，版本梯队暂不可用。'
            : `版本梯队加载失败：${err.message}`))
        const retry = el('button', 'cv-btn primary', '重试')
        retry.type = 'button'
        retry.addEventListener('click', () => { boardCache = null; renderMetaView() })
        box.appendChild(retry)
        page.appendChild(box)
    }
}

function buildMetaPage(page, board, mod) {
    page.innerHTML = ''
    const comps = Array.isArray(board.comps) ? board.comps : []
    const md = board.metadata || {}
    const head = el('div', 'mp-head')
    head.appendChild(el('div', 'mp-title', mod ? (mod.title || mod.name) : '版本梯队'))
    if (mod && mod.description) head.appendChild(el('p', 'mp-desc', mod.description))
    const metaBits = []
    if (md.game_patch) metaBits.push('补丁 ' + md.game_patch)
    if (board.tft_set || md.version) metaBits.push(board.tft_set || md.version)
    if (md.region) metaBits.push('地区 ' + md.region)
    if (board.sample_floor) metaBits.push(`样本 < ${board.sample_floor} 标注为样本不足`)
    const authorComps = comps.filter((c) => c.stats && c.stats.sample_count === 0).length
    metaBits.push(`共 ${comps.length} 套阵容`)
    if (authorComps) metaBits.push(`其中 ${authorComps} 套为国服官网作者推荐（无胜率统计）`)
    if (md.updated_at) metaBits.push('更新于 ' + md.updated_at)
    head.appendChild(el('div', 'mp-meta', metaBits.join(' · ')))
    page.appendChild(head)

    // 梯队筛选
    const tiers = ['ALL'].concat([...new Set(comps.map((c) => (c.tier || '').toUpperCase()).filter(Boolean))].sort())
    if (!tiers.includes(metaTier)) metaTier = 'ALL'
    const toolbar = el('div', 'mp-toolbar')
    tiers.forEach((t) => {
        const chip = el('button', 'filter-chip', t === 'ALL' ? '全部' : t + ' 级')
        chip.type = 'button'
        chip.dataset.tier = t
        chip.setAttribute('aria-pressed', String(t === metaTier))
        toolbar.appendChild(chip)
    })
    toolbar.addEventListener('click', (e) => {
        const chip = e.target.closest('[data-tier]')
        if (!chip) return
        metaTier = chip.dataset.tier
        toolbar.querySelectorAll('[data-tier]').forEach((c) => c.setAttribute('aria-pressed', String(c === chip)))
        paintRows()
    })
    page.appendChild(toolbar)

    const table = document.createElement('table')
    table.className = 'board-table'
    table.innerHTML = `
        <thead><tr>
            <th>阵容</th><th>节奏</th>
            <th class="num">平均排名</th><th class="num">前四率</th><th class="num">吃鸡率</th>
            <th class="num">样本</th>
        </tr></thead>
        <tbody></tbody>`
    const tbody = table.querySelector('tbody')
    page.appendChild(table)

    const paintRows = () => {
        tbody.innerHTML = ''
        const list = comps.filter((c) => metaTier === 'ALL' || (c.tier || '').toUpperCase() === metaTier)
        if (!list.length) {
            const tr = document.createElement('tr')
            const td = el('td', 'board-empty', '该梯队暂无阵容')
            td.colSpan = 6
            tr.appendChild(td)
            tbody.appendChild(tr)
            return
        }
        list.forEach((c) => {
            const st = c.stats || {}
            const low = board.sample_floor && st.sample_count < board.sample_floor
            const tr = document.createElement('tr')
            tr.dataset.comp = c.cluster_id
            if (currentCanvas && currentCanvas.cluster_id === c.cluster_id) tr.classList.add('current')
            tr.title = '点击载入阵容画布'

            const tdName = document.createElement('td')
            tdName.appendChild(el('span', 'bt-name', c.name || c.cluster_id))
            const badge = el('span', 'tier-badge', (c.tier || '—').toUpperCase())
            badge.dataset.tier = (c.tier || '').toUpperCase()
            badge.style.marginLeft = '6px'
            tdName.appendChild(badge)
            if (low && !(st.sample_count === 0)) tdName.appendChild(el('span', 'bt-low', '样本不足'))
            // 作者推荐阵容：来源不提供胜率统计，用署名代替"样本不足"，统计列显示"—"
            if (st.sample_count === 0 && c.author) tdName.appendChild(el('span', 'bt-author', c.author + ' 推荐'))
            if (st.sample_count === 0 && c.difficulty_label) tdName.appendChild(el('span', 'bt-diff', c.difficulty_label))
            const sub = [c.carries && c.carries.length ? '核心：' + c.carries.join(' / ') : '',
                         c.traits && c.traits.length ? c.traits.join(' · ') : ''].filter(Boolean).join('　')
            if (sub) tdName.appendChild(el('span', 'bt-sub', sub))
            tr.appendChild(tdName)

            const noStats = st.sample_count === 0
            tr.appendChild(el('td', '', c.level_display || c.level || '—'))
            tr.appendChild(el('td', 'num', noStats ? '—' : num(st.avg_placement)))
            tr.appendChild(el('td', 'num', noStats ? '—' : pct(st.top4_rate)))
            tr.appendChild(el('td', 'num', noStats ? '—' : pct(st.win_rate)))
            tr.appendChild(el('td', 'num', noStats ? '—' : cnt(st.sample_count)))
            tbody.appendChild(tr)
        })
    }
    paintRows()

    tbody.addEventListener('click', (e) => {
        const tr = e.target.closest('tr[data-comp]')
        if (tr) openComp(tr.dataset.comp)
    })
}

// 打开某阵容：载入画布 + 回到助手模块（窄屏切到画布面板）
function openComp(clusterId) {
    if (!clusterId) return
    setView('assistant')
    setPane(isNarrow() ? 'canvas' : document.body.dataset.pane || 'split')
    loadCanvas(clusterId)
}

// 流式回答附带的关联阵容：画布同步到第一套，并给出提示
function applyStreamComps(comps) {
    const first = comps.find((c) => c && c.cluster_id)
    if (!first) return
    canvasSyncEl.classList.add('has')
    canvasSyncEl.textContent = `画布已同步：${comps.map((c) => c.name).filter(Boolean).join(' / ')}`
    loadCanvas(first.cluster_id)
}

// ── 阵容画布 ──────────────────────────────────────────────────────────────
let currentCanvas = null
let activeStageKey = 'late'
let selectedUnitName = null
let canvasReqSeq = 0

function renderCanvasEmpty(msg) {
    canvasHead.innerHTML = ''
    canvasFoot.innerHTML = ''
    canvasBody.innerHTML = ''
    const box = el('div', 'cv-empty')
    box.innerHTML = `<div class="cv-empty-icon">${ICONS.layers}</div>`
    box.appendChild(el('p', '', msg || '描述你现在的阶段、装备和备战席，回答命中的阵容会同步到这里；也可以从「版本梯队」直接挑一套查看。'))
    const btn = el('button', 'ghost-btn', '浏览版本梯队')
    btn.type = 'button'
    btn.addEventListener('click', () => setView('meta'))
    box.appendChild(btn)
    canvasBody.appendChild(box)
}

async function loadCanvas(clusterId) {
    // 页面初始化时就会恢复历史对局的画布，此时 API_BASE 可能还没探测完：
    // 等配置就绪再发请求，否则会打到默认地址上失败。
    await configReady
    if (IS_WAILS) { renderCanvasEmpty('桌面本地引擎暂不提供阵容画布。'); return }
    if (!canvasAvailable) { renderCanvasEmpty('当前后端未提供阵容画布接口（需升级到带 /v1/tft/comps 的版本）。'); return }

    const seq = ++canvasReqSeq
    canvasHead.innerHTML = ''
    canvasFoot.innerHTML = ''
    canvasBody.innerHTML = ''
    canvasBody.appendChild(el('div', 'cv-empty', '正在载入阵容…'))

    try {
        const res = await fetch(compURL(clusterId), { signal: AbortSignal.timeout(8000) })
        const json = await res.json().catch(() => null)
        if (!res.ok || !json || !json.data) {
            throw new Error((json && json.error && json.error.code) || ('HTTP ' + res.status))
        }
        if (seq !== canvasReqSeq) return   // 已被更新的请求覆盖
        currentCanvas = json.data
        const stages = currentCanvas.stages || []
        activeStageKey = stages.length ? stages[stages.length - 1].key : 'late'
        selectedUnitName = null
        renderCanvas()
    } catch (err) {
        if (seq !== canvasReqSeq) return
        currentCanvas = null
        renderCanvasEmpty(err.message === 'comp_not_found'
            ? '没有找到这套阵容，数据可能已经更新。'
            : `阵容载入失败：${err.message}`)
    }
}

function findStage() {
    if (!currentCanvas) return null
    const stages = currentCanvas.stages || []
    return stages.find((s) => s.key === activeStageKey) || stages[stages.length - 1] || null
}

function hasNote(note) {
    return !!(currentCanvas && Array.isArray(currentCanvas.data_notes) && currentCanvas.data_notes.includes(note))
}

function stageUnits(stage) {
    return (stage && Array.isArray(stage.units) ? stage.units : []).filter((u) => u && u.name)
}

function renderCanvas() {
    if (!currentCanvas) { renderCanvasEmpty(); return }
    renderCanvasHead()
    renderCanvasBody()
    renderCanvasFoot()
}

function renderCanvasHead() {
    const c = currentCanvas
    canvasHead.innerHTML = ''
    const left = el('div')
    const title = el('div', 'cv-title')
    title.appendChild(el('span', 'cv-name', c.name || c.cluster_id))
    const badge = el('span', 'tier-badge', (c.tier || '—').toUpperCase())
    badge.dataset.tier = (c.tier || '').toUpperCase()
    title.appendChild(badge)
    if (c.level_display || c.level) title.appendChild(el('span', 'cv-tag', c.level_display || c.level))
    // 难度是版本内的相对系数（>0 比平均难），不是绝对难度等级
    if (typeof c.difficulty === 'number' && c.difficulty !== 0) {
        const diff = c.difficulty - (c.difficulty_avg || 0)
        title.appendChild(el('span', 'cv-tag', diff > 0 ? '运营偏难' : '运营偏易'))
    }
    // 作者推荐阵容：来源直接给出的上手难度
    if (c.difficulty_label) title.appendChild(el('span', 'cv-tag', '上手难度：' + c.difficulty_label))
    left.appendChild(title)
    left.appendChild(el('div', 'cv-subtitle', c.subtitle || ''))
    // 署名与来源：作者推荐阵容没有胜率统计，如实标注出处
    if (c.author || c.source_url) {
        const by = el('div', 'cv-byline')
        by.appendChild(el('span', '', (c.author || '阵容作者') + ' 推荐 · 国服官网阵容'))
        if (isHTTPUrl(c.source_url)) {
            const a = document.createElement('a')
            a.href = c.source_url
            a.target = '_blank'
            a.rel = 'noopener noreferrer'
            a.textContent = '查看来源 ↗'
            by.appendChild(a)
        }
        left.appendChild(by)
    }
    if (Array.isArray(c.tags) && c.tags.length) {
        const strip = el('div', 'tag-strip')
        c.tags.forEach((tag) => {
            const chip = el('span', 'tag-chip', TAG_LABELS[tag] || tag)
            chip.title = tag
            strip.appendChild(chip)
        })
        left.appendChild(strip)
    }
    canvasHead.appendChild(left)

    const right = el('div', 'cv-head-right')
    const stats = el('div', 'cv-stats')
    const st = c.stats || {}
    const noStats = st.sample_count === 0
    const addStat = (v, label) => {
        const s = el('div', 'cv-stat')
        s.appendChild(el('b', '', v))
        s.appendChild(el('span', '', label))
        stats.appendChild(s)
    }
    // 没有胜率统计（作者推荐阵容）时不显示 0 / 0.00 这类假数字
    addStat(noStats ? '—' : num(st.avg_placement), '平均排名')
    addStat(noStats ? '—' : pct(st.top4_rate), '前四率')
    addStat(noStats ? '—' : pct(st.win_rate), '吃鸡率')
    addStat(noStats ? '—' : cnt(st.sample_count), noStats ? '暂无胜率统计' : '样本')
    right.appendChild(stats)

    // 复制阵容码：知识库没有阵容码时禁用（不编造假码）
    const copy = el('button', 'cv-copy')
    copy.type = 'button'
    copy.dataset.act = 'copy'
    copy.disabled = !c.comp_code
    copy.title = c.comp_code ? '复制掌盟/游戏内阵容码' : '暂无阵容码（数据源未提供）'
    copy.innerHTML = `${ICONS.copy}<span>复制阵容码</span>`
    right.appendChild(copy)
    canvasHead.appendChild(right)
}

function renderCanvasBody() {
    const c = currentCanvas
    const stage = findStage()
    canvasBody.innerHTML = ''
    if (!stage) { canvasBody.appendChild(el('div', 'cv-empty', '该阵容暂无可展示的阶段数据。')); return }
    const units = stageUnits(stage)

    // ① 阶段切换
    const stageCard = el('div', 'stage-card')
    const bar = el('div', 'stage-bar')
    const tabs = el('div', 'stage-tabs')
    tabs.setAttribute('role', 'tablist')
    ;(c.stages || []).forEach((s) => {
        const tab = el('button', 'stage-tab')
        tab.type = 'button'
        tab.dataset.stage = s.key
        tab.setAttribute('role', 'tab')
        tab.setAttribute('aria-selected', String(s.key === stage.key))
        tab.appendChild(document.createTextNode(s.label || s.key))
        if (s.source === 'derived') tab.appendChild(el('span', 'mini-tag', '推导'))
        tabs.appendChild(tab)
    })
    bar.appendChild(tabs)
    if (stage.level) bar.appendChild(el('span', 'stage-level', '目标：' + stage.level))
    stageCard.appendChild(bar)

    const note = el('div', 'stage-note' + (stage.source === 'derived' ? ' derived' : ''))
    note.innerHTML = ICONS.spark
    note.appendChild(el('span', '', stage.source === 'derived'
        ? '推导阶段：从这套阵容的最终成型名单里按费用挑出的低成本弈子，只说明"哪些便宜卡可以先上"，不是统计意义上的过渡阵容。'
        : (stage.econ_tip || '最终成型：弈子、出装与羁绊来自当前版本的阵容统计。')))
    stageCard.appendChild(note)
    canvasBody.appendChild(stageCard)

    // 作者运营思路：来源作者写的整体打法（只在没有统计数据的推荐阵容上出现，按行展示）
    if (c.notes) {
        // 阶段提示语已经展示了前期/中期/成型三段，这里跳过与之重复的行
        // （阶段提示语与原文可能长短不一，按"一方是另一方的前缀"判定，过短的行不参与）
        const strip = (s) => String(s || '').replace(/^【[^】]*】/, '').replace(/[\s，。,；;！!]+/g, '')
        const stageTips = (c.stages || []).map((s) => strip(s && s.econ_tip)).filter((t) => t.length >= 12)
        const shown = (s) => stageTips.some((t) => t.startsWith(s) || s.startsWith(t))
        const lines = String(c.notes).split(/\n+/).map((s) => s.trim())
            .filter((s) => s && !shown(strip(s)))
        if (lines.length) {
            const secN = el('div', 'cv-author-notes')
            secN.appendChild(el('div', 'sec-title', `作者运营思路${c.author ? ' · ' + c.author : ''}`))
            lines.forEach((line) => secN.appendChild(el('p', '', line)))
            canvasBody.appendChild(secN)
        }
    }

    // ② 羁绊（数据源暂无档位，tier 为空时按中性样式）
    if (Array.isArray(stage.traits) && stage.traits.length) {
        const sec = el('div')
        const head = el('div', 'sec-head')
        head.appendChild(el('span', 'sec-title', `激活羁绊 (${stage.traits.length})`))
        head.appendChild(el('span', 'sec-hint', '随上方阶段切换自动更新'))
        sec.appendChild(head)
        const strip = el('div', 'trait-strip')
        stage.traits.forEach((t) => {
            if (!t || !t.name) return
            const chip = el('div', 'trait-chip')
            if (t.tier) chip.dataset.tier = t.tier
            chip.appendChild(el('span', 'tc-count', t.count != null ? String(t.count) : '·'))
            chip.appendChild(el('span', '', t.name))
            strip.appendChild(chip)
        })
        sec.appendChild(strip)
        canvasBody.appendChild(sec)
    }

    // ③ 弈子与出装
    const secU = el('div')
    const headU = el('div', 'sec-head')
    headU.appendChild(el('span', 'sec-title', `阵容弈子与出装优先级（${units.length}）`))
    headU.appendChild(el('span', 'sec-hint', '悬停装备查看合成优先级解析'))
    secU.appendChild(headU)

    const grid = el('div', 'unit-grid')
    units.forEach((u) => {
        const card = el('div', 'unit-card')
        card.dataset.unit = u.name
        if (u.cost) card.dataset.cost = String(u.cost)
        if (u.name === selectedUnitName) card.classList.add('selected')

        const top = el('div', 'uc-top')
        top.appendChild(el('span', 'uc-name', u.name))
        if (u.cost) {
            const cost = el('span', 'uc-cost', u.cost + '费')
            cost.dataset.cost = String(u.cost)
            top.appendChild(cost)
        }
        card.appendChild(top)

        const mid = el('div', 'uc-mid')
        if (u.role) mid.appendChild(el('span', 'uc-role' + (u.role === '核心' ? ' core' : ''), u.role))
        if (u.star === 3 || (!u.star && u.star_priority)) mid.appendChild(el('span', 'uc-star', u.star_priority ? `追三 #${u.star_priority}` : '追三'))
        card.appendChild(mid)

        if (Array.isArray(u.items) && u.items.length) {
            u.items.forEach((it) => {
                if (!it || !it.item) return
                const row = el('div', 'item-row')
                row.dataset.item = it.item
                row.dataset.unit = u.name
                const bits = []
                if (it.priority) bits.push('出装优先级 ' + it.priority + ' 分')
                if (it.usage_share) bits.push('全阵容携带率 ' + pct(it.usage_share))
                if (it.reason) bits.push(it.reason)
                row.title = bits.length ? bits.join(' · ') : '暂无统计数据'
                row.appendChild(el('span', 'ir-name', it.item))
                if (it.priority) row.appendChild(el('span', 'ir-meta', 'P' + it.priority))
                card.appendChild(row)
            })
        } else {
            card.appendChild(el('div', 'uc-noitem', '羁绊 / 功能位'))
        }
        card.addEventListener('click', () => selectUnit(u.name))
        grid.appendChild(card)
    })
    secU.appendChild(grid)

    // 装备悬停解析条（显示真实统计，替代原型里的"装备理由"文案）
    const hint = el('div', 'item-hint')
    hint.id = 'item-hint'
    hint.hidden = true
    grid.addEventListener('mouseover', (e) => {
        const row = e.target.closest('.item-row')
        if (!row) return
        const it = unitItem(row.dataset.unit, row.dataset.item)
        if (!it) return
        hint.hidden = false
        hint.innerHTML = ICONS.swords
        const b = el('b', '', `${it.unit} · ${it.item}：`)
        hint.appendChild(b)
        hint.appendChild(document.createTextNode(it.text || '暂无统计数据'))
    })
    grid.addEventListener('mouseleave', () => { hint.hidden = true; })
    secU.appendChild(hint)
    canvasBody.appendChild(secU)

    // ④ 棋盘：标题行放防刺客开关（原型位置），下面才是六边形沙盘
    const secB = el('div')
    const headB = el('div', 'sec-head')
    const titleB = el('span', 'sec-title')
    titleB.innerHTML = ICONS.layers
    titleB.appendChild(document.createTextNode('实时棋盘站位推演 (4×7 六边形沙盘)'))
    headB.appendChild(titleB)
    headB.appendChild(buildAntiSwitch(stage))
    secB.appendChild(headB)
    secB.appendChild(buildHexboard(units, stage))
    canvasBody.appendChild(secB)
}

// 取某弈子某装备的真实统计文案
function unitItem(unitName, itemName) {
    const stage = findStage()
    const u = stageUnits(stage).find((x) => x.name === unitName)
    if (!u || !Array.isArray(u.items)) return null
    const it = u.items.find((x) => x && x.item === itemName)
    if (!it) return null
    const bits = []
    if (it.priority) bits.push(`出装优先级 ${it.priority} 分`)
    if (it.usage_share) bits.push(`全阵容携带率 ${pct(it.usage_share)}`)
    return { unit: unitName, item: itemName, text: bits.join(' · ') || '暂无统计数据' }
}

// 4×7 六边形棋盘。
// 站位来源由后端 board.position_source 声明：
//   derived / qq → 按 plan 的 row/col 精确落位（奇数行向右错位半格）
//   unavailable → 旧数据：前端按"核心靠后、前排靠前"自动排布，并明确标注
const HEX_SLOTS = [
    [3, 3], [3, 2], [3, 4], [2, 3], [2, 2], [2, 4], [3, 1], [3, 5], [2, 1], [2, 5],
    [1, 3], [1, 2], [1, 4], [0, 3], [0, 2], [0, 4], [1, 1], [1, 5], [0, 1], [0, 5],
    [3, 0], [3, 6], [2, 0], [2, 6], [1, 0], [1, 6], [0, 0], [0, 6],
]
let antiAssassinOn = false

// 当前阶段每个弈子的落位。返回 [{ unit, row, col, shifted }]
function layoutUnits(units, stage) {
    const rows = Array.from({ length: 4 }, () => Array(7).fill(null))
    const placed = []
    const place = (u, row, col, shifted) => {
        if (!u || row < 0 || row > 3 || col < 0 || col > 6 || rows[row][col]) return false
        rows[row][col] = { unit: u, row, col, shifted: !!shifted }
        placed.push(rows[row][col])
        return true
    }

    const hasPositions = !!(currentCanvas && currentCanvas.board
        && currentCanvas.board.position_source !== 'unavailable'
        && units.every((u) => u.position && typeof u.position.row === 'number'))

    if (hasPositions) {
        const shifts = (antiAssassinOn && Array.isArray(stage.anti_assassin_shift)) ? stage.anti_assassin_shift : []
        const shiftedNames = new Set(shifts.map((s) => s && s.unit).filter(Boolean))
        // 先放被挪动的弈子（目标格优先），再放其余
        shifts.forEach((sh) => {
            if (sh && sh.position) place(units.find((u) => u.name === sh.unit), sh.position.row, sh.position.col, true)
        })
        units.forEach((u) => { if (!shiftedNames.has(u.name)) place(u, u.position.row, u.position.col) })
        return placed
    }

    // 自动排布：有出装方案的核心位优先放后排，其次高费卡
    const ranked = units.slice().sort((a, b) => {
        const ra = a.role === '核心' || a.role === '主 C' ? 1 : 0, rb = b.role === '核心' || b.role === '主 C' ? 1 : 0
        if (ra !== rb) return rb - ra
        return (b.cost || 0) - (a.cost || 0)
    })
    ranked.forEach((u, i) => { const slot = HEX_SLOTS[i]; if (slot) place(u, slot[0], slot[1]) })
    return placed
}

// 防刺客站位开关（放在棋盘标题行；无可用换位数据时禁用）
function buildAntiSwitch(stage) {
    const hasPositions = !!(currentCanvas && currentCanvas.board && currentCanvas.board.position_source !== 'unavailable')
    const canShift = Array.isArray(stage.anti_assassin_shift) && stage.anti_assassin_shift.length > 0
    const on = antiAssassinOn && canShift
    const btn = el('button', 'hb-switch')
    btn.type = 'button'
    btn.disabled = !canShift
    btn.setAttribute('aria-pressed', String(on))
    btn.title = canShift
        ? '切换到防刺客站位：一名前排收到后排，紧贴主 C'
        : (hasPositions ? '这套阵容暂无防刺客变阵数据' : '站位数据未接入，无法切换')
    btn.innerHTML = `${ICONS.shield}<span>${on ? '已开启：防刺客缩角站位' : '切换防刺客应对站位'}</span>`
    btn.addEventListener('click', () => { antiAssassinOn = !antiAssassinOn; renderCanvasBody() })
    return btn
}

function buildHexboard(units, stage) {
    const hasPositions = !!(currentCanvas && currentCanvas.board && currentCanvas.board.position_source !== 'unavailable')
    const canShift = Array.isArray(stage.anti_assassin_shift) && stage.anti_assassin_shift.length > 0
    const box = el('div', 'hexboard')
    const top = el('div', 'hb-top')
    top.appendChild(el('span', 'hb-enemy', '敌方半场交锋线 (第1排)'))
    if (antiAssassinOn && canShift) {
        const badge = el('span', 'hb-anti')
        badge.innerHTML = `${ICONS.shield}<span>已激活防刺客缩角保护站位</span>`
        top.appendChild(badge)
    }
    box.appendChild(top)

    const sourceNote = hasPositions
        ? (currentCanvas.board.position_source === 'qq' ? '站位来自国服阵容数据' : '站位为规则推导，对局中按对手微调')
        : '站位数据未接入 · 自动排布'
    box.appendChild(el('div', 'hb-source', sourceNote))

    const grid = el('div', 'hb-grid')
    const cells = Array.from({ length: 4 }, () => Array(7).fill(null))
    layoutUnits(units, stage).forEach((p) => { cells[p.row][p.col] = p })
    for (let r = 0; r < 4; r++) {
        const rowEl = el('div', 'hb-row')
        for (let cIdx = 0; cIdx < 7; cIdx++) {
            const p = cells[r][cIdx]
            const hex = el('div', 'hex' + (p ? ' unit' : ''))
            if (!p) {
                hex.textContent = `${r + 1}-${cIdx + 1}`
            } else {
                const u = p.unit
                if (u.cost) hex.dataset.cost = String(u.cost)
                hex.dataset.unit = u.name
                if (u.name === selectedUnitName) hex.classList.add('selected')
                if (p.shifted) hex.classList.add('shifted')
                hex.title = p.shifted ? `${u.name}（防刺客换位）` : u.name
                const inner = el('div', 'hex-inner')
                const stars = u.star === 1 ? 1 : (u.star === 3 ? 3 : 2)
                inner.appendChild(el('span', 'hi-star' + (stars !== 3 ? ' two' : ''), '★'.repeat(stars)))
                inner.appendChild(el('span', 'hi-name', u.name))
                if (u.cost) {
                    const dot = el('span', 'hi-dot')
                    dot.dataset.cost = String(u.cost)
                    inner.appendChild(dot)
                }
                hex.appendChild(inner)
                hex.addEventListener('click', () => selectUnit(u.name))
            }
            rowEl.appendChild(hex)
        }
        grid.appendChild(rowEl)
    }
    box.appendChild(grid)

    // 选中弈子的说明栏
    const foot = el('div', 'hb-foot')
    foot.id = 'hb-foot'
    box.appendChild(foot)
    paintHexFoot()
    return box
}

function paintHexFoot() {
    const foot = $('hb-foot')
    if (!foot) return
    const stage = findStage()
    const units = stageUnits(stage)
    const u = units.find((x) => x.name === selectedUnitName)
    foot.innerHTML = ''
    if (!u) {
        foot.innerHTML = `${ICONS.target}<span class="hb-note">点击棋盘上的弈子查看具体站位意图与拉扯细节</span>`
        return
    }
    const badge = el('span', 'hb-badge', u.role ? `${u.name} · ${u.role}` : u.name)
    if (u.cost) badge.dataset.cost = String(u.cost)
    foot.appendChild(badge)
    // 站位解析：说明这个弈子为什么站在这一格（规则推导的说明，不是统计事实）
    const pos = u.position
    const hasPositions = !!(currentCanvas && currentCanvas.board && currentCanvas.board.position_source !== 'unavailable')
    let why = ''
    const shift = stage && Array.isArray(stage.anti_assassin_shift)
        ? stage.anti_assassin_shift.find((s) => s && s.unit === u.name) : null
    if (hasPositions && pos) {
        if (antiAssassinOn && shift) {
            why = shift.note || '防刺客换位：收到后排保护主 C'
        } else if (pos.row === 3) {
            why = '站最后一排，避开刺客的第一波切入'
        } else if (pos.row === 0) {
            why = '顶在最前排，先手吸收伤害'
        } else {
            why = '居中站位，兼顾保护与输出'
        }
    }
    foot.appendChild(el('span', 'hb-note', why || '站位数据未接入，以上为自动排布。'))
}

function selectUnit(name) {
    selectedUnitName = name
    document.querySelectorAll('.unit-card[data-unit]').forEach((card) => {
        card.classList.toggle('selected', card.dataset.unit === name)
    })
    document.querySelectorAll('.hex.unit').forEach((hex) => {
        hex.classList.toggle('selected', hex.dataset.unit === name)
    })
    paintHexFoot()
}

// 阶段 tab 点击（事件委托在 canvasBody 上，重渲染后仍有效）
canvasBody.addEventListener('click', (e) => {
    const tab = e.target.closest('.stage-tab')
    if (!tab || !tab.dataset.stage) return
    activeStageKey = tab.dataset.stage
    selectedUnitName = null
    renderCanvasBody()
})

canvasHead.addEventListener('click', (e) => {
    const copy = e.target.closest('[data-act="copy"]')
    if (copy && currentCanvas && currentCanvas.comp_code) copyText(currentCanvas.comp_code, copy)
})

canvasFoot.addEventListener('click', (e) => {
    const ask = e.target.closest('[data-act="ask"]')
    if (ask && currentCanvas && !isStreaming) {
        const stage = findStage()
        sendMessage(`我正在看「${currentCanvas.name}」的${stage ? stage.label : '阵容'}，如果同行太多该怎么平滑转型？`)
        return
    }
    const pivot = e.target.closest('[data-act="pivot"]')
    if (pivot && pivot.dataset.target) { loadCanvas(pivot.dataset.target); return }
    const copy = e.target.closest('[data-act="copy"]')
    if (copy && currentCanvas && currentCanvas.comp_code) {
        copyText(currentCanvas.comp_code, copy)
    }
})

function renderCanvasFoot() {
    const c = currentCanvas
    canvasFoot.innerHTML = ''
    const left = el('div', 'cv-foot-btns')
    // 变阵：仅在后端给出变阵关系时出现（当前知识库没有 → 不显示）
    if (c.pivot && c.pivot.cluster_id) {
        const pivot = el('button', 'cv-btn')
        pivot.type = 'button'
        pivot.dataset.act = 'pivot'
        pivot.dataset.target = c.pivot.cluster_id
        pivot.innerHTML = `${ICONS.refresh}<span>变阵：${escHtml(c.pivot.name || c.pivot.label || '备选阵容')}</span>`
        left.appendChild(pivot)
    }
    canvasFoot.appendChild(left)

    const right = el('div', 'cv-foot-btns')
    const exportBtn = el('button', 'cv-btn')
    exportBtn.type = 'button'
    exportBtn.disabled = true
    exportBtn.title = '待接入：阵容图导出'
    exportBtn.innerHTML = `${ICONS.download}<span>导出阵容图</span>`
    right.appendChild(exportBtn)
    const ask = el('button', 'cv-btn primary')
    ask.type = 'button'
    ask.dataset.act = 'ask'
    ask.innerHTML = `${ICONS.ask}<span>追问变阵思路</span>`
    right.appendChild(ask)
    canvasFoot.appendChild(right)

    const notes = []
    if (hasNote('position_unavailable')) notes.push('站位为自动排布')
    if (hasNote('comp_code_unavailable')) notes.push('暂无阵容码')
    if (hasNote('pivot_unavailable')) notes.push('暂无变阵数据')
    if (notes.length) canvasFoot.appendChild(el('div', 'cv-notes', notes.join(' · ')))
}

// ── 预留模块占位页 ────────────────────────────────────────────────────────
function renderPlaceholder(mod) {
    viewPlaceholder.innerHTML = ''
    const card = el('div', 'ph-card')
    const icon = el('div', 'ph-icon')
    icon.innerHTML = MODULE_ICONS[mod.key] || ICONS.cube
    card.appendChild(icon)
    const badge = el('div', 'ph-badge')
    badge.innerHTML = `${ICONS.spark}<span>模块扩展预留位 · 后续接入</span>`
    card.appendChild(badge)
    card.appendChild(el('div', 'ph-title', mod.title || mod.name))
    card.appendChild(el('p', 'ph-desc', mod.description || '该模块已预留，暂未实现。'))
    const features = Array.isArray(mod.features) ? mod.features : []
    if (features.length) {
        const feats = el('div', 'ph-feats')
        feats.appendChild(el('div', 'ph-feats-title', '规划核心能力'))
        features.forEach((f) => feats.appendChild(el('div', 'ph-feat', f)))
        card.appendChild(feats)
    }
    const back = el('button', 'ph-back', '返回「AI 阵容助手」局内对话')
    back.type = 'button'
    back.addEventListener('click', () => setView('assistant'))
    card.appendChild(back)
    viewPlaceholder.appendChild(card)
}

// ── 输入框 ────────────────────────────────────────────────────────────────
function autoResize() {
    input.style.height = 'auto'
    input.style.height = Math.min(input.scrollHeight, 160) + 'px'
}
input.addEventListener('input', autoResize)

// Enter 发送，Shift+Enter 换行
input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey) {
        e.preventDefault()
        sendMessage()
    }
})

// Escape：依次关设置弹窗 → 历史弹层 → 导航抽屉
document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return
    if (settingsModal.classList.contains('show')) {
        settingsModal.classList.remove('show')
    } else if (!historyPop.hidden) {
        toggleHistoryPop(false)
    } else {
        closeRailDrawer()
    }
})

// ── 设置弹窗 ──────────────────────────────────────────────────────────────
settingsBtn.addEventListener('click', () => {
    apiInput.value = API_BASE
    renderSettingsHealth()
    settingsModal.classList.add('show')
})
settingsClose.addEventListener('click', () => settingsModal.classList.remove('show'))
settingsModal.addEventListener('click', (e) => {
    if (e.target === settingsModal) settingsModal.classList.remove('show')
})

settingsSave.addEventListener('click', async () => {
    const val = apiInput.value.trim().replace(/\/+$/, '')
    if (!val) return

    applyConfig({ api_base: val })

    if (window.electronAPI) {
        try {
            const result = await window.electronAPI.saveConfig({ api_base: val })
            console.log('配置已保存到:', result.path)
        } catch (e) { /* 忽略持久化失败 */ }
    } else {
        localStorage.setItem('tft_api_base', val)
    }

    settingsModal.classList.remove('show')

    // 换了后端，旧的多轮上下文不再有意义：全部会话重置 session_id
    conversations.forEach((c) => { c.sessionId = uid() })
    saveConvs()
    addMessageDOM('ai', `已切换到 \`${val}\`，正在检测连接…（历史对话的多轮上下文已重置）`, { md: true })
    welcomeEl.classList.add('hide')
    boardCache = null
    currentCanvas = null
    renderCanvasEmpty()
    setView('assistant')
    checkHealth()
    loadModules()
})

// ── Electron 鼠标穿透控制（覆盖层场景；compact/pet 布局下生效） ───────────
const electron = window.electronAPI || { setInteractive: () => {}, setPassthrough: () => {} }
rail.addEventListener('mouseenter', () => electron.setInteractive())
$('main').addEventListener('mouseenter', () => electron.setInteractive())

// ── Wails 最小化 ──────────────────────────────────────────────────────────
if (minimizeBtn) {
    minimizeBtn.addEventListener('click', async () => {
        if (window.go?.main?.App?.Minimize) await window.go.main.App.Minimize()
    })
}

// ── 启动 ──────────────────────────────────────────────────────────────────
// 配置（服务器地址）与模块注册表就绪；画布等依赖 API_BASE 的请求先等它。
let configReady = Promise.resolve()

function init() {
    initRailState()
    buildCapCards()
    buildQuickRow()
    buildCoach()
    // 先启动配置探测，再渲染会话：恢复历史画布会 await configReady
    configReady = loadConfig()
        .then((hasSaved) => ((hasSaved || IS_WAILS) ? null : detectBase()))
        .catch(() => {})
        .then(() => { checkHealth(); return loadModules() })
    if (!IS_WAILS) setInterval(checkHealth, 30000)

    loadConvs()
    if (!conversations.length) createConv()
    else activeId = conversations[0].id
    renderConvList()
    renderActiveConv()
    renderCanvasEmpty()
    setPane('chat')
    setView('assistant')
}
init()
