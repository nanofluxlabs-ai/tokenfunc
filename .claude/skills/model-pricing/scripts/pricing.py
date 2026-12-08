#!/usr/bin/env python3
"""tokenfunc 模型定价的读 / 写 / 对账工具（/model-pricing 技能专用）。

凭据：优先读环境变量，其次读 tokenfunc/.claude/settings.local.json 的 env 段：
  TOKENFUNC_ADMIN_TOKEN / TOKENFUNC_ADMIN_USER_ID（root 管理接口）
  TOKENFUNC_SMOKE_API_KEY（冒烟请求用的 relay 令牌）
  TOKENFUNC_BASE_URL（可选，默认 https://tokenfunc.com；指向本地 make dev 时用 http://localhost:3000）
凭据值永不打印。

子命令：
  channel <id>...            渠道基本信息 + 每个对外模型名的当前定价
  models <model>...          指定模型的当前定价
  apply <plan.json>          写入 {"模型名": "表达式"}：现取 version → PATCH → 回读逐字比对
  smoke <model> [group 无关]  用冒烟令牌发一次非流式最小请求，打印 usage
  log <model> [--n N]        最近 N 条消费日志（渠道、分组、token、缓存、额度、档位）
"""

import argparse
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[4]
SETTINGS = REPO_ROOT / ".claude" / "settings.local.json"


def load_env():
    env = {}
    try:
        env = json.loads(SETTINGS.read_text()).get("env", {})
    except (OSError, ValueError):
        pass
    keys = ["TOKENFUNC_ADMIN_TOKEN", "TOKENFUNC_ADMIN_USER_ID", "TOKENFUNC_SMOKE_API_KEY", "TOKENFUNC_BASE_URL"]
    cfg = {k: os.environ.get(k) or env.get(k) or "" for k in keys}
    cfg["TOKENFUNC_BASE_URL"] = (cfg["TOKENFUNC_BASE_URL"] or "https://tokenfunc.com").rstrip("/")
    return cfg


CFG = load_env()


def request(method, path, body=None, relay=False):
    url = CFG["TOKENFUNC_BASE_URL"] + path
    headers = {"Content-Type": "application/json", "User-Agent": "tokenfunc-model-pricing"}
    if relay:
        if not CFG["TOKENFUNC_SMOKE_API_KEY"]:
            sys.exit("缺少 TOKENFUNC_SMOKE_API_KEY")
        headers["Authorization"] = "Bearer " + CFG["TOKENFUNC_SMOKE_API_KEY"]
    else:
        if not CFG["TOKENFUNC_ADMIN_TOKEN"] or not CFG["TOKENFUNC_ADMIN_USER_ID"]:
            sys.exit("缺少 TOKENFUNC_ADMIN_TOKEN / TOKENFUNC_ADMIN_USER_ID")
        headers["Authorization"] = "Bearer " + CFG["TOKENFUNC_ADMIN_TOKEN"]
        headers["New-Api-User"] = CFG["TOKENFUNC_ADMIN_USER_ID"]
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(url, data=data, method=method, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            return resp.status, json.loads(resp.read() or b"{}")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw)
        except ValueError:
            return e.code, {"raw": raw.decode(errors="replace")[:500]}


def pricing_snapshot(models):
    qs = urllib.parse.urlencode([("model", m) for m in models])
    status, d = request("GET", "/api/option/model_pricing?" + qs)
    if status != 200 or not d.get("success"):
        sys.exit(f"读取定价失败 HTTP {status}: {d.get('message') or d}")
    return {e["model_name"]: e for e in d["data"]["entries"]}


def print_pricing(models):
    snap = pricing_snapshot(models)
    for m in models:
        e = snap.get(m)
        conf = (e or {}).get("configured") or {}
        mode = conf.get("billing_setting.billing_mode")
        expr = conf.get("billing_setting.billing_expr")
        legacy = {k: v for k, v in conf.items() if not k.startswith("billing_setting.")}
        if mode == "tiered_expr" and expr:
            print(f"  {m}\n    表达式: {expr}")
        elif legacy:
            print(f"  {m}\n    旧模式(已弃用): {json.dumps(legacy, ensure_ascii=False)}")
        else:
            print(f"  {m}\n    未配置")
        if legacy and mode == "tiered_expr":
            print(f"    （另有旧字段残留: {json.dumps(legacy, ensure_ascii=False)}）")


def cmd_channel(args):
    for cid in args.ids:
        status, d = request("GET", f"/api/channel/{cid}")
        if status != 200 or not d.get("success"):
            print(f"渠道 #{cid} 读取失败 HTTP {status}: {d.get('message') or d}")
            continue
        c = d["data"]
        models = [m.strip() for m in (c.get("models") or "").split(",") if m.strip()]
        mapping = c.get("model_mapping") or ""
        print(f"渠道 #{c['id']} {c['name']}  type={c['type']}  status={c['status']}")
        print(f"  base_url={c.get('base_url')}  group={c.get('group')}")
        print(f"  模型映射: {mapping or '无'}")
        print(f"  对外模型 {len(models)} 个，当前定价：")
        print_pricing(models)


def cmd_models(args):
    print_pricing(args.models)


def cmd_apply(args):
    plan = json.loads(Path(args.plan).read_text())
    if not plan:
        sys.exit("plan 为空")
    snap = pricing_snapshot(list(plan))
    changes = []
    for m, expr in plan.items():
        if m not in snap:
            sys.exit(f"快照里没有 {m}，拿不到 version")
        changes.append({
            "model_name": m,
            "expected_version": snap[m]["version"],
            "pricing": {"billing_setting.billing_mode": "tiered_expr", "billing_setting.billing_expr": expr},
        })
    status, d = request("PATCH", "/api/option/model_pricing", {"changes": changes})
    if status != 200 or not d.get("success"):
        sys.exit(f"写入失败 HTTP {status}: {d.get('message') or d}")
    print("已写入:", ", ".join(d["data"]["updated_models"]))
    back = pricing_snapshot(list(plan))
    bad = 0
    for m, expr in plan.items():
        conf = back[m]["configured"]
        ok = conf.get("billing_setting.billing_mode") == "tiered_expr" and conf.get("billing_setting.billing_expr") == expr
        bad += not ok
        print(f"  {'✓' if ok else '✗'} {m}")
    if bad:
        sys.exit(f"回读不一致 {bad} 个")


def cmd_smoke(args):
    body = {"model": args.model, "messages": [{"role": "user", "content": "只回复 ok"}], "max_tokens": 32}
    status, d = request("POST", "/v1/chat/completions", body, relay=True)
    if status != 200:
        sys.exit(f"冒烟失败 HTTP {status}: {json.dumps(d, ensure_ascii=False)[:400]}")
    print("HTTP 200 usage:", json.dumps(d.get("usage"), ensure_ascii=False))


def cmd_log(args):
    qs = urllib.parse.urlencode({"p": 1, "page_size": args.n, "type": 2, "model_name": args.model})
    status, d = request("GET", "/api/log/?" + qs)
    if status != 200 or not d.get("success"):
        sys.exit(f"读取日志失败 HTTP {status}: {d.get('message') or d}")
    data = d["data"]
    items = data.get("items") if isinstance(data, dict) else data
    for it in items or []:
        other = it.get("other") or {}
        if isinstance(other, str):
            try:
                other = json.loads(other)
            except ValueError:
                other = {}
        print(json.dumps({
            "time": it.get("created_at"), "channel": it.get("channel"), "group": it.get("group"),
            "prompt": it.get("prompt_tokens"), "completion": it.get("completion_tokens"),
            "cache_read": other.get("cache_tokens"), "cache_write": other.get("cache_creation_tokens"),
            "quota": it.get("quota"), "billing_mode": other.get("billing_mode"),
            "tier": other.get("matched_tier"), "group_ratio": other.get("group_ratio"),
        }, ensure_ascii=False))


def main():
    ap = argparse.ArgumentParser()
    sub = ap.add_subparsers(dest="cmd", required=True)
    p = sub.add_parser("channel"); p.add_argument("ids", nargs="+"); p.set_defaults(fn=cmd_channel)
    p = sub.add_parser("models"); p.add_argument("models", nargs="+"); p.set_defaults(fn=cmd_models)
    p = sub.add_parser("apply"); p.add_argument("plan"); p.set_defaults(fn=cmd_apply)
    p = sub.add_parser("smoke"); p.add_argument("model"); p.set_defaults(fn=cmd_smoke)
    p = sub.add_parser("log"); p.add_argument("model"); p.add_argument("--n", type=int, default=3); p.set_defaults(fn=cmd_log)
    args = ap.parse_args()
    args.fn(args)


if __name__ == "__main__":
    main()
