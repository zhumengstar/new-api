import asyncio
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
BASE_URL = "https://api-models.com"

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
        except Exception:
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

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0]
        
        # 1. 查找并点击 Send code 按钮
        send_btn = await page.query_selector('button:has-text("Send code"), button:has-text("Send"), button:has-text("获取验证码")')
        if not send_btn:
            print("❌ 未找到 Send code 按钮", flush=True)
            return
            
        print("Send code 按钮 disabled 状态:", await send_btn.is_disabled(), flush=True)
        sent_ts = time.time()
        await send_btn.click(force=True)
        print("🚀 已点击 Send code 按钮！等待邮件验证码...", flush=True)
        
        # 2. 检查邮件验证码
        code = get_latest_email_code(sent_ts, timeout=60)
        if not code:
            print("❌ 未收到验证码，抓取页面消息...", flush=True)
            msgs = await page.evaluate("() => Array.from(document.querySelectorAll('[role=\"alert\"], .toast, .arco-message, div[class*=\"toast\"], div[class*=\"message\"]')).map(e => e.innerText)")
            print("页面提示信息:", msgs, flush=True)
            await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/apimodels_send_error.png")
            return
            
        # 3. 填入验证码
        print(f"3. 填入验证码: {code}", flush=True)
        code_inp = await page.query_selector('input[placeholder*="Verification" i], input[placeholder*="验证码" i]')
        if code_inp:
            await code_inp.fill(code)
            print("验证码已填入", flush=True)
            
        await asyncio.sleep(2)
        
        # 4. 检查提交注册前是否需要再次通过 Turnstile
        token = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
        print("当前 Turnstile Token:", token[:20] if token else "EMPTY", flush=True)
        if not token:
            print("Turnstile Token 为空，重新点击通过...", flush=True)
            info = await page.evaluate("""() => {
                const resp = document.querySelector("[name=cf-turnstile-response]");
                return resp ? resp.parentElement.getBoundingClientRect() : null;
            }""")
            if info:
                await page.mouse.click(info["x"] + 30, info["y"] + 36)
                for _ in range(10):
                    await asyncio.sleep(1)
                    token = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
                    if token:
                        print(f"Turnstile 2 验证通过! Token: {token[:20]}...", flush=True)
                        break
                        
        # 5. 点击 Create account / 注册
        print("5. 点击 Create account...", flush=True)
        create_btn = await page.query_selector('button:has-text("Create account"), button:has-text("Sign up"), button:has-text("注册")')
        if create_btn:
            print("Create account 按钮 disabled:", await create_btn.is_disabled(), flush=True)
            await create_btn.click(force=True)
            print("🚀 已点击 Create account!", flush=True)
            
        await asyncio.sleep(6)
        print("当前页面 URL:", page.url, flush=True)
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/apimodels_after_submit.png")
        
        # 6. 如果跳转到了登录页或在登录页，执行登录
        if "sign-in" in page.url or "login" in page.url:
            print("进入登录页，执行登录...", flush=True)
            await page.wait_for_selector('input[name="username"]', timeout=10000)
            u_inp = await page.query_selector('input[name="username"]')
            await u_inp.fill(USERNAME)
            p_inp = await page.query_selector('input[name="password"]')
            await p_inp.fill(PASSWORD)
            
            # 登录页 Turnstile
            info = await page.evaluate("""() => {
                const resp = document.querySelector("[name=cf-turnstile-response]");
                return resp ? resp.parentElement.getBoundingClientRect() : null;
            }""")
            if info:
                print(f"点击登录 Turnstile: ({info['x']+30}, {info['y']+36})", flush=True)
                await page.mouse.click(info["x"] + 30, info["y"] + 36)
                for _ in range(10):
                    await asyncio.sleep(1)
                    t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
                    if t:
                        print("登录 Turnstile 通过!", flush=True)
                        break
                        
            login_btn = await page.query_selector('button:has-text("Sign in"), button:has-text("Log in"), button:has-text("登录")')
            if login_btn:
                await login_btn.click(force=True)
                await asyncio.sleep(6)
                print("登录后 URL:", page.url, flush=True)
                
        # 7. 提取 Key
        print("7. 提取 Live API Key...", flush=True)
        # 先直接调用 POST /api/token/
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
        
        tokens_res = await page.evaluate("""async () => {
            try {
                const res = await fetch('/api/token/?p=1&size=10');
                return await res.json();
            } catch(e) {
                return {error: e.toString()};
            }
        }""")
        print("Token 列表返回:", tokens_res, flush=True)
        
        token_id = None
        if tokens_res and isinstance(tokens_res.get("data"), dict):
            items = tokens_res["data"].get("items", [])
            if items:
                token_id = items[0].get("id")
        elif tokens_res and isinstance(tokens_res.get("data"), list) and tokens_res["data"]:
            token_id = tokens_res["data"][0].get("id")
            
        if token_id:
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
            print("明文 Key 获取返回:", key_res, flush=True)
            key = None
            if key_res and isinstance(key_res.get("data"), dict):
                key = key_res["data"].get("key")
            elif key_res and isinstance(key_res.get("data"), str):
                key = key_res.get("data")
                
            if key:
                print(f"🎉🎉🎉 {BASE_URL} 攻破成功! LIVE KEY: {key}", flush=True)
                test_cmd = f"curl -s -m 8 -H 'Authorization: Bearer {key}' {BASE_URL}/v1/models"
                test_run = subprocess.run(test_cmd, shell=True, capture_output=True, text=True)
                print(f"🧪 /v1/models 测试: {test_run.stdout[:150]}", flush=True)
                update_147_db(BASE_URL, key)
            else:
                print("未解析出 key", flush=True)
        else:
            print("未获取到 token_id", flush=True)

if __name__ == "__main__":
    asyncio.run(main())
