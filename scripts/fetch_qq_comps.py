#!/usr/bin/env python3
"""国服云顶之弈官网（lol.qq.com/tft）阵容数据源接入。

数据来源（全部是公开静态 CDN，不需要登录）
    阵容全量   game.gtimg.cn/images/lol/act/tftzlkauto/json/lineupJson/s<赛季>/<模式>/lineup_detail_total.json
    难度标签   .../tftzlkauto/json/tagJson/tag.json                （新手推荐 / 高手进阶 / 版本热门 …）
    运营打法   .../tftzlkauto/json/specialityJson/speciality.json  （低费D三星 / 7级慢D三费 / 稳运营上人口 …）
    基础数据   tfth5lib/v1/versionconfig.json 按赛季给出 chess / race / job / equip 的地址

官网阵容是作者（公众号 / 主播）编辑的"推荐阵容"：有真实站位、三阶段名单、运营文案、
出装优先级和 SS / S / A 评级，但**没有胜率统计**（统计接口需要登录）。
因此生成的阵容文件 count / avg_placement 等统计字段一律为 0，由 Go 侧按"零样本"处理，
不参与强度排序，也不会被当成"平均排名 0 的最强阵容"。

输出
    tft/knowledge/data/team_comps/qq<id>_<名称>.json
    cluster_id = "qq" + 官网阵容 id；tft_set 与知识库当前赛季一致；position_source = "qq"。

版权：阵容与文案来自官网署名作者，文件内保留 author / source_url，只用于检索与引用。

用法
    python3 scripts/fetch_qq_comps.py                 # 联网抓取并写入 team_comps
    python3 scripts/fetch_qq_comps.py --dry-run       # 只抓取与归一化，不写入
    python3 scripts/fetch_qq_comps.py --input-response <已保存的 lineup_detail_total.json>
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import urllib.request
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[1]
DEFAULT_METADATA_DIR = REPO_ROOT / "metadata" / "tft-meta" / "data"
DEFAULT_KNOWLEDGE_DIR = REPO_ROOT / "tft/knowledge/data"
GTIMG = "https://game.gtimg.cn/images/lol/act"
LINEUP_TOTAL_URL = GTIMG + "/tftzlkauto/json/lineupJson/{season}/{mode}/lineup_detail_total.json"
TAG_URL = GTIMG + "/tftzlkauto/json/tagJson/tag.json"
SPECIALITY_URL = GTIMG + "/tftzlkauto/json/specialityJson/speciality.json"
VERSION_CONFIG_URL = "https://game.gtimg.cn/images/lol/tfth5lib/v1/versionconfig.json"
SITE_URL = "https://lol.qq.com/tft/#/lineupDetail/{season}/{comp_id}/detail"
LINEUP_MODE = "6"  # 官网"阵容推荐"栏目使用的模式目录
UA = (
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 "
    "(KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
)

BOARD_ROWS = 4
BOARD_COLS = 7
# 官网羁绊颜色 → 画布羁绊档位（与前端 TRAIT_STYLES 对齐）
COLOR_TIER = {"5": "prismatic", "4": "gold", "3": "silver", "2": "bronze", "1": "bronze"}
QUALITY_TIER = {"SS": "SS", "S": "S", "A": "A", "B": "B", "C": "C"}


def http_json(url: str) -> Any:
    request = urllib.request.Request(url, headers={"User-Agent": UA, "Referer": "https://lol.qq.com/tft/"})
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.loads(response.read().decode("utf-8"))


def load_js_json(url: str) -> Any:
    """chess.js / equip.js 这类文件外层是 JSON（{version, season, data}），只是扩展名叫 js。"""
    request = urllib.request.Request(url, headers={"User-Agent": UA, "Referer": "https://lol.qq.com/tft/"})
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.loads(response.read().decode("utf-8"))


def split_ids(raw: Any) -> list[str]:
    return [part.strip() for part in re.split(r"[,;|#|]", str(raw or "")) if part.strip()]


def parse_location(raw: Any) -> tuple[int, int] | None:
    """官网坐标 "row,col" 从 1 开始，row 1 是贴近敌方的前排 → 归一化为 0 起始。"""
    match = re.match(r"^\s*(\d+)\s*[,，]\s*(\d+)\s*$", str(raw or ""))
    if not match:
        return None
    row, col = int(match.group(1)) - 1, int(match.group(2)) - 1
    if not (0 <= row < BOARD_ROWS and 0 <= col < BOARD_COLS):
        return None
    return row, col


class QQCompSource:
    """抓取 + 归一化。名称一律映射到本地字典（localization.id_to_cn），映射不到就报错。"""

    def __init__(self, metadata_dir: Path, knowledge_dir: Path) -> None:
        loc = json.loads((metadata_dir / "localization.json").read_text(encoding="utf-8"))
        self.id_to_cn: dict[str, str] = loc.get("id_to_cn", {})
        self.cn_to_id: dict[str, str] = loc.get("cn_to_id", {})
        self.profiles: dict[str, dict[str, Any]] = loc.get("unit_profiles", {})
        self.knowledge_dir = knowledge_dir
        self.unmapped: set[str] = set()
        self.item_ids: dict[str, str] = {}  # 中文名 → 官网装备 ID
        self.tft_set = self._current_tft_set()

    def _current_tft_set(self) -> str:
        """以知识库里已有阵容的赛季为准（数据门禁要求全库同一赛季）。"""
        for path in sorted((self.knowledge_dir / "team_comps").glob("*.json")):
            comp = json.loads(path.read_text(encoding="utf-8"))
            if isinstance(comp, dict) and comp.get("tft_set"):
                return str(comp["tft_set"])
        raise RuntimeError("知识库 team_comps 为空：请先 make data 生成当前赛季数据")

    @property
    def season(self) -> str:
        match = re.search(r"(\d+)$", self.tft_set)
        if not match:
            raise RuntimeError(f"无法从 tft_set={self.tft_set!r} 解析赛季编号")
        return f"s{match.group(1)}"

    # ── 名称映射 ──────────────────────────────────────────────────────────
    def unit(self, hero_id: str) -> str:
        hero_id = str(hero_id or "").strip()
        if hero_id in self.id_to_cn:
            return self.id_to_cn[hero_id]
        self.unmapped.add(f"unit:{hero_id}")
        return hero_id

    def item(self, item_id: str) -> str:
        """装备 ID → 本地中文装备名；映射不到时记录并返回空串（调用方负责丢弃）。"""
        item_id = str(item_id or "").strip()
        name = self.id_to_cn.get(item_id, "")
        if name and name in self.cn_to_id:
            self.item_ids[name] = item_id
            return name
        self.unmapped.add(f"item:{item_id}")
        return ""

    def cost_of(self, champion_id: str) -> int:
        profile = self.profiles.get(str(champion_id or ""))
        if profile and profile.get("cost"):
            return int(profile["cost"])
        return 0

    # ── 抓取 ──────────────────────────────────────────────────────────────
    def fetch_all(self) -> list[dict[str, Any]]:
        url = LINEUP_TOTAL_URL.format(season=self.season, mode=LINEUP_MODE)
        print(f"  抓取阵容全量: {url}")
        payload = http_json(url)
        lineups = payload.get("lineup_list") if isinstance(payload, dict) else payload
        return [item for item in (lineups or []) if isinstance(item, dict)]

    def fetch_tags(self) -> dict[str, str]:
        try:
            data = http_json(TAG_URL)
            return {str(k): str(v.get("title", "")) for k, v in data.items() if isinstance(v, dict)}
        except Exception as exc:  # 标签缺失不阻断主流程
            print(f"  ⚠️ 难度标签拉取失败（忽略）: {exc}")
            return {}

    # ── 归一化 ────────────────────────────────────────────────────────────
    def board_units(self, entries: list[dict[str, Any]], carry_ids: set[str]) -> list[dict[str, Any]]:
        units: list[dict[str, Any]] = []
        used: set[tuple[int, int]] = set()
        for entry in entries:
            if not isinstance(entry, dict) or entry.get("chess_type", "hero") not in ("hero", ""):
                continue
            pos = parse_location(entry.get("location"))
            hero_id = str(entry.get("hero_id") or "")
            if pos is None or not hero_id:
                self.unmapped.add(f"position:{hero_id or '?'}:{entry.get('location')!r}")
                continue
            if pos in used:
                self.unmapped.add(f"duplicate-cell:{hero_id}:{pos}")
                continue
            used.add(pos)
            items = [n for n in (self.item(i) for i in split_ids(entry.get("equipment_id"))) if n]
            is_carry = bool(entry.get("is_carry_hero")) or hero_id in carry_ids
            role = "main_carry" if is_carry else ("tank" if pos[0] <= 1 else "support")
            units.append({
                "name": self.unit(hero_id),
                "champion_id": hero_id,
                "row": pos[0],
                "col": pos[1],
                "star": int(entry.get("numStar") or 2),
                "cost": self.cost_of(hero_id),
                "items": items,
                "is_core": is_carry or bool(items),
                "role": role,
            })
        return units

    @staticmethod
    def trait_markers(contacts: list[dict[str, Any]] | None) -> tuple[list[dict[str, Any]], list[str]]:
        markers: list[dict[str, Any]] = []
        names: list[str] = []
        for c in contacts or []:
            if not isinstance(c, dict) or not c.get("name") or c.get("type") not in ("race", "job"):
                continue
            count = int(c.get("num") or 0)
            marker = {"name": str(c["name"]), "count": count, "id": str(c.get("id") or "")}
            tier = COLOR_TIER.get(str(c.get("color", "")))
            if tier:
                marker["tier"] = tier
            markers.append(marker)
            names.append(f"{c['name']} ({count})" if count else str(c["name"]))
        return markers, names

    def normalize(self, raw: dict[str, Any], tags: dict[str, str]) -> dict[str, Any] | None:
        detail = raw.get("detail")
        if isinstance(detail, str):
            # 官网把详情存成 JSON 字符串，且夹带未转义的控制字符
            detail = json.loads(detail, strict=False)
        if not isinstance(detail, dict):
            return None
        comp_id = str(raw.get("id") or "").strip()
        if not comp_id:
            return None

        final_entries = detail.get("hero_location") or detail.get("hero_location_l9") or []
        early_entries = detail.get("y21_early_heros") or detail.get("hero_location_l6") or []
        middle_entries = detail.get("y21_metaphase_heros") or detail.get("hero_location_l8") or []
        carry_ids = {h.strip() for h in split_ids(detail.get("level_3_heros")) if h.strip()}
        carry_replace = detail.get("carry_hero_equip_replace") or {}
        carry_main = [n for n in (self.item(i) for i in split_ids(carry_replace.get("main"))) if n]

        final_units = self.board_units(final_entries, carry_ids)
        early_units = self.board_units(early_entries, carry_ids)
        middle_units = self.board_units(middle_entries, carry_ids)
        if not final_units:
            return None

        # 没写装备的核心位用官网"主 C 推荐"补齐
        for unit in final_units:
            if unit["role"] == "main_carry" and not unit["items"] and carry_main:
                unit["items"] = list(carry_main)

        builds = []
        for unit in final_units:
            items = list(unit["items"])
            if not items:
                continue
            builds.append({
                "unit": unit["name"],
                "items": items,
                "avg_placement": 0.0,
                "count": 0,
                "score": 0.0,
                "place_change": 0.0,
                "priority_scores": {name: 100 - idx * 10 for idx, name in enumerate(items)},
            })

        final_traits, final_trait_names = self.trait_markers(detail.get("contact"))
        early_traits, _ = self.trait_markers(detail.get("y21_early_heros_contact"))
        middle_traits, _ = self.trait_markers(detail.get("y21_metaphase_heros_contact"))

        line_name = str(detail.get("line_name") or "").strip()
        short = re.search(r"【(.+?)】", line_name)
        display_name = (short.group(1) if short else re.sub(r"[【】]", "", line_name)).strip() or f"官网阵容{comp_id}"

        quality = str(raw.get("quality") or "").strip().upper()
        tag_id = str(raw.get("line_tag") or detail.get("line_tag") or "").strip()
        difficulty_label = tags.get(tag_id, "")
        author = (raw.get("lineupauthor_data") or {}).get("name") or str(raw.get("author") or "")

        need_level = str(detail.get("needLevel") or "").strip()
        notes = [
            ("前期过渡", detail.get("early_info")),
            ("D牌节奏", detail.get("d_time")),
            ("装备思路", detail.get("equipment_info")),
            ("站位思路", detail.get("location_info")),
            ("强化符文", detail.get("hex_info")),
            ("克制关系", detail.get("enemy_info")),
        ]
        notes = [(title, str(text).strip()) for title, text in notes if str(text or "").strip()]
        description = "\n".join(f"【{title}】{text}" for title, text in notes)

        plan: dict[str, Any] = {
            "cluster_id": f"qq{comp_id}",
            "name": display_name,
            "tier": quality,
            "source": "qq",
            "final": {
                "key": "late", "label": "最终成型", "level": need_level, "source": "qq",
                "units": final_units, "traits": final_traits, "tip": detail.get("location_info") or "",
            },
        }
        if early_units:
            plan["early"] = {
                "key": "early", "label": "前期过渡", "source": "qq",
                "level": str(detail.get("needLevel_early") or len(early_units)), "units": early_units,
                "traits": early_traits, "tip": detail.get("early_info") or "",
            }
        if middle_units:
            plan["middle"] = {
                "key": "mid", "label": "中期锁血", "source": "qq",
                "level": str(detail.get("needLevel_middle") or len(middle_units)), "units": middle_units,
                "traits": middle_traits, "tip": detail.get("d_time") or "",
            }
        plan["anti_assassin_board"] = self.derive_anti_assassin(final_units)

        comp_out: dict[str, Any] = {
            "_item_ids": self.item_ids,
            "cluster_id": f"qq{comp_id}",
            "tft_set": self.tft_set,
            "metadata": {
                "version": self.tft_set,
                "source": "lol.qq.com/tft",
                "updated_at": str(raw.get("rel_time") or raw.get("update_time") or ""),
                "sample_count": 0,
            },
            "author": author,
            "source_url": SITE_URL.format(season=self.season, comp_id=comp_id),
            "difficulty_label": difficulty_label,
            "units": [u["name"] for u in final_units],
            "traits": final_trait_names,
            "stars": [u["name"] for u in final_units if u["star"] >= 3],
            "name_string": ", ".join(u["champion_id"] for u in final_units),
            "display_names": [{"name": display_name, "type": "qq", "score": 0.0}],
            "count": 0,
            "avg_placement": 0.0,
            "top4_rate": 0.0,
            "win_rate": 0.0,
            "tier": QUALITY_TIER.get(quality, quality or "B"),
            "builds": builds,
            "build_items": {},
            "trends": [],
            "levelling": f"lvl {need_level}" if need_level else "",
            "difficulty": 0.0,
            "plan": plan,
            "tags": [],
            "position_source": "qq",
            "description": description,
        }
        return comp_out

    @staticmethod
    def derive_anti_assassin(final_units: list[dict[str, Any]]) -> list[dict[str, Any]]:
        """官网没有防刺客变阵：沿用规则推导（一名前排收到后排，紧贴主 C）。"""
        carry = next((u for u in final_units if u["role"] == "main_carry"), None)
        tank = next((u for u in final_units if u["role"] == "tank"), None)
        if not carry or not tank:
            return []
        used = {(u["row"], u["col"]) for u in final_units}
        for row in range(BOARD_ROWS - 1, carry["row"] - 1, -1):
            for dc in (1, -1, 2, -2):
                target = (row, carry["col"] + dc)
                if 0 <= target[1] < BOARD_COLS and target not in used:
                    return [{
                        "unit": tank["name"], "row": target[0], "col": target[1],
                        "from_row": tank["row"], "from_col": tank["col"],
                        "note": f"{tank['name']} 收到后排，紧贴 {carry['name']} 挡切入的刺客（规则推导）",
                    }]
        return []


def build_agent_file(comps: list[dict[str, Any]], tft_set: str) -> dict[str, Any]:
    """生成检索用的 ID 版阵容（与 comps_for_agent.json 同构），供 data.Store 追加加载。

    官网 SS 评级在检索层按 S 处理（data.Store 的梯队查询只认 S/A/B/C）；
    统计字段保持 0，Go 侧按"零样本"排在有统计的阵容之后。
    """
    agent_comps = []
    for comp in comps:
        tier = str(comp.get("tier") or "")
        builds = comp.get("builds") or []
        best = builds[0] if builds else {}
        agent_comps.append({
            "cluster_id": comp["cluster_id"],
            "name": comp["name_string"],
            "tier": "S" if tier == "SS" else (tier or "B"),
            "avg_placement": 0.0,
            "top4_rate": 0.0,
            "win_rate": 0.0,
            "count": 0,
            "units": [u["champion_id"] for u in comp["plan"]["final"]["units"]],
            "traits": [f"{m['id']}_{m.get('count', 0)}" if m.get("id") else f"{m['name']}_{m.get('count', 0)}"
                       for m in comp["plan"]["final"].get("traits", [])],
            "stars": [u["champion_id"] for u in comp["plan"]["final"]["units"] if u["star"] >= 3],
            "levelling": comp.get("levelling", ""),
            "difficulty": 0.0,
            "best_build": {
                "carry": _carry_id(comp, best.get("unit", "")),
                "items": [_item_id(comp, i) for i in best.get("items", [])],
                "priority_scores": {_item_id(comp, k): v for k, v in (best.get("priority_scores") or {}).items()},
                "avg_placement": 0.0,
                "place_change": 0.0,
            },
            "all_builds": [],
        })
    return {"meta": {"tft_set": tft_set, "source": "lol.qq.com/tft", "total": len(agent_comps)}, "comps": agent_comps}


def _carry_id(comp: dict[str, Any], unit_name: str) -> str:
    for u in comp["plan"]["final"]["units"]:
        if u["name"] == unit_name:
            return u["champion_id"]
    return unit_name


def _item_id(comp: dict[str, Any], item_name: str) -> str:
    return comp.setdefault("_item_ids", {}).get(item_name, item_name)


def sanitize_filename(name: str) -> str:
    return re.sub(r"[\\/:*?\"<>|\s]+", "", str(name or "")).strip(".") or "untitled"


def write_comps(knowledge_dir: Path, comps: list[dict[str, Any]], tft_set: str, dry_run: bool) -> int:
    comps_dir = knowledge_dir / "team_comps"
    comps_dir.mkdir(parents=True, exist_ok=True)
    written = 0
    for comp in comps:
        path = comps_dir / f"{comp['cluster_id']}_{sanitize_filename(comp['display_names'][0]['name'])}.json"
        if dry_run:
            print(f"  [dry-run] {path.name}")
            continue
        out = {k: v for k, v in comp.items() if not k.startswith("_")}
        path.write_text(json.dumps(out, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        written += 1
    agent_path = knowledge_dir / "comps_qq_for_agent.json"
    if not dry_run:
        agent_path.write_text(json.dumps(build_agent_file(comps, tft_set), ensure_ascii=False, indent=2) + "\n",
                              encoding="utf-8")
    print(f"  {'[dry-run] ' if dry_run else ''}检索索引: {agent_path.name}")
    return written


def main() -> None:
    parser = argparse.ArgumentParser(description="国服云顶之弈官网阵容数据源接入")
    parser.add_argument("--input-response", default="", help="离线验证：已保存的 lineup_detail_total.json")
    parser.add_argument("--dry-run", action="store_true", help="只抓取与归一化，不写入 team_comps")
    parser.add_argument("--metadata-dir", default=str(DEFAULT_METADATA_DIR))
    parser.add_argument("--knowledge-dir", default=str(DEFAULT_KNOWLEDGE_DIR))
    args = parser.parse_args()

    source = QQCompSource(Path(args.metadata_dir), Path(args.knowledge_dir))
    print(f"  赛季: {source.tft_set} → 官网目录 {source.season}")

    raw_lineups = (json.loads(Path(args.input_response).read_text(encoding="utf-8")).get("lineup_list")
                   if args.input_response else source.fetch_all())
    tags = source.fetch_tags() if not args.input_response else {}
    print(f"  官网阵容: {len(raw_lineups)} 套")

    comps = []
    for raw in raw_lineups:
        comp = source.normalize(raw, tags)
        if comp:
            comps.append(comp)

    if source.unmapped:
        print(f"  ❌ {len(source.unmapped)} 项无法映射到本地字典：{sorted(source.unmapped)[:12]}")
        sys.exit(1)

    written = write_comps(Path(args.knowledge_dir), comps, source.tft_set, args.dry_run)
    if not comps:
        print("  ❌ 没有归一化出任何阵容")
        sys.exit(1)
    print(f"  ✅ {'dry-run 通过' if args.dry_run else '写入完成'}：{len(comps)} 套官网阵容"
          f"（真实站位 {sum(1 for c in comps if c['plan'].get('early'))} 套带前期过渡，{written} 个文件）")


if __name__ == "__main__":
    main()
