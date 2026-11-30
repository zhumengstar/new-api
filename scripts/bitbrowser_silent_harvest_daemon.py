#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
bitbrowser_silent_harvest_daemon.py
专用于 NewAPI / Sub2API 的比特浏览器自动化注册引擎（支持自动触发 Cloudflare Turnstile）

核心特性：
1. 界面上自动触发并完成 Cloudflare Turnstile 人机验证（支持显式注入渲染与真实鼠标点击复选框）；
2. 自动移除/关闭阻挡页面的公告弹窗（Modal / Overlay）；
3. 联动 QQ 邮箱 IMAP 自动拦截并填入 6 位验证码；
4. 注册并登录成功后，自动提取 Session / JWT Token；
5. 自动同步至 147 生产环境并调用 /api/channel/sources/sync_groups 配齐分组与 API Keys！
"""

import os
import sys
import re
import time
import json
import asyncio
import imaplib
import email
from email.header import decode_header
import requests
import subprocess
from playwright.async_api import async_playwright
import urllib.request
import ssl

ctx = ssl.create_default_context()
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE

BIT_API = "http://127.0.0.1:54345"
PROFILE_ID = "3728fc8c5fe54a25addb4166e77ae795"

REMOTE_SERVER = "147.124.216.251"
ADMIN_API = "http://127.0.0.1:3001"
ADMIN_AUTH = "Bearer eBHZOL73DWYkCQE7pD2ZsnYKoowxRA=="

EMAIL = "1378484330@qq.com"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
IMAP_AUTH_CODE = "yqiqcdcokvkujgbc"

UA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

def safe_decode(header_val):
    if not header_val: return ""
    try:
        parts = decode_header(header_val)
        res = []
        for val, enc in parts:
            if isinstance(val, bytes):
                try: res.append(val.decode(enc or "utf-8", errors="ignore"))
                except: res.append(val.decode("latin1", errors="ignore"))
            else: res.append(str(val))
        return " ".join(res)
    except: return str(header_val)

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
        except: return 0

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
                        if int(mid) <= start_id: break
                        _, data = mail.fetch(mid, "(RFC822)")
                        msg = email.message_from_bytes(data[0][1])
                        subj = safe_decode(msg.get("Subject", ""))
                        body = ""
                        if msg.is_multipart():
                            for part in msg.walk():
                                if part.get_content_type() in ["text/plain", "text/html"]:
                                    body += part.get_payload(decode=True).decode(errors="ignore")
                        else: body = msg.get_payload(decode=True).decode(errors="ignore")
                        codes = re.findall(r">\s*([0-9a-zA-Z]{4,8})\s*<", body) or \
                                re.findall(r"<strong>([0-9a-zA-Z]{4,8})</strong>", body) or \
                                re.findall(r"(?:code|verification|验证码)[^\w]*([0-9a-zA-Z]{4,8})", body, re.IGNORECASE)
                        if codes:
                            code = codes[0]
                            print(f"      🎉 [IMAP] 成功捕获验证码: '{subj}' -> {code}", flush=True)
                            mail.logout()
                            return code
                mail.logout()
            except: pass
        return None

def fetch_turnstile_site_key(base_url):
    """从站点的 /api/status 接口获取真实的 Turnstile sitekey"""
    try:
        req = urllib.request.Request(f"{base_url.rstrip('/')}/api/status", headers={"User-Agent": UA})
        with urllib.request.urlopen(req, timeout=4, context=ctx) as r:
            data = json.loads(r.read().decode())
            d = data.get("data", {})
            if d.get("turnstile_check") and d.get("turnstile_site_key"):
                return d.get("turnstile_site_key")
    except: pass
    return None

def get_browser_ws(mode="server"):
    """支持本地比特浏览器 (local) 或服务器模拟真实浏览器 (server)"""
    if mode == "server":
        try:
            r = requests.get("http://127.0.0.1:9222/json/version", timeout=4).json()
            ws = r.get("webSocketDebuggerUrl")
            if ws:
                print(f"🌐 [远程真实浏览器] 成功连接 147 模拟真实环境: {ws}", flush=True)
                return ws
        except Exception:
            pass
    # 回退或指定使用本地比特浏览器
    try:
        payload = {
            "id": PROFILE_ID,
            "args": [
                "--window-position=120,120",
                "--window-size=1280,820",
                "--disable-notifications"
            ]
        }
        r = requests.post(f"{BIT_API}/browser/open", json=payload, timeout=20).json()
        if r.get("success"):
            print("💻 [本地比特浏览器] 成功连接本地指纹环境", flush=True)
            return r["data"]["ws"]
    except Exception:
        pass
    raise RuntimeError("未检测到可用的真实浏览器环境 (服务器 9222 与本地 54345 均不可达)")

def close_bitbrowser():
    try:
        requests.post(f"{BIT_API}/browser/close", json={"id": PROFILE_ID}, timeout=10)
    except: pass

def sync_to_production(base_url, platform, token):
    payload = {
        "base_url": base_url,
        "upstream_platform": platform,
        "upstream_username": EMAIL,
        "upstream_password": PASSWORD,
        "upstream_access_token": token or ""
    }
    cmd = [
        "ssh", f"root@{REMOTE_SERVER}",
        f"curl -s -X PUT http://127.0.0.1:3001/api/channel/sources -H 'Authorization: {ADMIN_AUTH}' -H 'Content-Type: application/json' -d '{json.dumps(payload)}' && "
        f"curl -s -X POST http://127.0.0.1:3001/api/channel/sources/probe -H 'Authorization: {ADMIN_AUTH}' -H 'Content-Type: application/json' -d '{{\"base_url\":\"{base_url}\"}}' && "
        f"curl -s -X POST http://127.0.0.1:3001/api/channel/sources/sync_groups -H 'Authorization: {ADMIN_AUTH}' -H 'Content-Type: application/json' -d '{{\"base_url\":\"{base_url}\",\"auto_create_keys\":true}}'"
    ]
    try:
        out = subprocess.check_output(cmd, timeout=35).decode()
        print(f"      🔥 [生产集群落库 & 分组生成完成] {out[:120]}...", flush=True)
        return True
    except Exception as e:
        print(f"      ❌ 同步生产异常: {e}", flush=True)
        return False

async def trigger_and_solve_turnstile(page, site_key=None):
    """在界面上自动触发并完成 Cloudflare Turnstile 人机验证"""
    print("      🛡️ [Turnstile 引擎] 正在界面上自动触发人机验证...", flush=True)
    
    # 1. 如果已有 Turnstile iframe，直接点击其复选框
    for _ in range(3):
        frames = await page.query_selector_all('iframe[src*="challenges.cloudflare.com"], iframe[src*="turnstile"]')
        if frames:
            for f in frames:
                box = await f.bounding_box()
                if box and box["width"] > 0 and box["height"] > 0:
                    print(f"      🎯 发现 Turnstile 界面组件 ({box['width']}x{box['height']})，正在模拟点击复选框...", flush=True)
                    await page.mouse.move(box["x"] + 28, box["y"] + box["height"] / 2)
                    await page.mouse.down()
                    await asyncio.sleep(0.1)
                    await page.mouse.up()
                    await asyncio.sleep(2.5)
                    break
        await asyncio.sleep(1)

    # 2. 如果页面有 site_key 且尚未生成 token，使用 window.turnstile 显式挂载渲染并触发
    if site_key:
        await page.evaluate(f'''(sk) => {{
            if (!document.getElementById("cf-auto-mount-container")) {{
                let c = document.createElement("div");
                c.id = "cf-auto-mount-container";
                c.style.cssText = "position:fixed;bottom:20px;right:20px;z-index:999999;background:white;padding:5px;border-radius:4px;box-shadow:0 2px 10px rgba(0,0,0,0.2);";
                document.body.appendChild(c);
                if (window.turnstile && window.turnstile.render) {{
                    window.turnstile.render("#cf-auto-mount-container", {{
                        sitekey: sk,
                        callback: function(token) {{
                            window.__cf_turnstile_token = token;
                            let inps = document.querySelectorAll('input[name="cf-turnstile-response"]');
                            inps.forEach(i => i.value = token);
                        }}
                    }});
                }}
            }}
        }}''', site_key)
        await asyncio.sleep(2)
        # 点击新挂载的 iframe
        new_frames = await page.query_selector_all('#cf-auto-mount-container iframe')
        for f in new_frames:
            box = await f.bounding_box()
            if box:
                await page.mouse.click(box["x"] + 28, box["y"] + box["height"] / 2)
                await asyncio.sleep(2.5)

    # 3. 提取生成的 Token
    token = await page.evaluate('''() => {
        if (window.__cf_turnstile_token) return window.__cf_turnstile_token;
        if (window.turnstile && window.turnstile.getResponse) {
            let t = window.turnstile.getResponse();
            if (t) return t;
        }
        let inps = document.querySelectorAll('input[name="cf-turnstile-response"]');
        for (let i of inps) {
            if (i.value) return i.value;
        }
        return "";
    }''')
    if token:
        print(f"      ✅ [Turnstile 验证成功] 获得 Token: {token[:30]}...", flush=True)
    else:
        print("      ⚠️ Turnstile 暂未生成 Token (将继续尝试表单提交)", flush=True)
    return token

async def clean_modal_overlays(page):
    """自动移除阻挡画面的各类公告和模态遮罩"""
    await page.evaluate('''() => {
        document.querySelectorAll('.arco-modal-mask, .arco-modal-wrapper, [class*="modal-mask"], [role="dialog"]').forEach(m => {
            if (!m.querySelector('input[type="password"]')) {
                m.remove();
            }
        });
    }''')

async def harvest_one_site(page, interceptor, sid, url):
    print(f"\n=======================================================")
    print(f"🚀 开始处理站点 [{sid}]: {url}")
    print(f"=======================================================")

    site_key = fetch_turnstile_site_key(url)
    if site_key:
        print(f"   ℹ️ 识别到该站点开启了 Cloudflare Turnstile, SiteKey: {site_key}")

    reg_url = f"{url}/register"
    try:
        await page.goto(reg_url, wait_until="domcontentloaded", timeout=12000)
        await asyncio.sleep(2)
        await clean_modal_overlays(page)

        # 界面自动触发 Turnstile
        ts_token = await trigger_and_solve_turnstile(page, site_key)

        # 填入表单输入项
        await page.evaluate(f'''() => {{
            let uInp = document.querySelector('input[name="username"], input[placeholder*="用户名"], input[placeholder*="账号"]');
            if (uInp) {{ uInp.value = "{USERNAME}"; uInp.dispatchEvent(new Event('input', {{ bubbles: true }})); }}

            let eInp = document.querySelector('input[name="email"], input[type="email"], input[placeholder*="邮箱"], input[placeholder*="email"]');
            if (eInp) {{ eInp.value = "{EMAIL}"; eInp.dispatchEvent(new Event('input', {{ bubbles: true }})); }}

            let pInps = document.querySelectorAll('input[type="password"], input[name*="pass"], input[placeholder*="密码"]');
            pInps.forEach(p => {{
                p.value = "{PASSWORD}";
                p.dispatchEvent(new Event('input', {{ bubbles: true }}));
            }});

            let cb = document.querySelector('input[type="checkbox"]');
            if (cb) {{
                cb.checked = true;
                cb.dispatchEvent(new Event('change', {{ bubbles: true }}));
            }}
        }}''')

        # 检查是否需要并发送邮箱验证码
        start_id = interceptor.get_latest_id()
        send_btn = await page.query_selector('button:has-text("验证码"), button:has-text("获取"), button:has-text("发送")')
        if send_btn and await send_btn.is_visible():
            print("   ✉️ 点击界面上的“获取验证码”按钮...", flush=True)
            await send_btn.click()
            code = interceptor.wait_for_code(start_id, timeout=12)
            if code:
                await page.evaluate(f'''(c) => {{
                    let inp = document.querySelector('input[placeholder*="验证码"], input[name*="code"], input[name*="verify"]');
                    if (inp) {{
                        inp.value = c;
                        inp.dispatchEvent(new Event('input', {{ bubbles: true }}));
                    }}
                }}''', code)

        # 再次触发 Turnstile
        await trigger_and_solve_turnstile(page, site_key)

        # 点击注册提交按钮
        sub_btn = await page.query_selector('button[type="submit"], button:has-text("注册"), button:has-text("Sign up"), button:has-text("创建")')
        if sub_btn:
            print("   📝 点击界面上的“注册”按钮提交...", flush=True)
            await sub_btn.click()
            await asyncio.sleep(3)

        # 检查是否已注册，若提示已存在则前往登录页
        content = await page.content()
        if any(w in content for w in ["已经存在", "已存在", "已被", "already"]):
            print("   ℹ️ 账号已注册存在，正在前往登录页面...", flush=True)
            await page.goto(f"{url}/login", wait_until="domcontentloaded", timeout=10000)
            await asyncio.sleep(2)
            await clean_modal_overlays(page)
            await trigger_and_solve_turnstile(page, site_key)
            await page.evaluate(f'''() => {{
                let uInp = document.querySelector('input[name="username"], input[placeholder*="用户名"], input[placeholder*="账号"], input[placeholder*="邮箱"]');
                if (uInp) {{ uInp.value = "{USERNAME}"; uInp.dispatchEvent(new Event('input', {{ bubbles: true }})); }}
                let pInp = document.querySelector('input[type="password"]');
                if (pInp) {{ pInp.value = "{PASSWORD}"; pInp.dispatchEvent(new Event('input', {{ bubbles: true }})); }}
            }}''')
            l_btn = await page.query_selector('button[type="submit"], button:has-text("登录"), button:has-text("Login")')
            if l_btn:
                await l_btn.click()
                await asyncio.sleep(3)

        # 抓取凭证 (Cookie / Token)
        cookies = await page.context.cookies(url)
        jwt = next((c["value"] for c in cookies if "token" in c["name"].lower() or "session" in c["name"].lower()), None)
        token = jwt or await page.evaluate('''() => {
            for (let i = 0; i < localStorage.length; i++) {
                let v = localStorage.getItem(localStorage.key(i));
                if (typeof v === 'string' && (v.startsWith('eyJ') || v.startsWith('sk-'))) return v;
            }
            return null;
        }''')

        if token:
            print(f"   🎉 [成功捕获凭证] Token: {token[:25]}...", flush=True)
            sync_to_production(url, "newapi", token)
            return True
        else:
            print("   ⚠️ 界面未捕获到有效 Token", flush=True)
    except Exception as e:
        print(f"   ❌ 站点处理异常: {e}", flush=True)
    return False

def get_target_newapi_sites():
    """获取所有待注册的有效 NewAPI 站点"""
    raw = subprocess.check_output([
        "ssh", f"root@{REMOTE_SERVER}",
        "docker exec 493790aa913b_postgres psql -U newapi -d new-api -t -A -c \"SELECT id, base_url FROM upstream_sources WHERE (upstream_access_token IS NULL OR upstream_access_token = '') AND base_url IN ('https://91tokenai.top', 'https://api-models.com', 'https://api.zcapi.xyz', 'https://claudefoy.com', 'https://coai.fjk.qzz.io', 'https://foxrouter.org', 'https://gpt.teamsoclo.site', 'https://tk1688.com', 'https://tokenshengsheng.com', 'https://a6api.vip');\""
    ]).decode()
    rows = []
    for line in raw.strip().splitlines():
        if "|" in line:
            p = line.split("|")
            rows.append({"id": int(p[0]), "url": p[1].strip()})
    return rows

async def main():
    interceptor = IMAPCodeInterceptor()
    sites = get_target_newapi_sites()
    mode = "server" if "--local" not in sys.argv else "local"
    print(f"🚀 [真实浏览器自动化注册流水线启动 | 运行环境: {mode.upper()}] 待处理站点: {len(sites)} 个")

    ws_url = get_browser_ws(mode=mode)
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp(ws_url)
        ctx = browser.contexts[0]
        page = await ctx.new_page()

        success_count = 0
        for s in sites:
            ok = await harvest_one_site(page, interceptor, s["id"], s["url"])
            if ok: success_count += 1
            await asyncio.sleep(1)

        await page.close()
        print("\n" + "=" * 60)
        print(f"🎉 全部执行完毕! 成功注册并激活: {success_count} 个中转站点")
        print("=" * 60)

    if mode == "local":
        close_bitbrowser()

if __name__ == "__main__":
    import traceback
    try:
        asyncio.run(main())
    except KeyboardInterrupt:
        close_bitbrowser()
    except Exception as e:
        print("FATAL ERROR IN MAIN:")
        traceback.print_exc()
        close_bitbrowser()
