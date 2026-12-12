#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
pull_all_models_by_keys.py
遍历所有有 API Key 的渠道和上游分组，向对应上游站点的 /v1/models 拉取最新可用模型列表。
支持 --dry-run（仅检查不写入）和 --apply（正式更新入库）。
"""

import sys
import os
import json
import time
import argparse
import subprocess
from concurrent.futures import ThreadPoolExecutor, as_completed
import urllib.request
import urllib.error
import ssl

ctx = ssl.create_default_context()
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE

UA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

def fetch_v1_models(base_url, api_key, timeout=7):
    """请求 {base_url}/v1/models 获取可用模型列表"""
    base_url = base_url.strip().rstrip("/")
    if not base_url or not api_key:
        return []
    
    # 规范化 url
    endpoints = [f"{base_url}/v1/models"]
    if not base_url.endswith("/v1"):
        endpoints.append(f"{base_url}/models")
    
    for url in endpoints:
        try:
            req = urllib.request.Request(url)
            req.add_header("Authorization", f"Bearer {api_key}")
            req.add_header("User-Agent", UA)
            req.add_header("Accept", "application/json")
            with urllib.request.urlopen(req, timeout=timeout, context=ctx) as resp:
                if resp.status == 200:
                    data = json.loads(resp.read().decode("utf-8", errors="ignore"))
                    models = []
                    # OpenAI 规范: {"data": [{"id": "..."}, ...]}
                    if isinstance(data, dict) and "data" in data and isinstance(data["data"], list):
                        for item in data["data"]:
                            if isinstance(item, dict) and item.get("id"):
                                models.append(item["id"].strip())
                            elif isinstance(item, str):
                                models.append(item.strip())
                    elif isinstance(data, list):
                        for item in data:
                            if isinstance(item, dict) and item.get("id"):
                                models.append(item["id"].strip())
                            elif isinstance(item, str):
                                models.append(item.strip())
                    models = sorted(list(set(m for m in models if m)))
                    if models:
                        return models
        except Exception:
            continue
    return []

def main():
    parser = argparse.ArgumentParser(description="拉取所有有key的上游模型")
    parser.add_argument("--dry-run", action="store_true", help="只读测试，不修改数据库")
    parser.add_argument("--apply", action="store_true", help="写入更新数据库")
    parser.add_argument("--concurrency", type=int, default=10, help="并发数")
    args = parser.parse_args()

    if not args.dry_run and not args.apply:
        print("请指定 --dry-run 或 --apply 参数")
        sys.exit(1)

    print("==================================================")
    print(f"开始拉取所有有 Key 的渠道与上游分组模型 (并发: {args.concurrency}, 模式: {'DRY-RUN' if args.dry_run else 'APPLY'})")
    print("==================================================")

    # 1. 查询渠道数据
    cmd_chs = 'docker exec 493790aa913b_postgres psql -U root -d new-api -t -A -c "SELECT id, name, type, base_url, key, models FROM channels WHERE key != \'\' AND (key LIKE \'sk-%\' OR length(key) >= 16);"'
    p = subprocess.run(cmd_chs, shell=True, capture_output=True, text=True)
    if p.returncode != 0:
        print("查询 channels 失败:", p.stderr)
        sys.exit(1)

    channel_rows = []
    for line in p.stdout.strip().split("\n"):
        if not line or "|" not in line:
            continue
        parts = line.split("|")
        if len(parts) >= 6:
            c_id = int(parts[0])
            c_name = parts[1]
            c_type = int(parts[2])
            c_base = parts[3].strip()
            c_key = parts[4].strip()
            # 兼容多 key
            if "\n" in c_key:
                c_key = c_key.split("\n")[0].strip()
            if "," in c_key:
                c_key = c_key.split(",")[0].strip()
            c_models = parts[5].strip()
            channel_rows.append({
                "id": c_id,
                "name": c_name,
                "type": c_type,
                "base_url": c_base,
                "key": c_key,
                "models": c_models
            })

    print(f"查出 {len(channel_rows)} 个具有有效 Key 的渠道。")

    # 去重并发拉取渠道模型 (base_url + key)
    unique_key_targets = {}
    for ch in channel_rows:
        target_key = f"{ch['base_url']}@@{ch['key']}"
        if target_key not in unique_key_targets:
            unique_key_targets[target_key] = {
                "base_url": ch["base_url"],
                "key": ch["key"],
                "channels": []
            }
        unique_key_targets[target_key]["channels"].append(ch["id"])

    print(f"去重后共有 {len(unique_key_targets)} 个独立的 (站点+Key) 目标，正在并发拉取 /v1/models ...")

    target_results = {}
    with ThreadPoolExecutor(max_workers=args.concurrency) as pool:
        futures = {
            pool.submit(fetch_v1_models, item["base_url"], item["key"]): t_key
            for t_key, item in unique_key_targets.items()
        }
        for f in as_completed(futures):
            t_key = futures[f]
            try:
                models = f.result()
                target_results[t_key] = models
            except Exception as e:
                target_results[t_key] = []

    success_targets = sum(1 for ms in target_results.values() if ms)
    print(f"渠道模型拉取完成: 成功响应 {success_targets}/{len(unique_key_targets)} 个目标。")

    # 统计更新各渠道
    updated_channels_count = 0
    channel_updates = []
    for ch in channel_rows:
        t_key = f"{ch['base_url']}@@{ch['key']}"
        fetched_models = target_results.get(t_key, [])
        if fetched_models:
            new_models_str = ",".join(fetched_models)
            # 比较是否有更新
            if new_models_str != ch["models"]:
                updated_channels_count += 1
                channel_updates.append((ch["id"], new_models_str, len(fetched_models)))

    print(f"发现 {updated_channels_count} 个渠道的模型需要更新！")
    for cid, m_str, m_cnt in channel_updates[:10]:
        print(f"  [Channel #{cid}] 发现 {m_cnt} 个可用模型: {m_str[:60]}...")
    if len(channel_updates) > 10:
        print(f"  ... 其余 {len(channel_updates)-10} 个渠道省略展示。")

    # 2. 查询 upstream_sources 数据
    cmd_sources = 'docker exec 493790aa913b_postgres psql -U root -d new-api -t -A -c "SELECT id, base_url, upstream_groups FROM upstream_sources WHERE upstream_groups != \'\' AND upstream_groups != \'[]\';"'
    p2 = subprocess.run(cmd_sources, shell=True, capture_output=True, text=True)
    source_rows = []
    if p2.returncode == 0:
        for line in p2.stdout.strip().split("\n"):
            if not line or "|" not in line:
                continue
            parts = line.split("|", 2)
            if len(parts) >= 3:
                source_rows.append({
                    "id": int(parts[0]),
                    "base_url": parts[1].strip(),
                    "upstream_groups": parts[2].strip()
                })

    print(f"\n查出 {len(source_rows)} 个配置了分组的 upstream_sources 站点。")

    # 收集所有有 key 的分组并去重拉取
    group_targets = {}
    for src in source_rows:
        try:
            grps = json.loads(src["upstream_groups"])
            for g in grps:
                g_key = g.get("api_key", "").strip()
                g_name = g.get("group_name", "").strip()
                if g_key and g_key.startswith("sk-"):
                    k_target = f"{src['base_url']}@@{g_key}"
                    if k_target not in group_targets:
                        group_targets[k_target] = {
                            "base_url": src["base_url"],
                            "key": g_key,
                            "groups": []
                        }
                    group_targets[k_target]["groups"].append((src["id"], g_name))
        except Exception:
            pass

    print(f"共发现 {len(group_targets)} 个有 Key 的上游分组目标，正在拉取...")

    with ThreadPoolExecutor(max_workers=args.concurrency) as pool:
        futures = {
            pool.submit(fetch_v1_models, item["base_url"], item["key"]): k_target
            for k_target, item in group_targets.items()
            if k_target not in target_results  # 复用已拉取过的
        }
        for f in as_completed(futures):
            k_target = futures[f]
            try:
                models = f.result()
                target_results[k_target] = models
            except Exception:
                target_results[k_target] = []

    success_grp_targets = sum(1 for kt in group_targets if target_results.get(kt))
    print(f"分组模型拉取完成: 成功响应 {success_grp_targets}/{len(group_targets)} 个目标。")

    # 准备更新 upstream_sources
    updated_sources = []
    for src in source_rows:
        try:
            grps = json.loads(src["upstream_groups"])
            changed = False
            for g in grps:
                g_key = g.get("api_key", "").strip()
                if g_key and g_key.startswith("sk-"):
                    k_target = f"{src['base_url']}@@{g_key}"
                    models = target_results.get(k_target, [])
                    if models:
                        # 转换并更新 models
                        existing_model_map = {m.get("model_name"): m for m in g.get("models", []) if isinstance(m, dict) and m.get("model_name")}
                        new_models = []
                        for m_name in models:
                            if m_name in existing_model_map:
                                new_models.append(existing_model_map[m_name])
                            else:
                                new_models.append({
                                    "model_name": m_name,
                                    "quota_type": 0,
                                    "model_ratio": 1.0,
                                    "raw_input_price": 0,
                                    "raw_output_price": 0,
                                    "effective_input_price": 0,
                                    "effective_output_price": 0,
                                    "price_source": "upstream_v1_models"
                                })
                        g["models"] = new_models
                        g["model_count"] = len(new_models)
                        g["synced_at"] = int(time.time())
                        changed = True
            if changed:
                updated_sources.append((src["id"], json.dumps(grps, ensure_ascii=False)))
        except Exception:
            pass

    print(f"发现 {len(updated_sources)} 个站点的 upstream_groups 需要更新！")

    # 写入数据库 (如果指定 --apply)
    if args.apply:
        print("\n正在更新 channels 表...")
        ch_sql_batch = []
        for cid, m_str, _ in channel_updates:
            m_escaped = m_str.replace("'", "''")
            ch_sql_batch.append(f"UPDATE channels SET models = '{m_escaped}' WHERE id = {cid};\n")
        
        with open("/tmp/update_channels_models.sql", "w", encoding="utf-8") as cf:
            cf.writelines(ch_sql_batch)
        
        subprocess.run("docker cp /tmp/update_channels_models.sql 493790aa913b_postgres:/tmp/update_channels_models.sql", shell=True, check=True)
        subprocess.run("docker exec 493790aa913b_postgres psql -U root -d new-api -f /tmp/update_channels_models.sql > /dev/null", shell=True, check=True)
        print(f"已成功更新 {len(channel_updates)} 个渠道的 models！")

        print("正在批量更新 upstream_sources 表...")
        src_sql_batch = []
        for sid, grps_json in updated_sources:
            grps_escaped = grps_json.replace("'", "''")
            src_sql_batch.append(f"UPDATE upstream_sources SET upstream_groups = '{grps_escaped}' WHERE id = {sid};\n")

        with open("/tmp/update_upstream_groups.sql", "w", encoding="utf-8") as sf:
            sf.writelines(src_sql_batch)

        subprocess.run("docker cp /tmp/update_upstream_groups.sql 493790aa913b_postgres:/tmp/update_upstream_groups.sql", shell=True, check=True)
        subprocess.run("docker exec 493790aa913b_postgres psql -U root -d new-api -f /tmp/update_upstream_groups.sql > /dev/null", shell=True, check=True)
        print(f"已成功更新 {len(updated_sources)} 个站点的 upstream_groups 模型！")

    print("\n==================================================")
    print("拉取与更新任务执行完毕！")
    print("==================================================")

if __name__ == "__main__":
    main()
