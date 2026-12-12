import asyncio
import sys
import time
import re
import imaplib
import email
import subprocess
from playwright.async_api import async_playwright

USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
EMAIL = "1378484330@qq.com"
IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"

def get_latest_email_code(sent_after_ts, timeout=60):
    print(f"⏳ [QQ IMAP] 等待接收验证码 (发信基准: {int(sent_after_ts)})...", flush=True)
    start = time.time()
    while time.time() - start < timeout:
        time.sleep(3)
        try:
            mail = imaplib.IMAP4_SSL(IMAP_SERVER, 993)
            mail.login(IMAP_USER, IMAP_PASS)
            mail.select("INBOX")
            status, messages = mail.search(None, "ALL")
            mail_ids = messages[0].split()
            
            for m_id in reversed(mail_ids[-6:]):
                status, data = mail.fetch(m_id, "(RFC822)")
                for part in data:
                    if isinstance(part, tuple):
                        msg = email.message_from_bytes(part[1])
                        # 检查邮件日期/时间
                        body = ""
                        if msg.is_multipart():
                            for p in msg.walk():
                                if p.get_content_type() in ["text/plain", "text/html"]:
                                    payload = p.get_payload(decode=True)
                                    if payload:
                                        body += payload.decode("utf-8", errors="ignore")
                        else:
                            payload = msg.get_payload(decode=True)
                            if payload:
                                body = payload.decode("utf-8", errors="ignore")
                                
                        matches = re.findall(r'(\b[a-zA-Z0-9]{6}\b)', body)
                        if matches:
                            for code in matches:
                                if any(c.isdigit() for c in code) and not code.lower() in ["strong", "margin", "border", "family", "weight"]:
                                    print(f"🎉 [QQ IMAP] 成功提取到验证码: {code} (来源主题: {msg.get('Subject')})", flush=True)
                                    mail.store(m_id, '+FLAGS', '\\Seen')
                                    mail.logout()
                                    return code
            mail.logout()
        except Exception as e:
            pass
    return None

def update_147_db(base_url, key):
    sql = f"""
    UPDATE upstream_sources 
    SET 
        upstream_access_token = '{key}',
        upstream_balance = 0.0,
        upstream_platform = 'newapi',
        upstream_username = '{USERNAME}',
        upstream_password = '{PASSWORD}',
        upstream_groups = '["default"]',
        upstream_updated_at = extract(epoch from now())::bigint
    WHERE base_url = '{base_url}';
    """
    cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
    subprocess.run(cmd, shell=True, check=True)
    print(f"✅ 147 Database Successfully UPDATED for {base_url} with Live Key: {key}", flush=True)

async def fast_type(page, selector, text):
    el = await page.wait_for_selector(selector, timeout=15000)
    await el.click()
    await page.keyboard.press("Control+A")
    await page.keyboard.press("Backspace")
    await page.keyboard.insert_text(text)
    await page.keyboard.press("Space")
    await page.keyboard.press("Backspace")

async def solve_turnstile_if_present(page, max_retries=15):
    print("🔍 检查 Turnstile 验证码状态...", flush=True)
    tframes = [f for f in page.frames if "challenges.cloudflare.com" in f.url]
    if tframes:
        print(f"发现 Turnstile 跨域 frame ({len(tframes)} 个)，尝试点击...", flush=True)
        for f in tframes:
            try:
                el = await f.frame_element()
                box = await el.bounding_box()
                if box and box['width'] > 0 and box['height'] > 0:
                    cx = box['x'] + 30
                    cy = box['y'] + 32
                    print(f"👉 物理坐标模拟点击 Turnstile: ({cx}, {cy})", flush=True)
                    await page.mouse.click(cx, cy)
            except Exception as e:
                pass
    else:
        # 尝试通过父容器定位
        try:
            parent = await page.query_selector('[name="cf-turnstile-response"]')
            if parent:
                box = await parent.bounding_box()
                if box:
                    print(f"👉 通过 response 元素点击: ({box['x']+30}, {box['y']+32})", flush=True)
                    await page.mouse.click(box['x']+30, box['y']+32)
        except Exception:
            pass

    # 轮询等待 token
    for i in range(max_retries):
        await asyncio.sleep(1)
        token = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
        if token:
            print(f"✅ Turnstile 成功通过! Token: {token[:20]}...", flush=True)
            return token
    print("⚠️ Turnstile 等待超时或未生成 token", flush=True)
    return None

async def extract_and_save_key(page, base_url):
    print(f"🔑 正在起获 {base_url} 的 Live API Key...", flush=True)
    await asyncio.sleep(2)
    # 尝试直接通过前端 REST API 创建并提取
    # 1. POST /api/token/
    create_res = await page.evaluate("""async () => {
        try {
            const res = await fetch('/api/token/', {
                method: 'POST',
                headers: {'Content-Type': 'application/json'},
                body: JSON.stringify({
                    name: 'Auto-GPM-Muling',
                    remain_quota: -1,
                    expired_time: -1,
                    unlimited_quota: true
                })
            });
            return await res.json();
        } catch(e) {
            return {error: e.toString()};
        }
    }""")
    print("创建 Token 返回:", create_res, flush=True)
    
    # 2. 查询 token 列表
    tokens_res = await page.evaluate("""async () => {
        try {
            const res = await fetch('/api/token/?p=1&size=10');
            return await res.json();
        } catch(e) {
            return {error: e.toString()};
        }
    }""")
    print("查询 Token 列表返回:", tokens_res, flush=True)
    
    token_id = None
    if tokens_res and isinstance(tokens_res.get("data"), dict):
        items = tokens_res["data"].get("items", [])
        if items:
            token_id = items[0].get("id")
    elif tokens_res and isinstance(tokens_res.get("data"), list) and tokens_res["data"]:
        token_id = tokens_res["data"][0].get("id")
        
    if token_id:
        # 3. 获取明文 unmasked key
        key_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch('/api/token/{token_id}/key', {{
                    method: 'POST'
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("起获明文 Key 返回:", key_res, flush=True)
        key = None
        if key_res and isinstance(key_res.get("data"), dict):
            key = key_res["data"].get("key")
        elif key_res and isinstance(key_res.get("data"), str):
            key = key_res.get("data")
            
        if key:
            print(f"🎉 成功起获完整 Live API Key: {key}", flush=True)
            # 校验 key
            test_cmd = f"curl -s -m 8 -H 'Authorization: Bearer {key}' {base_url}/v1/models"
            test_run = subprocess.run(test_cmd, shell=True, capture_output=True, text=True)
            print(f"🧪 /v1/models 测试: {test_run.stdout[:150]}", flush=True)
            update_147_db(base_url, key)
            return key
    print("❌ 未能直接通过 API 提取到 Token，将尝试 UI 操作或检查登录状态", flush=True)
    return None

async def conquer_api_models():
    base_url = "https://api-models.com"
    print(f"\n==========================================")
    print(f"🚀 开始攻破目标: {base_url}")
    print(f"==========================================", flush=True)
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0] if context.pages else await context.new_page()
        
        # 监听控制台和网络
        captured_jwt = {}
        async def on_response(resp):
            if "/api/user/login" in resp.url or "/api/user/register" in resp.url:
                try:
                    data = await resp.json()
                    print(f"⚡ [AUTH API RESP]: {resp.url} -> {data}", flush=True)
                except Exception:
                    pass
        page.on("response", on_response)
        
        await page.goto(f"{base_url}/sign-up", wait_until="domcontentloaded")
        await page.wait_for_selector('input[name="username"]', timeout=20000)
        
        print("1. 快速填写表单字段 (React state 触发模式)...", flush=True)
        await fast_type(page, 'input[name="username"]', USERNAME)
        await fast_type(page, 'input[name="password"]', PASSWORD)
        await fast_type(page, 'input[name="confirmPassword"]', PASSWORD)
        await fast_type(page, 'input[name="email"]', EMAIL)
        
        # 勾选条款 checkbox
        await page.evaluate("""() => {
            const cb = document.querySelector('[role="checkbox"]');
            if (cb && cb.getAttribute('aria-checked') !== 'true') {
                cb.click();
            }
        }""")
        print("服务协议 checkbox 已勾选", flush=True)
        await asyncio.sleep(1)
        
        # 2. 点击 Turnstile 1 (发信用)
        print("2. 触发发信用 Turnstile 验证...", flush=True)
        await solve_turnstile_if_present(page, max_retries=15)
        
        # 3. 检查 Send code 按钮状态
        send_btn = await page.query_selector('button:has-text("Send code"), button:has-text("Send"), button:has-text("获取验证码")')
        is_disabled = await send_btn.is_disabled()
        print(f"Send code 按钮 disabled: {is_disabled}", flush=True)
        
        sent_ts = time.time()
        await send_btn.click(force=True)
        print("🚀 已点击 Send code 按钮，等待短信/邮件调度...", flush=True)
        await asyncio.sleep(2)
        
        # 4. 获取 QQ 邮箱验证码
        code = get_latest_email_code(sent_ts, timeout=50)
        if not code:
            print("❌ 邮箱未收到验证码，抓取页面 alert/toast 消息...", flush=True)
            msgs = await page.evaluate("() => Array.from(document.querySelectorAll('[role=\"alert\"], .toast, .arco-message, div[class*=\"toast\"], div[class*=\"message\"]')).map(e => e.innerText)")
            print("页面提示信息:", msgs, flush=True)
            await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/apimodels_send_error.png")
            return
            
        # 5. 填入验证码
        print(f"5. 填入验证码: {code}", flush=True)
        code_sel = 'input[placeholder*="Verification" i], input[placeholder*="验证码" i], input[name*="code" i]'
        await fast_type(page, code_sel, code)
        await asyncio.sleep(1)
        
        # 6. Turnstile 2 再次检查（发信后 token 可能已被消耗，需要再次点击通过）
        print("6. 检查/触发注册提交 Turnstile 验证...", flush=True)
        # 检查当前 token 是否还有效
        curr_token = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
        if not curr_token:
            print("Turnstile token 已重置，重新点击通过...", flush=True)
            await solve_turnstile_if_present(page, max_retries=15)
            
        # 7. 提交注册
        print("7. 提交注册表单...", flush=True)
        reg_btn = await page.query_selector('button:has-text("Create account"), button:has-text("Sign up"), button:has-text("注册")')
        if reg_btn:
            await reg_btn.click(force=True)
            print("🚀 已点击 Create account!", flush=True)
            await asyncio.sleep(5)
            
        print("注册后页面 URL:", page.url, flush=True)
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/apimodels_after_signup.png")
        
        # 检查是否跳转或仍在登录页
        if "sign-in" in page.url or "login" in page.url:
            print("跳转到了登录页面，执行登录...", flush=True)
            await page.wait_for_selector('input[name="username"]', timeout=10000)
            await fast_type(page, 'input[name="username"]', USERNAME)
            await fast_type(page, 'input[name="password"]', PASSWORD)
            await solve_turnstile_if_present(page, max_retries=15)
            login_btn = await page.query_selector('button:has-text("Sign in"), button:has-text("Log in"), button:has-text("登录")')
            if login_btn:
                await login_btn.click(force=True)
                await asyncio.sleep(5)
                
        # 8. 起获 Key
        key = await extract_and_save_key(page, base_url)
        if not key:
            # 尝试访问 /console 或 /dashboard/overview
            print("尝试导航到控制台并起获 Key...", flush=True)
            await page.goto(f"{base_url}/console", wait_until="networkidle")
            await extract_and_save_key(page, base_url)

if __name__ == "__main__":
    asyncio.run(conquer_api_models())
