#!/usr/bin/env python3
"""为 team_comps 阵容补全分阶段棋盘、站位坐标、防刺客变阵与快捷标签。

背景
    MetaTFT 的阵容统计只有"这套阵容有哪些弈子、谁是核心、出什么装"，没有
    棋盘坐标，也没有国服阵容详情页那样的三阶段站位。本脚本按确定性规则把
    现有统计推导成可直接渲染的棋盘计划（plan），并把推导来源写进数据，
    让后端和前端能如实区分"统计事实"与"规则推导"。

产出（写回每个 team_comps/<id>.json）
    tags:   ["ap_heavy", "reroll", ...]             阵容属性标签（规则推导）
    plan:   { final / early / middle }              三阶段棋盘
        source:               "derived" | "qq"     derived=本脚本推导；qq=国服数据源
        level:                目标人口
        units[]:              name / champion_id / cost / star / row / col / role / items
        tip:                  阶段说明
        anti_assassin_board[] (仅 final):          {unit, row, col, note}
    position_source: "derived" | "qq"              整套阵容的站位来源

站位推导规则（row 0 = 贴近敌方的前排，row 3 = 最后一排；col 0–6）
    · 主 C（出装方案里样本最多的核心位）放 row 3 的角落，防刺客绕后时最安全
    · 其余核心位沿 row 3 → row 2 从中间向两侧铺开
    · 前排（羁绊属于坦克类）从 row 0 中间向两侧铺开
    · 剩余弈子（功能位 / 副 C）填 row 1、row 2 的空位
    防刺客变阵：把一名前排挪到 row 3、紧贴主 C 的相邻格，替主 C 挡刺客。

用法
    python3 scripts/enrich_comp_stages.py                    # 默认目录
    python3 scripts/enrich_comp_stages.py --knowledge-dir tft/knowledge/data
    python3 scripts/enrich_comp_stages.py --source qq        # 标记站位来自国服数据源
                                                            # （需先由 fetch_qq_comps.py 写入）

这是纯规则推导，不是统计事实：任何依赖它的界面都必须标注"推导站位"。
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path
from typing import Any

BOARD_ROWS = 4
BOARD_COLS = 7
EARLY_MAX_COST = 2       # 前期过渡：只带 1–2 费卡
EARLY_FALLBACK_COST = 3  # 低费卡不足时放宽到 3 费
MID_MAX_COST = 4         # 中期：带 4 费以下的卡
MIN_STAGE_UNITS = 4      # 一个阶段至少要有这么多张卡才值得展示
REROLL_MAX_LEVEL = 7     # 成型人口 ≤ 7 且有追三 → 视为低人口追三阵容

# 坦克类羁绊：带这些羁绊且不是出装核心位的弈子，默认站前排。
TANK_TRAITS = {
    "护卫", "斗士", "重装战士", "狂战士", "主宰", "堡垒卫士", "铁卫", "哨兵", "格斗家",
}

AP_ITEMS = {
    "大天使之杖", "珠光护手", "海克斯科技枪刃", "蓝霸符", "朔极之矛", "灭世者的死亡之帽",
    "虚空之杖", "莫雷洛秘典", "离子火花", "适应性头盔", "冕卫", "红霸符", "纳什之牙",
}
AD_ITEMS = {
    "鬼索的狂暴之刃", "无尽之刃", "死亡之刃", "巨人杀手", "最后的轻语", "饮血剑",
    "泰坦的坚决", "斯特拉克的挑战护手", "正义之手", "海妖之怒", "夜之锋刃",
}
TANK_ITEMS = {
    "狂徒铠甲", "棘刺背心", "石像鬼石板甲", "振奋盔甲", "日炎斗篷", "坚定之心",
    "薄暮法袍", "水银", "圣盾使的誓约",
}


# ── 读写 ─────────────────────────────────────────────────────────────────────

def load_json(path: Path) -> Any:
    with path.open("r", encoding="utf-8") as handle:
        return json.load(handle)


def write_json(path: Path, data: Any) -> None:
    with path.open("w", encoding="utf-8") as handle:
        json.dump(data, handle, ensure_ascii=False, indent=2)
        handle.write("\n")


def load_profiles(knowledge_dir: Path) -> dict[str, dict[str, Any]]:
    """英雄画像：中文名 -> {api_name, cost, traits}。"""
    path = knowledge_dir / "champion_profiles.json"
    if not path.exists():
        return {}
    raw = load_json(path).get("champions", {})
    return {name: profile for name, profile in raw.items() if isinstance(profile, dict)}


# ── 标签 ─────────────────────────────────────────────────────────────────────

def derive_tags(comp: dict[str, Any], frontline_count: int) -> list[str]:
    """按装备构成、前排数量、成型节奏给阵容打属性标签。"""
    tags: list[str] = []

    ap_hits = ad_hits = 0
    for build in comp.get("builds", []):
        for item in build.get("items", []):
            if item in AP_ITEMS:
                ap_hits += 1
            elif item in AD_ITEMS:
                ad_hits += 1
    if ap_hits and not ad_hits:
        tags.append("ap_heavy")
    elif ad_hits and not ap_hits:
        tags.append("ad_heavy")
    elif ap_hits and ad_hits:
        tags.append("hybrid_items")

    if frontline_count <= 1:
        tags.append("frontline_weak")
    elif frontline_count >= 3:
        tags.append("frontline_strong")

    levelling = str(comp.get("levelling", "")).strip().lower()
    if levelling in {"fast 8", "fast8"}:
        tags.append("fast8")
    elif levelling in {"fast 9", "fast9"}:
        tags.append("fast9")
    elif levelling.startswith("lvl "):
        try:
            level = int(levelling[4:])
        except ValueError:
            level = 0
        if level and level <= REROLL_MAX_LEVEL and comp.get("stars"):
            tags.append("reroll")
    return tags


# ── 站位 ─────────────────────────────────────────────────────────────────────

def classify_unit(name: str, is_core: bool, profile: dict[str, Any] | None, items: list[str] | None = None) -> str:
    """返回 main_carry / carry / tank / support。

    核心位里也有前排（比如出肉装的护卫）：羁绊是坦克类且出装全是防御装，
    仍按前排站位，只是保留 is_core 标记。
    """
    traits = set((profile or {}).get("traits", []))
    items = items or []
    tank_build = bool(traits & TANK_TRAITS) and (not items or all(i in TANK_ITEMS for i in items))
    if tank_build:
        return "tank"
    return "carry" if is_core else "support"


def free_slot(used: set[tuple[int, int]], candidates: list[tuple[int, int]]) -> tuple[int, int] | None:
    for slot in candidates:
        if slot not in used:
            return slot
    return None


def row_slots(row: int) -> list[tuple[int, int]]:
    """一排之内从中间向两侧的格位顺序。"""
    order = sorted(range(BOARD_COLS), key=lambda col: abs(col - BOARD_COLS // 2))
    return [(row, col) for col in order]


def assign_positions(units: list[dict[str, Any]]) -> None:
    """按定位给弈子分配不重复的 (row, col)。就地写入 units。"""
    used: set[tuple[int, int]] = set()

    core = [u for u in units if u["role"] in {"main_carry", "carry"}]
    tanks = [u for u in units if u["role"] == "tank"]
    others = [u for u in units if u["role"] == "support"]

    # 主 C：最后一排的角落（刺客跳后排时最后才会摸到）
    main = next((u for u in core if u["role"] == "main_carry"), None)
    if main is not None:
        main["row"], main["col"] = BOARD_ROWS - 1, 0
        used.add((main["row"], main["col"]))
        core = [u for u in core if u is not main]

    # 其余核心位：先最后一排，再倒数第二排，中间向两侧
    back_rows = row_slots(BOARD_ROWS - 1) + row_slots(BOARD_ROWS - 2)
    for unit in core:
        slot = free_slot(used, back_rows)
        if slot is None:
            slot = free_slot(used, row_slots(BOARD_ROWS - 3))
        if slot is None:
            break
        unit["row"], unit["col"] = slot
        used.add(slot)

    # 前排：贴近敌方的前两排
    front_rows = row_slots(0) + row_slots(1)
    for unit in tanks:
        slot = free_slot(used, front_rows)
        if slot is None:
            break
        unit["row"], unit["col"] = slot
        used.add(slot)

    # 功能位：填剩下的空位（优先中部）
    remaining = row_slots(2) + row_slots(1) + row_slots(0) + row_slots(3)
    for unit in others:
        slot = free_slot(used, remaining)
        if slot is None:
            break
        unit["row"], unit["col"] = slot
        used.add(slot)


def build_stage(
    key: str,
    label: str,
    level: int,
    units: list[dict[str, Any]],
    tip: str,
    source: str,
) -> dict[str, Any] | None:
    if len(units) < MIN_STAGE_UNITS:
        return None
    board = [dict(u) for u in units]
    assign_positions(board)
    stage = {
        "key": key,
        "label": label,
        "level": str(level),
        "source": source,
        "units": board,
        "tip": tip,
    }
    return stage


def derive_anti_assassin(final_units: list[dict[str, Any]]) -> list[dict[str, Any]]:
    """防刺客站位：把一名前排挪到主 C 身边（row 3 相邻格）。

    返回"相对成型站位的改动列表"，只列被挪动的弈子；未列出的保持原位。
    """
    main = next((u for u in final_units if u["role"] == "main_carry"), None)
    if main is None:
        return []
    occupied = {(u["row"], u["col"]) for u in final_units}
    # 候选格：主 C 同排的相邻格，其次是主 C 正前方一格
    neighbours = [(main["row"], main["col"] + 1), (main["row"], main["col"] - 1)]
    if main["row"] > 0:
        neighbours.append((main["row"] - 1, main["col"]))
    tank = next((u for u in final_units if u["role"] == "tank"), None)
    if tank is None:
        return []
    for slot in neighbours:
        row, col = slot
        if 0 <= row < BOARD_ROWS and 0 <= col < BOARD_COLS and slot not in occupied:
            return [{
                "unit": tank["name"],
                "row": row,
                "col": col,
                "from": {"row": tank["row"], "col": tank["col"]},
                "note": f"{tank['name']} 收到后排，紧贴 {main['name']} 挡切入的刺客",
            }]
    return []


def build_plan(comp: dict[str, Any], profiles: dict[str, dict[str, Any]], source: str) -> dict[str, Any] | None:
    names = [u for u in comp.get("units", []) if isinstance(u, str) and u.strip()]
    if not names:
        return None

    stars = {s.strip() for s in comp.get("stars", []) if isinstance(s, str)}
    builds = {b.get("unit", "").strip(): b for b in comp.get("builds", []) if b.get("unit")}
    # 主 C：出装方案里样本量最大的核心位
    main_name = ""
    if builds:
        main_name = max(builds, key=lambda name: builds[name].get("count", 0))

    units: list[dict[str, Any]] = []
    for name in names:
        profile = profiles.get(name, {})
        build = builds.get(name)
        build_items = list(build.get("items", [])) if build else []
        is_core = build is not None
        role = "main_carry" if name == main_name else classify_unit(name, is_core, profile, build_items)
        units.append({
            "name": name,
            "champion_id": profile.get("api_name", ""),
            "cost": int(profile.get("cost", 0) or 0),
            "star": 3 if name in stars else 2,
            "row": 0,
            "col": 0,
            "role": role,
            "is_core": is_core,
            "items": build_items,
        })

    level = parse_level(comp.get("levelling", ""))
    final = build_stage(
        "late", "最终成型", level, units,
        "大成站位与变阵要点：站位为规则推导，对局中按对手刺客数量微调。", source,
    )
    if final is None:
        return None

    early_pool = [u for u in units if u["cost"] and u["cost"] <= EARLY_MAX_COST]
    if len(early_pool) < MIN_STAGE_UNITS:
        early_pool = [u for u in units if u["cost"] and u["cost"] <= EARLY_FALLBACK_COST]
    early = build_stage(
        "early", "前期过渡", max(level - 2, 3), early_pool,
        "用阵容里的低费卡打工过渡，装备先给打工位，成型后转给主 C。", source,
    )
    mid_pool = [u for u in units if u["cost"] and u["cost"] <= MID_MAX_COST]
    mid = build_stage(
        "mid", "中期锁血", max(level - 1, 5), mid_pool,
        "中期补齐核心羁绊，血量健康就攒经济，血量告急再搜牌。", source,
    )

    plan: dict[str, Any] = {
        "cluster_id": comp.get("cluster_id", ""),
        "source": source,
        "final": final,
        "anti_assassin_board": derive_anti_assassin(final["units"]),
    }
    if early is not None:
        plan["early"] = early
    if mid is not None:
        plan["middle"] = mid
    return plan


def parse_level(levelling: str) -> int:
    text = str(levelling or "").strip().lower()
    if text.startswith("lvl "):
        try:
            return int(text[4:])
        except ValueError:
            return 8
    if "9" in text:
        return 9
    if "8" in text:
        return 8
    return 8


# ── 入口 ─────────────────────────────────────────────────────────────────────

def enrich_knowledge_dir(knowledge_dir: Path, source: str = "derived") -> dict[str, int]:
    """就地补全 team_comps 目录。返回 {comps, with_plan, with_anti_assassin} 统计。"""
    profiles = load_profiles(knowledge_dir)
    stats = {"comps": 0, "with_plan": 0, "with_anti_assassin": 0}
    comps_dir = knowledge_dir / "team_comps"
    if not comps_dir.exists():
        return stats
    for path in sorted(comps_dir.glob("*.json")):
        comp = load_json(path)
        if not isinstance(comp, dict) or not comp.get("units"):
            continue
        stats["comps"] += 1
        # 国服数据源的阵容站位是真实数据，规则推导不能覆盖它
        if comp.get("position_source") == "qq" and isinstance(comp.get("plan"), dict):
            stats["with_plan"] += 1
            if comp["plan"].get("anti_assassin_board"):
                stats["with_anti_assassin"] += 1
            continue
        plan = build_plan(comp, profiles, source)
        if plan is None:
            continue
        frontline = sum(1 for u in plan["final"]["units"] if u["role"] == "tank")
        comp["tags"] = derive_tags(comp, frontline)
        comp["plan"] = plan
        comp["position_source"] = source
        stats["with_plan"] += 1
        if plan["anti_assassin_board"]:
            stats["with_anti_assassin"] += 1
        write_json(path, comp)
    return stats


def merge_qq_plan(comp: dict[str, Any], qq_plan: dict[str, Any]) -> None:
    """把国服数据源解析出的三阶段站位合并进阵容（由 fetch_qq_comps.py 调用）。

    qq_plan 结构与本脚本的 plan 一致，坐标必须已归一化到 0–3 / 0–6。
    合并后 source 标为 "qq"，前端据此把站位当作真实数据展示。
    """
    for key in ("final", "early", "middle"):
        stage = qq_plan.get(key)
        if not isinstance(stage, dict):
            continue
        for unit in stage.get("units", []):
            if not (0 <= int(unit.get("row", -1)) < BOARD_ROWS and 0 <= int(unit.get("col", -1)) < BOARD_COLS):
                raise ValueError(f"qq plan 坐标越界：{unit}")
    comp["plan"] = dict(qq_plan, source="qq")
    comp["position_source"] = "qq"


def main() -> None:
    parser = argparse.ArgumentParser(description="补全 team_comps 的分阶段棋盘、站位与标签")
    parser.add_argument("--knowledge-dir", default="tft/knowledge/data", help="knowledge 数据目录")
    parser.add_argument("--source", choices=["derived", "qq"], default="derived",
                        help="站位来源标记：derived=规则推导（默认）；qq=国服数据源")
    args = parser.parse_args()
    stats = enrich_knowledge_dir(Path(args.knowledge_dir), args.source)
    print(f"    阵容棋盘补全: {stats['comps']} 套，含棋盘 {stats['with_plan']} 套，"
          f"含防刺客站位 {stats['with_anti_assassin']} 套（来源 {args.source}）")
    if stats["with_plan"] == 0:
        sys.exit(1)


if __name__ == "__main__":
    main()
