#!/usr/bin/env python3
# -*- coding: utf-8 -*-

import urllib.request
import urllib.error
import ssl
import json
from concurrent.futures import ThreadPoolExecutor

ctx = ssl.create_default_context()
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE

SITES = [
    "http://147.124.216.251:18331",
    "http://147.124.216.251:18333",
    "http://147.124.216.251:8050",
    "http://hub.ccttt99.com",
    "https://688821.xyz",
    "https://777xcai.com",
    "https://91tokenai.top",
    "https://a6api.vip",
    "https://ai.lcodex.cc",
    "https://api-models.com",
    "https://api.a6api.vip",
    "https://api.aliuapi.top",
    "https://api.opusapi.store",
    "https://api.x5m5x.com",
    "https://api.zcapi.xyz",
    "https://bandelbanget.xyz",
    "https://claudefoy.com",
    "https://coai.fjk.qzz.io",
    "https://coai.gjk.cc.cd",
    "https://foxrouter.org",
    "https://fuckoai.trade",
    "https://gpt.teamsoclo.site",
    "https://guangying.store",
    "https://kitool.ai",
    "https://lcodex.cc",
    "https://llxzz.store",
    "https://opusmax.live",
    "https://pool.chaozhiyuanai.com",
    "https://tk1688.com",
    "https://tokenshengsheng.com",
    "https://wawa2ai.com",
    "https://web.ymocode.com",
    "https://www.a6api.com",
    "https://xddai.xyz.hr",
    "https://zendigikey.shop",
]

UA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

def probe_one(base_url):
    base = base_url.rstrip("/")
    res = {
        "url": base,
        "status": "unknown",
        "arch": "unknown",
        "title": ""
    }
    try:
        req = urllib.request.Request(f"{base}/", headers={"User-Agent": UA})
        with urllib.request.urlopen(req, timeout=4, context=ctx) as r:
            body = r.read().decode("utf-8", errors="ignore")[:3000]
            res["status"] = f"{r.status}"
            if "<title>" in body and "</title>" in body:
                res["title"] = body.split("<title>")[1].split("</title>")[0].strip()[:30]
            if "Sub2API" in body or "/api/v1/auth" in body:
                res["arch"] = "Sub2API"
            elif "New API" in body or "new-api" in body or "/api/user" in body:
                res["arch"] = "NewAPI"
            elif "One API" in body or "one-api" in body:
                res["arch"] = "OneAPI"
    except urllib.error.HTTPError as e:
        res["status"] = f"{e.code}"
    except Exception as e:
        res["status"] = f"ERR: {type(e).__name__}"

    # 检测 Sub2API
    if res["arch"] == "unknown":
        try:
            req = urllib.request.Request(f"{base}/api/v1/auth/status", headers={"User-Agent": UA})
            with urllib.request.urlopen(req, timeout=3, context=ctx) as r:
                res["arch"] = "Sub2API"
        except urllib.error.HTTPError as e:
            if e.code in [400, 401, 403, 405, 422]:
                res["arch"] = "Sub2API"
        except:
            pass

    # 检测 NewAPI
    if res["arch"] == "unknown":
        try:
            req = urllib.request.Request(f"{base}/api/status", headers={"User-Agent": UA})
            with urllib.request.urlopen(req, timeout=3, context=ctx) as r:
                b = r.read().decode("utf-8", errors="ignore")
                if "version" in b or "system_name" in b:
                    res["arch"] = "NewAPI"
        except:
            pass

    return res

if __name__ == "__main__":
    with ThreadPoolExecutor(max_workers=16) as pool:
        results = list(pool.map(probe_one, SITES))
    for r in results:
        print(f"[{r['arch']}] {r['url']} => status: {r['status']} | title: {r['title']}")
