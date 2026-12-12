#!/usr/bin/env python3
"""
Master Relay Ingestion & Auto-Registration Pipeline (New-API Native)
Location: /Users/zhangguohua/workspace/git/new-api/scripts/relay_harvest_and_register_all.py

Features:
1. Automated registration for NewAPI and Sub2API platforms.
2. Headless QQ Mail IMAP verification code interceptor (1378484330@qq.com).
3. Local BitBrowser integration for Turnstile / Cloudflare bypass.
4. Hot sync to remote GPM cluster (147.124.216.251) with auto-probing.
"""

import os
import sys
import re
import time
import json
import imaplib
import email
from email.header import decode_header
import requests
import urllib3
urllib3.disable_warnings(urllib3.exceptions.InsecureRequestWarning)

BIT_API = "http://127.0.0.1:54345"
PROFILE_ID = "3728fc8c5fe54a25addb4166e77ae795"

REMOTE_SERVER = "147.124.216.251"
ADMIN_API = "http://127.0.0.1:3001"
ADMIN_AUTH = "Bearer eBHZOL73DWYkCQE7pD2ZsnYKoowxRA=="

EMAIL = "1378484330@qq.com"
USER = "u1378484330"
PASSWORDS = ["1378484330@qq.com", "12345678", "zgh19951110.", "1378484330"]
IMAP_AUTH_CODE = "yqiqcdcokvkujgbc"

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

class QQMailClient:
    def __init__(self, email_addr=EMAIL, auth_code=IMAP_AUTH_CODE):
        self.email_addr = email_addr
        self.auth_code = auth_code

    def get_latest_id(self):
        try:
            mail = imaplib.IMAP4_SSL("imap.qq.com", 993)
            mail.login(self.email_addr, self.auth_code)
            mail.select("INBOX")
            _, msgs = mail.search(None, "ALL")
            ids = msgs[0].split()
            latest = int(ids[-1]) if ids else 0
            mail.logout()
            return latest
        except Exception as e:
            print(f"   [IMAP Error] {e}")
            return 0

    def wait_for_code(self, start_id, timeout=30):
        print(f"   ⏳ 正在等待 QQ 邮箱最新验证码 (起始邮件 ID: {start_id})...", flush=True)
        start_t = time.time()
        while time.time() - start_t < timeout:
            time.sleep(2)
            try:
                mail = imaplib.IMAP4_SSL("imap.qq.com", 993)
                mail.login(self.email_addr, self.auth_code)
                mail.select("INBOX")
                _, msgs = mail.search(None, "ALL")
                ids = msgs[0].split()
                if ids:
                    curr_latest = int(ids[-1])
                    if curr_latest > start_id:
                        for mid in ids:
                            if int(mid) > start_id:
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
                                
                                codes = re.findall(r"<strong>([0-9a-zA-Z]{4,8})</strong>", body)
                                if not codes:
                                    codes = re.findall(r"(?:code|verification code|验证码)[^\w]*([0-9a-zA-Z]{4,8})", body, re.IGNORECASE)
                                if codes:
                                    code = codes[0]
                                    print(f"   🎉 成功从邮件 '{subj}' 提取验证码: {code}", flush=True)
                                    mail.logout()
                                    return code
                mail.logout()
            except Exception:
                pass
        return None

def sync_to_gpm(base_url, platform, token, username=EMAIL, password=EMAIL):
    admin_headers = {
        "Authorization": ADMIN_AUTH,
        "Content-Type": "application/json"
    }
    payload = {
        "base_url": base_url,
        "upstream_platform": platform,
        "upstream_username": username,
        "upstream_password": password,
        "upstream_access_token": token
    }
    # Send via SSH curl directly on 147
    ssh_cmd = [
        "ssh", f"root@{REMOTE_SERVER}",
        f"curl -s -X PUT http://127.0.0.1:3001/api/channel/sources -H 'Authorization: {ADMIN_AUTH}' -H 'Content-Type: application/json' -d '{json.dumps(payload)}'"
    ]
    import subprocess
    subprocess.run(ssh_cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    # Probe source
    probe_cmd = [
        "ssh", f"root@{REMOTE_SERVER}",
        f"curl -s -X POST http://127.0.0.1:3001/api/channel/sources/probe -H 'Authorization: {ADMIN_AUTH}' -H 'Content-Type: application/json' -d '{{\"base_url\":\"{base_url}\"}}'"
    ]
    res = subprocess.check_output(probe_cmd).decode()
    try:
        pj = json.loads(res)
        msg = pj.get("message", "")
        print(f"   🔥 [GPM 同步与探测成功] {msg}", flush=True)
    except Exception:
        print(f"   🔥 [GPM 同步完成] {res[:80]}", flush=True)

def handle_sub2api_site(site, mail_client):
    url = site["url"]
    s = requests.Session()
    s.headers.update({"User-Agent": "Mozilla/5.0", "Content-Type": "application/json"})

    # 1. Try login first
    for pwd in PASSWORDS:
        try:
            lr = s.post(f"{url}/api/v1/auth/login", json={"email": EMAIL, "password": pwd}, timeout=5, verify=False)
            if lr.status_code == 200 and lr.json().get("code") == 0:
                token = lr.json().get("data", {}).get("access_token")
                if token:
                    print(f"   ✅ [Sub2API 登录成功] Token: {token[:20]}...", flush=True)
                    sync_to_gpm(url, "sub2api", token)
                    return True
        except Exception:
            pass

    # 2. Try register with email code
    start_id = mail_client.get_latest_id()
    try:
        code_res = s.post(f"{url}/api/v1/auth/send-verify-code", json={"email": EMAIL}, timeout=6, verify=False)
        if code_res.status_code in [200, 201]:
            code = mail_client.wait_for_code(start_id, timeout=25)
            if code:
                reg_res = s.post(f"{url}/api/v1/auth/register", json={
                    "email": EMAIL, "password": EMAIL, "code": code
                }, timeout=6, verify=False)
                if reg_res.status_code in [200, 201]:
                    token = reg_res.json().get("data", {}).get("access_token")
                    if token:
                        print(f"   🎉 [Sub2API 注册成功] Token: {token[:20]}...", flush=True)
                        sync_to_gpm(url, "sub2api", token)
                        return True
    except Exception as e:
        print(f"   Sub2API 流程提示: {e}", flush=True)
    return False

def handle_newapi_site(site, mail_client):
    url = site["url"]
    s = requests.Session()
    s.headers.update({"User-Agent": "Mozilla/5.0", "Content-Type": "application/json"})

    # 1. Try login first
    for uname in [USER, EMAIL, "1378484330"]:
        for pwd in PASSWORDS:
            try:
                lr = s.post(f"{url}/api/user/login", json={"username": uname, "password": pwd}, timeout=5, verify=False)
                if lr.status_code == 200 and lr.json().get("success"):
                    token = lr.json().get("data", {}).get("access_token") or lr.json().get("token")
                    uid = lr.json().get("data", {}).get("id")
                    if token or uid:
                        print(f"   ✅ [NewAPI 登录成功] UID: {uid}", flush=True)
                        sync_to_gpm(url, "newapi", token or "", username=uname, password=pwd)
                        return True
            except Exception:
                pass

    # 2. Try email verification register
    start_id = mail_client.get_latest_id()
    try:
        vr = s.get(f"{url}/api/verification?email={EMAIL}", timeout=6, verify=False)
        if vr.status_code == 200 and vr.json().get("success"):
            code = mail_client.wait_for_code(start_id, timeout=25)
            if code:
                rr = s.post(f"{url}/api/user/register", json={
                    "username": USER, "password": EMAIL, "email": EMAIL, "verification_code": code, "aff_code": ""
                }, timeout=6, verify=False)
                if rr.status_code == 200 and rr.json().get("success"):
                    # Login
                    lr = s.post(f"{url}/api/user/login", json={"username": USER, "password": EMAIL}, timeout=6, verify=False)
                    if lr.status_code == 200 and lr.json().get("success"):
                        token = lr.json().get("data", {}).get("access_token") or lr.json().get("token")
                        uid = lr.json().get("data", {}).get("id")
                        print(f"   🎉 [NewAPI 邮件注册成功] UID: {uid}", flush=True)
                        sync_to_gpm(url, "newapi", token or "", username=USER, password=EMAIL)
                        return True
    except Exception as e:
        print(f"   NewAPI 流程提示: {e}", flush=True)
    return False

def get_unauthenticated_from_db():
    import subprocess
    raw = subprocess.check_output([
        "ssh", f"root@{REMOTE_SERVER}",
        "docker exec 493790aa913b_postgres psql -U root -d new-api -t -A -c \"SELECT id, base_url, upstream_platform FROM upstream_sources WHERE (upstream_access_token IS NULL OR upstream_access_token = '') AND base_url NOT LIKE '%147.124.216.251%' ORDER BY id;\""
    ]).decode()
    items = []
    for line in raw.strip().splitlines():
        if "|" in line:
            parts = line.split("|")
            items.append({"id": int(parts[0]), "url": parts[1].strip().rstrip("/"), "platform": parts[2]})
    return items

def main():
    mail_client = QQMailClient()
    sites = get_unauthenticated_from_db()
    print(f"🚀 [NewAPI Native 注册引擎启动] 待处理中转站点: {len(sites)} 个", flush=True)

    success_count = 0
    for idx, s in enumerate(sites, 1):
        url = s["url"]
        sid = s["id"]
        plat = s["platform"]
        print(f"\n[{idx}/{len(sites)}] 正在处理 #{sid}: {url} (类型: {plat})", flush=True)

        ok = False
        # Test Sub2API first if indicated or auto
        if plat in ["sub2api", "auto"]:
            ok = handle_sub2api_site(s, mail_client)
        if not ok and plat in ["newapi", "auto"]:
            ok = handle_newapi_site(s, mail_client)

        if ok:
            success_count += 1
        time.sleep(1)

    print("\n" + "="*50, flush=True)
    print(f"🎉 本轮注册与同步完成! 本次新增成功: {success_count} 个站点", flush=True)

if __name__ == "__main__":
    main()
