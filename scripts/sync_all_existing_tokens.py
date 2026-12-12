#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
sync_all_existing_tokens.py
在生产服务器上对所有拥有 upstream_access_token 但缺少分组/Keys 的站点，
批量触发 /api/channel/sources/sync_groups，自动生成并配齐各分组的 API Key 和模型映射。
"""

import json
import subprocess
import urllib.request
import urllib.error
import ssl
import time

NEWAPI_ADMIN_URL = "http://127.0.0.1:3001"
NEWAPI_ADMIN_TOKEN = "eBHZOL73DWYkCQE7pD2ZsnYKoowxRA=="

ctx = ssl.create_default_context()
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE

def sync_groups_for_site(base_url):
    url = f"{NEWAPI_ADMIN_URL}/api/channel/sources/sync_groups"
    payload = json.dumps({"base_url": base_url, "auto_create_keys": True}).encode("utf-8")
    req = urllib.request.Request(url, data=payload, headers={
        "Authorization": f"Bearer {NEWAPI_ADMIN_TOKEN}",
        "Content-Type": "application/json"
    })
    try:
        with urllib.request.urlopen(req, timeout=30, context=ctx) as resp:
            res_data = json.loads(resp.read().decode("utf-8"))
            if res_data.get("success"):
                groups = res_data.get("data", {}).get("groups", [])
                created = res_data.get("data", {}).get("created_keys_count", 0)
                print(f"  [SUCCESS] {base_url} => {len(groups)} groups, {created} keys created. msg: {res_data.get('message')}")
                return True, len(groups)
            else:
                print(f"  [FAILED] {base_url} => {res_data.get('message')}")
                return False, 0
    except Exception as e:
        print(f"  [ERROR] {base_url} => {e}")
        return False, 0

def main():
    sites = [
        "https://7777777api.com",
        "https://api.aethesauce.space",
        "https://api.skyzhibo.com",
        "https://api.toporeduce.cn",
        "https://api.wankeai.store",
        "https://mars1008.xyz",
        "https://okai.la",
        "https://shengjin.cc",
        "https://super-ai.me",
        "https://www.7777777api.com",
        "https://www.keytunnels.com",
        "https://zzzai.pro",
    ]
    print(f"=== 开始同步 {len(sites)} 个已持有 Token 的中转站分组与 Keys ===")
    success_count = 0
    for s in sites:
        ok, cnt = sync_groups_for_site(s)
        if ok:
            success_count += 1
        time.sleep(1)
    print(f"=== 同步完毕: 成功 {success_count}/{len(sites)} ===")

if __name__ == "__main__":
    main()
