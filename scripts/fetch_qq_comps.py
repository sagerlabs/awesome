#!/usr/bin/env python3
"""国服阵容详情数据源适配框架（lol.qq.com/tft）。

现状
    ⚠️ 抓取部分尚未接入：国服云顶之弈站点的阵容详情接口没有公开文档，
    接口地址、鉴权与返回结构都需要抓包确认。本脚本先把"接口之外的整条链路"
    搭好，接口确认后只需实现 QQCompFetcher.fetch_comp_detail。

链路
    fetch_comp_detail(comp_id)        # ← 待接入：返回国服阵容详情的原始 JSON
            ↓
    normalize_comp(raw)               # 已实现：字段归一化 + champion_id / item_id 映射到本地字典
            ↓
    enrich_comp_stages.merge_qq_plan  # 已实现：校验坐标并合并进 team_comps，来源标 "qq"

归一化映射（严禁破坏现有 ID 体系）
    国服接口若返回 Canonical ID（如 TFT18_Ahri / TFT_Item_GuinsoosRageblade），
    经 metadata/tft-meta/data/localization.json 的 id_to_cn / cn_to_id 映射为
    本地 knowledge 使用的键：
      · 弈子 → 中文名（team_comps.units 用中文名）
      · 装备 → 中文名（items 目录与 build.items 用中文名）
    映射不到的 ID 原样保留并记录到 unmapped 列表，由 data-check 报错拦截，
    绝不静默丢弃或猜测。

用法
    # 用一份已保存的接口响应做离线验证（不联网）
    python3 scripts/fetch_qq_comps.py --input-response samples/qq_comp_detail.json --dry-run

    # 接口接入后：抓取并合并
    python3 scripts/fetch_qq_comps.py --comp-ids <id1> <id2> --knowledge-dir tft/knowledge/data
"""

from __future__ import annotations

import argparse
import importlib.util
import json
import sys
from pathlib import Path
from types import ModuleType
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[1]
DEFAULT_METADATA_DIR = REPO_ROOT / "metadata" / "tft-meta" / "data"
DEFAULT_KNOWLEDGE_DIR = REPO_ROOT / "tft" / "knowledge" / "data"
DEFAULT_LOCALE = "zh_cn"

# 国服页面里的三阶段名称 → 本地 plan 的阶段键
STAGE_KEYS = {
    "前期过渡": "early",
    "前期": "early",
    "中期锁血": "middle",
    "中期": "middle",
    "最终成型": "final",
    "后期": "final",
    "大成": "final",
}


class QQFetchNotImplemented(NotImplementedError):
    """国服详情接口尚未接入。"""


class QQCompFetcher:
    """国服阵容详情抓取器。接口地址与鉴权确认后在 fetch_comp_detail 中实现。"""

    def __init__(self, locale: str = DEFAULT_LOCALE, timeout: int = 10) -> None:
        self.locale = locale
        self.timeout = timeout

    def fetch_comp_detail(self, comp_id: str) -> dict[str, Any]:
        """抓取一套阵容的三阶段站位与装备优先级（原始 JSON）。

        待接入内容：
          1. 详情接口 URL 与请求参数（需抓包确认）
          2. 鉴权 / 风控头（如有）
          3. 重试与限速（建议 ≥1s 间隔，避免触发风控）
        """
        raise QQFetchNotImplemented(
            "国服阵容详情接口尚未接入：确认接口地址与返回结构后实现 fetch_comp_detail"
        )


class QQCompNormalizer:
    """把国服详情归一化为本地 team_comps 的 plan 结构。"""

    def __init__(self, metadata_dir: Path) -> None:
        loc_path = metadata_dir / "localization.json"
        loc = json.loads(loc_path.read_text(encoding="utf-8")) if loc_path.exists() else {}
        self.id_to_cn: dict[str, str] = loc.get("id_to_cn", {})
        self.cn_to_id: dict[str, str] = loc.get("cn_to_id", {})
        self.unmapped: list[str] = []

    def map_unit(self, champion_id: str) -> str:
        """Canonical ID（TFT18_Ahri）或中文名 → 本地中文名。"""
        name = str(champion_id or "").strip()
        if not name:
            return ""
        if name in self.id_to_cn:
            return self.id_to_cn[name]
        # comps 接口用 DA_18_* 这类资源名，localization 的 cn_to_id 以它为主键
        if name in self.cn_to_id or name in self.id_to_cn.values():
            return name
        self.unmapped.append(f"unit:{name}")
        return name

    def map_item(self, item_id: str) -> str:
        """Canonical 装备 ID（TFT_Item_GuinsoosRageblade）→ 本地中文装备名。"""
        name = str(item_id or "").strip()
        if not name:
            return ""
        if name in self.id_to_cn:
            return self.id_to_cn[name]
        if name in self.id_to_cn.values():
            return name
        # Community Data Dragon 风格（TFT_Item_GuinsoosRageblade）不在本地字典里：
        # 本字典的装备主键是 DA_GuinsoosRageblade，按前缀换算后再查一次。
        if name.startswith("TFT_Item_"):
            alt = "DA_" + name[len("TFT_Item_"):]
            if alt in self.id_to_cn:
                return self.id_to_cn[alt]
        self.unmapped.append(f"item:{name}")
        return name

    def normalize_stage(self, raw: dict[str, Any], key: str) -> dict[str, Any]:
        units = []
        for entry in raw.get("board") or raw.get("units") or []:
            if not isinstance(entry, dict):
                continue
            items = [self.map_item(i) for i in entry.get("items", []) if i]
            units.append({
                "name": self.map_unit(entry.get("champion_id") or entry.get("name", "")),
                "champion_id": entry.get("champion_id", ""),
                "star": int(entry.get("star", 2) or 2),
                "row": int(entry.get("row", 0)),
                "col": int(entry.get("col", 0)),
                "items": [i for i in items if i],
            })
        return {
            "key": key,
            "label": raw.get("label", key),
            "level": str(raw.get("level", "")),
            "source": "qq",
            "units": units,
            "tip": raw.get("tip", ""),
        }

    def normalize_comp(self, raw: dict[str, Any]) -> dict[str, Any]:
        """国服详情 → plan。三阶段键统一为 early / middle / final。"""
        plan: dict[str, Any] = {"source": "qq", "cluster_id": raw.get("comp_id", "")}
        stages = raw.get("stages") or {}
        for raw_key, stage in stages.items():
            key = STAGE_KEYS.get(str(raw_key).strip(), None)
            if key is None or not isinstance(stage, dict):
                continue
            plan[key] = self.normalize_stage(stage, key)
        anti = raw.get("anti_assassin_board")
        if isinstance(anti, list):
            plan["anti_assassin_board"] = [
                {
                    "unit": self.map_unit(entry.get("champion_id") or entry.get("name", "")),
                    "row": int(entry.get("row", 0)),
                    "col": int(entry.get("col", 0)),
                    "note": entry.get("note", ""),
                }
                for entry in anti
                if isinstance(entry, dict)
            ]
        return plan


def load_sibling_module(name: str, path: Path) -> ModuleType:
    spec = importlib.util.spec_from_file_location(name, path)
    if spec is None or spec.loader is None:
        raise ImportError(f"无法加载脚本: {path}")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def merge_into_team_comps(knowledge_dir: Path, plans: dict[str, dict[str, Any]], dry_run: bool) -> int:
    enrich = load_sibling_module("enrich_comp_stages", REPO_ROOT / "scripts" / "enrich_comp_stages.py")
    merged = 0
    for comp_id, plan in plans.items():
        matches = sorted((knowledge_dir / "team_comps").glob(f"{comp_id}_*.json"))
        if not matches:
            print(f"  ⚠️ 未找到 cluster_id={comp_id} 的阵容文件，跳过")
            continue
        if dry_run:
            print(f"  [dry-run] 将合并到 {matches[0].name}：阶段 {sorted(k for k in plan if k in ('early', 'middle', 'final'))}")
            continue
        comp = json.loads(matches[0].read_text(encoding="utf-8"))
        enrich.merge_qq_plan(comp, plan)
        matches[0].write_text(json.dumps(comp, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        merged += 1
    return merged


def main() -> None:
    parser = argparse.ArgumentParser(description="国服阵容详情数据源适配（框架）")
    parser.add_argument("--comp-ids", nargs="*", default=[], help="要抓取的阵容 ID（接口接入后使用）")
    parser.add_argument("--input-response", default="", help="离线验证：已保存的接口响应 JSON 文件")
    parser.add_argument("--dry-run", action="store_true", help="只做归一化与校验，不写入 team_comps")
    parser.add_argument("--metadata-dir", default=str(DEFAULT_METADATA_DIR))
    parser.add_argument("--knowledge-dir", default=str(DEFAULT_KNOWLEDGE_DIR))
    parser.add_argument("--locale", default=DEFAULT_LOCALE)
    args = parser.parse_args()

    knowledge_dir = Path(args.knowledge_dir)
    normalizer = QQCompNormalizer(Path(args.metadata_dir))

    if args.input_response:
        raw = json.loads(Path(args.input_response).read_text(encoding="utf-8"))
        comps = raw.get("comps") if isinstance(raw, dict) and "comps" in raw else [raw]
        plans = {}
        for item in comps or []:
            plan = normalizer.normalize_comp(item)
            if plan.get("final"):
                plans[plan["cluster_id"]] = plan
    elif args.comp_ids:
        fetcher = QQCompFetcher(locale=args.locale)
        plans = {}
        for comp_id in args.comp_ids:
            try:
                plan = normalizer.normalize_comp(fetcher.fetch_comp_detail(comp_id))
            except QQFetchNotImplemented as exc:
                print(f"  ⛔ {exc}")
                sys.exit(2)
            plans[comp_id] = plan
    else:
        parser.print_help()
        return

    if normalizer.unmapped:
        print(f"  ❌ {len(normalizer.unmapped)} 个 ID 无法映射到本地字典：{sorted(set(normalizer.unmapped))[:10]}")
        sys.exit(1)

    merged = merge_into_team_comps(knowledge_dir, plans, args.dry_run)
    print(f"  合并完成：{merged} 套阵容写入国服三阶段站位" if not args.dry_run
          else f"  dry-run 通过：{len(plans)} 套阵容归一化成功")


if __name__ == "__main__":
    main()
