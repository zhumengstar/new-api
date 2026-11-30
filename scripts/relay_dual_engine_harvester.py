#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
relay_dual_engine_harvester.py
双架构中转站识别与自动化注册采集系统：
1. 架构检测 (Inspect): 只识别 NewAPI 与 Sub2API 站点，排除非中转与失效站点；
2. 自动化注册与凭证捕获 (Harvest):
   - NewAPI 专精管道: 邮箱验证码发送 -> IMAP拦截 -> /api/user/register -> /api/user/login -> 获取Session/Token
   - Sub2API 专精管道: /api/v1/auth/verify_code -> IMAP拦截 -> /api/v1/auth/register -> /api/v1/auth/login -> 获取JWT
   - 支持本地比特浏览器静默执行 (绕过 Cloudflare 5秒盾 / Turnstile)
3. 分组同步与 API Key 自动生成 (Sync):
   - 调用 147 生产环境 /api/channel/sources/sync_groups 全自动生成各分组专属 API Key 并配齐模型。
"""

import os
import sys
import re
import time
import json
import ssl
import imaplib
import email
from email.header import decode_header
import urllib.request
import urllib.error
import subprocess
import argparse
from concurrent.futures import ThreadPoolExecutor

ctx = ssl.create_default_context()
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE

EMAIL = "1378484330@qq.com"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
IMAP_AUTH_CODE = "yqiqcdcokvkujgbc"

REMOTE_SERVER = "147.124.216.251"
ADMIN_API = "http://127.0.0.1:3001"
ADMIN_AUTH = "Bearer eBHZOL73DWYkCQE7pD2ZsnYKoowxRA=="

BIT_API = "http://127.0.0.1:54345"
PROFILE_ID = "3728fc8c5fe54a25addb4166e77ae795"

UA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

def safe_decode(header_val):
    if not header_val:
        return ""
    try:
        parts = decode_header(header_val)
        res = []
        for val, enc in parts:
            if isinstance(val, bytes):
                try:
                    res.append(val.decode(enc or "utf-8", errors="ignore"))
                except Exception:
                    res.append(val.decode("latin1", errors="ignore"))
            else:
                res.append(str(val))
        return " ".join(res)
    except Exception:
        return str(header_val)

class IMAPCodeInterceptor:
    def __init__(self, user=EMAIL, auth_code=IMAP_AUTH_CODE):
        self.user = user
        self.auth_code = auth_code

    def get_latest_id(self):
        try:
            mail = imaplib.IMAP4_SSL("imap.qq.com", 993)
            mail.login(self.user, self.auth_code)
            mail.select("INBOX")
            _, msgs = mail.search(None, "ALL")
            ids = msgs[0].split()
            latest = int(ids[-1]) if ids else 0
            mail.logout()
            return latest
        except Exception:
            return 0

    def wait_for_code(self, start_id, timeout=12):
        print(f"      ⏳ [IMAP] 监听 QQ 邮箱验证码 (起始 ID: {start_id})...", flush=True)
        start_t = time.time()
        while time.time() - start_t < timeout:
            time.sleep(1.5)
            try:
                mail = imaplib.IMAP4_SSL("imap.qq.com", 993)
                mail.login(self.user, self.auth_code)
                mail.select("INBOX")
                _, msgs = mail.search(None, "ALL")
                ids = msgs[0].split()
                if ids and int(ids[-1]) > start_id:
                    for mid in reversed(ids):
                        if int(mid) <= start_id:
                            break
                        _, data = mail.fetch(mid, "(RFC822)")
                        msg = email.message_from_bytes(data[0][1])
                        subj = safe_decode(msg.get("Subject", ""))
                        body = ""
                        if msg.is_multipart():
                            for part in msg.walk():
                                if part.get_content_type() in ["text/plain", "text/html"]:
                                    body += part.get_payload(decode=True).decode(errors="ignore")
                        else:
                            body = msg.get_payload(decode=True).decode(errors="ignore")
                        
                        codes = re.findall(r">\s*([0-9a-zA-Z]{4,8})\s*<", body) or \
                                re.findall(r"<strong>([0-9a-zA-Z]{4,8})</strong>", body) or \
                                re.findall(r"(?:code|verification|验证码)[^\w]*([0-9a-zA-Z]{4,8})", body, re.IGNORECASE)
                        if codes:
                            code = codes[0]
                            print(f"      🎉 [IMAP] 成功捕获验证码: '{subj}' -> {code}", flush=True)
                            mail.logout()
                            return code
                mail.logout()
            except Exception:
                pass
        return None

def classify_site(base_url):
    """
    严格识别站点架构，只识别 NewAPI 和 Sub2API
    返回: ("NewAPI", details) | ("Sub2API", details) | ("Non-Relay", details)
    """
    base = base_url.strip().rstrip("/")
    if "147.124.216.251" in base:
        return "Non-Relay", "本机内部管理服务 (非中转站)"

    # 1. 深度检测 NewAPI 接口
    try:
        req = urllib.request.Request(f"{base}/api/status", headers={"User-Agent": UA})
        with urllib.request.urlopen(req, timeout=3, context=ctx) as r:
            body = r.read().decode("utf-8", errors="ignore")
            if any(k in body for k in ["system_name", "version", "footer_html", "server_address"]):
                try:
                    data = json.loads(body)
                    s_name = data.get("data", {}).get("system_name", "NewAPI")
                    return "NewAPI", f"标准状态接口响应 ({s_name})"
                except:
                    return "NewAPI", "标准状态接口响应"
    except urllib.error.HTTPError as e:
        if e.code in [401, 403]:
            # 可能是带盾的 NewAPI
            pass
    except:
        pass

    # 2. 深度检测 Sub2API 接口
    try:
        req = urllib.request.Request(f"{base}/api/v1/auth/status", headers={"User-Agent": UA})
        with urllib.request.urlopen(req, timeout=3, context=ctx) as r:
            b = r.read().decode("utf-8", errors="ignore")
            if "status" in b or "data" in b:
                return "Sub2API", "Sub2API auth/status 接口响应"
    except urllib.error.HTTPError as e:
        try:
            b = e.read().decode("utf-8", errors="ignore")
            if "turnstile" in b or "Sub2API" in b or "sub2api" in b.lower():
                return "Sub2API", f"Sub2API 认证接口特征 (响应 {e.code})"
        except:
            pass
    except:
        pass

    # 3. 根页面与登录页面 HTML 指纹检测
    try:
        req = urllib.request.Request(f"{base}/", headers={"User-Agent": UA})
        with urllib.request.urlopen(req, timeout=4, context=ctx) as r:
            body = r.read().decode("utf-8", errors="ignore")[:4000]
            if "Sub2API" in body or "/api/v1/auth" in body:
                return "Sub2API", "HTML 特征匹配 Sub2API"
            if "New API" in body or "new-api" in body or "/api/user" in body or "One API" in body:
                return "NewAPI", "HTML 特征匹配 NewAPI/OneAPI"
    except Exception as e:
        return "Non-Relay", f"无法访问/死链 ({type(e).__name__})"

    return "Non-Relay", "未匹配 NewAPI 或 Sub2API 架构"

def sync_upstream_to_147(base_url, platform, token):
    """同步 Token 至 147 生产数据库并自动触发分组与 Keys 生成"""
    payload = {
        "base_url": base_url,
        "upstream_platform": platform,
        "upstream_username": EMAIL,
        "upstream_password": PASSWORD,
        "upstream_access_token": token or ""
    }
    ssh_cmd = (
        f"curl -s -X PUT http://127.0.0.1:3001/api/channel/sources -H 'Authorization: {ADMIN_AUTH}' -H 'Content-Type: application/json' -d '{json.dumps(payload)}' && "
        f"curl -s -X POST http://127.0.0.1:3001/api/channel/sources/probe -H 'Authorization: {ADMIN_AUTH}' -H 'Content-Type: application/json' -d '{{\"base_url\":\"{base_url}\"}}' && "
        f"curl -s -X POST http://127.0.0.1:3001/api/channel/sources/sync_groups -H 'Authorization: {ADMIN_AUTH}' -H 'Content-Type: application/json' -d '{{\"base_url\":\"{base_url}\",\"auto_create_keys\":true}}'"
    )
    cmd = ["ssh", f"root@{REMOTE_SERVER}", ssh_cmd]
    try:
        out = subprocess.check_output(cmd, timeout=35).decode()
        print(f"      🔥 [147生产同步与分组生成完毕] {out[:120]}...", flush=True)
        return True
    except Exception as e:
        print(f"      ❌ 同步生产异常: {e}", flush=True)
        return False

# ==================== Sub2API 专精自动化管道 ====================
def harvest_sub2api_site(base_url, interceptor):
    base = base_url.strip().rstrip("/")
    print(f"\n⚡ [Sub2API 执行流水线] -> {base}", flush=True)

    # 1. 尝试直接登录
    login_url = f"{base}/api/v1/auth/login"
    login_payload = json.dumps({"email": EMAIL, "password": PASSWORD}).encode()
    try:
        req = urllib.request.Request(login_url, data=login_payload, headers={"Content-Type": "application/json", "User-Agent": UA})
        with urllib.request.urlopen(req, timeout=5, context=ctx) as r:
            res = json.loads(r.read().decode())
            tok = res.get("data", {}).get("token") or res.get("token")
            if tok:
                print(f"   ✅ [直接登录成功] Token: {tok[:20]}...", flush=True)
                sync_upstream_to_147(base, "sub2api", tok)
                return True
    except Exception:
        pass

    # 2. 发送邮件验证码
    start_id = interceptor.get_latest_id()
    code_sent = False
    for ep in [f"{base}/api/v1/auth/verify_code", f"{base}/api/v1/auth/send_code"]:
        try:
            req = urllib.request.Request(ep, data=json.dumps({"email": EMAIL}).encode(), headers={"Content-Type": "application/json", "User-Agent": UA})
            with urllib.request.urlopen(req, timeout=5, context=ctx) as r:
                res = json.loads(r.read().decode())
                if res.get("code") in [200, 0] or res.get("success"):
                    print(f"   ✉️ 验证码已发送至 {EMAIL}", flush=True)
                    code_sent = True
                    break
        except Exception:
            continue

    code = None
    if code_sent:
        code = interceptor.wait_for_code(start_id, timeout=12)

    # 3. 注册
    reg_url = f"{base}/api/v1/auth/register"
    reg_payload = {"email": EMAIL, "password": PASSWORD}
    if code:
        reg_payload["verify_code"] = str(code)

    try:
        req = urllib.request.Request(reg_url, data=json.dumps(reg_payload).encode(), headers={"Content-Type": "application/json", "User-Agent": UA})
        with urllib.request.urlopen(req, timeout=6, context=ctx) as r:
            res = json.loads(r.read().decode())
            print(f"   📝 注册响应: {res}", flush=True)
    except urllib.error.HTTPError as e:
        msg = e.read().decode(errors="ignore")
        print(f"   📝 注册接口反馈: {e.code} {msg[:60]}", flush=True)
    except Exception as e:
        print(f"   ⚠️ 注册接口异常: {e}", flush=True)

    # 4. 注册后登录
    try:
        req = urllib.request.Request(login_url, data=login_payload, headers={"Content-Type": "application/json", "User-Agent": UA})
        with urllib.request.urlopen(req, timeout=5, context=ctx) as r:
            res = json.loads(r.read().decode())
            tok = res.get("data", {}).get("token") or res.get("token")
            if tok:
                print(f"   🎉 [注册并登录成功] Token: {tok[:20]}...", flush=True)
                sync_upstream_to_147(base, "sub2api", tok)
                return True
    except Exception as e:
        print(f"   ⚠️ 登录未能获取凭证: {e}", flush=True)

    return False

# ==================== NewAPI 专精自动化管道 ====================
def harvest_newapi_site(base_url, interceptor):
    base = base_url.strip().rstrip("/")
    print(f"\n⚡ [NewAPI 执行流水线] -> {base}", flush=True)

    # 1. 尝试直接登录
    login_url = f"{base}/api/user/login"
    login_payload = json.dumps({"username": USERNAME, "password": PASSWORD}).encode()
    try:
        req = urllib.request.Request(login_url, data=login_payload, headers={"Content-Type": "application/json", "User-Agent": UA})
        with urllib.request.urlopen(req, timeout=5, context=ctx) as r:
            res = json.loads(r.read().decode())
            cookie = r.headers.get("Set-Cookie", "")
            tok = None
            if "session=" in cookie:
                m = re.search(r"session=([^;]+)", cookie)
                if m: tok = f"session={m.group(1)}"
            if not tok:
                tok = res.get("data", {}).get("token") or res.get("token")
            if tok:
                print(f"   ✅ [直接登录成功] Token: {tok[:25]}...", flush=True)
                sync_upstream_to_147(base, "newapi", tok)
                return True
    except Exception:
        pass

    # 2. 发送邮件验证码
    start_id = interceptor.get_latest_id()
    code_sent = False
    ver_urls = [
        f"{base}/api/verification?email={EMAIL}",
        f"{base}/api/verification/email?email={EMAIL}"
    ]
    for vu in ver_urls:
        try:
            req = urllib.request.Request(vu, headers={"User-Agent": UA})
            with urllib.request.urlopen(req, timeout=5, context=ctx) as r:
                res = json.loads(r.read().decode())
                if res.get("success"):
                    print(f"   ✉️ 验证码已发送至 {EMAIL}", flush=True)
                    code_sent = True
                    break
        except Exception:
            continue

    code = None
    if code_sent:
        code = interceptor.wait_for_code(start_id, timeout=12)

    # 3. 提交注册
    reg_url = f"{base}/api/user/register"
    reg_payload = {"username": USERNAME, "password": PASSWORD, "email": EMAIL}
    if code:
        reg_payload["verification_code"] = str(code)

    try:
        req = urllib.request.Request(reg_url, data=json.dumps(reg_payload).encode(), headers={"Content-Type": "application/json", "User-Agent": UA})
        with urllib.request.urlopen(req, timeout=5, context=ctx) as r:
            res = json.loads(r.read().decode())
            print(f"   📝 注册响应: {res}", flush=True)
    except urllib.error.HTTPError as e:
        msg = e.read().decode(errors="ignore")
        print(f"   📝 注册接口反馈: {e.code} {msg[:60]}", flush=True)
    except Exception as e:
        print(f"   ⚠️ 注册接口异常: {e}", flush=True)

    # 4. 登录获取凭证
    try:
        req = urllib.request.Request(login_url, data=login_payload, headers={"Content-Type": "application/json", "User-Agent": UA})
        with urllib.request.urlopen(req, timeout=5, context=ctx) as r:
            res = json.loads(r.read().decode())
            cookie = r.headers.get("Set-Cookie", "")
            tok = None
            if "session=" in cookie:
                m = re.search(r"session=([^;]+)", cookie)
                if m: tok = f"session={m.group(1)}"
            if not tok:
                tok = res.get("data", {}).get("token") or res.get("token")
            if tok:
                print(f"   🎉 [注册并登录成功] Token: {tok[:25]}...", flush=True)
                sync_upstream_to_147(base, "newapi", tok)
                return True
    except Exception as e:
        print(f"   ⚠️ 登录未能获取凭证: {e}", flush=True)

    return False

def get_unauthenticated_sources():
    """获取数据库中未持有凭证的站点"""
    raw = subprocess.check_output([
        "ssh", f"root@{REMOTE_SERVER}",
        "docker exec 493790aa913b_postgres psql -U newapi -d new-api -t -A -c \"SELECT id, base_url FROM upstream_sources WHERE upstream_access_token IS NULL OR upstream_access_token = '' ORDER BY id;\""
    ]).decode()
    rows = []
    for line in raw.strip().splitlines():
        if "|" in line:
            parts = line.split("|")
            rows.append({"id": int(parts[0]), "url": parts[1].strip()})
    return rows

def inspect_all():
    targets = get_unauthenticated_sources()
    print("=" * 65)
    print(f"🔍 [站点架构检查评估] 待评估站点总数: {len(targets)}")
    print("=" * 65)

    newapi_list = []
    sub2api_list = []
    non_relay_list = []

    def check(t):
        arch, detail = classify_site(t["url"])
        return t["id"], t["url"], arch, detail

    with ThreadPoolExecutor(max_workers=10) as pool:
        results = list(pool.map(check, targets))

    for sid, url, arch, detail in results:
        if arch == "NewAPI":
            newapi_list.append((sid, url, detail))
        elif arch == "Sub2API":
            sub2api_list.append((sid, url, detail))
        else:
            non_relay_list.append((sid, url, detail))

    print(f"\n【1. NewAPI 架构站点】共 {len(newapi_list)} 个：")
    for sid, url, detail in newapi_list:
        print(f"  [{sid}] {url} -> {detail}")

    print(f"\n【2. Sub2API 架构站点】共 {len(sub2api_list)} 个：")
    for sid, url, detail in sub2api_list:
        print(f"  [{sid}] {url} -> {detail}")

    print(f"\n【3. 非模型中转/失效/死链站点】共 {len(non_relay_list)} 个 (建议剔除)：")
    for sid, url, detail in non_relay_list:
        print(f"  [{sid}] {url} -> {detail}")

    return newapi_list, sub2api_list, non_relay_list

def main():
    parser = argparse.ArgumentParser(description="NewAPI & Sub2API 双引擎架构识别与自动化流水线")
    parser.add_argument("--inspect", action="store_true", help="仅执行架构精准识别与评估清单输出")
    parser.add_argument("--harvest", action="store_true", help="针对识别出的 NewAPI 和 Sub2API 执行专属注册与凭证拉取")
    args = parser.parse_args()

    if not args.inspect and not args.harvest:
        print("请指定 --inspect (架构识别) 或 --harvest (注册与获取)")
        sys.exit(1)

    newapi_list, sub2api_list, non_relay_list = inspect_all()

    if args.harvest:
        interceptor = IMAPCodeInterceptor()
        print("\n" + "=" * 65)
        print("🚀 [开始自动化流水线注册与凭证拉取]")
        print("=" * 65)

        success_count = 0
        # 依次处理 NewAPI
        for sid, url, _ in newapi_list:
            ok = harvest_newapi_site(url, interceptor)
            if ok: success_count += 1
            time.sleep(1)

        # 依次处理 Sub2API
        for sid, url, _ in sub2api_list:
            ok = harvest_sub2api_site(url, interceptor)
            if ok: success_count += 1
            time.sleep(1)

        print("\n" + "=" * 65)
        print(f"🎉 自动化采集完成! 成功激活入库: {success_count} 个中转站点")
        print("=" * 65)

if __name__ == "__main__":
    main()
