import asyncio
import time
import re
import imaplib
import email
import subprocess
from email.utils import parsedate_to_datetime
from playwright.async_api import async_playwright

USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
EMAIL = "1378484330@qq.com"
IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"
BASE_URL = "https://tk1688.com"

def get_latest_email_code(sent_after_ts, timeout=60):
    print(f"⏳ [QQ IMAP] 等待接收 tk1688 验证码 (发信基准: {int(sent_after_ts)})...", flush=True)
    start = time.time()
    while time.time() - start < timeout:
        time.sleep(3)
        try:
            mail = imaplib.IMAP4_SSL(IMAP_SERVER, 993)
            mail.login(IMAP_USER, IMAP_PASS)
            mail.select("INBOX")
            status, messages = mail.search(None, "ALL")
            mail_ids = messages[0].split()
            
            for m_id in reversed(mail_ids[-5:]):
                status, data = mail.fetch(m_id, "(RFC822)")
                for part in data:
                    if isinstance(part, tuple):
                        msg = email.message_from_bytes(part[1])
                        date_str = msg.get("Date")
                        msg_time = 0
                        if date_str:
                            try:
                                dt = parsedate_to_datetime(date_str)
                                msg_time = dt.timestamp()
                            except Exception:
                                pass
                                
                        subject = str(msg.get("Subject", ""))
                        sender = str(msg.get("From", ""))
                        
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
                        is_relevant = ("tk1688" in subject.lower() or "tk1688" in sender.lower() or "词元" in subject or "verification" in subject.lower())
                        if matches and (msg_time >= sent_after_ts - 30 or is_relevant):
                            for code in matches:
                                if any(c.isdigit() for c in code) and not code.lower() in ["strong", "margin", "border", "family", "weight", "center"]:
                                    print(f"🎉 [QQ IMAP] 提取到验证码: {code} (主题: {subject}, 时间: {date_str})", flush=True)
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
        
        # 1. 点击 Send code 按钮
        btn = await page.query_selector("button:has-text(\"Send code\")")
        print("Send code disabled:", await btn.is_disabled(), flush=True)
        sent_ts = time.time()
        await btn.click(force=True)
        print("🚀 已点击 Send code 按钮！等待接收验证码...", flush=True)
        
        # 2. 等待验证码
        code = get_latest_email_code(sent_ts, timeout=60)
        if not code:
            print("❌ 未收到验证码，抓取页面消息:", flush=True)
            msgs = await page.evaluate("() => Array.from(document.querySelectorAll('[role=alert], .toast, .arco-message, div[class*=toast]')).map(e => e.innerText)")
            print(msgs, flush=True)
            return
            
        # 3. 填入验证码
        print(f"3. 填入验证码: {code}", flush=True)
        code_inp = await page.query_selector('input[placeholder*="Verification" i]')
        if code_inp:
            await code_inp.click()
            await page.keyboard.insert_text(code)
            await page.keyboard.press("Space")
            await page.keyboard.press("Backspace")
            
        await asyncio.sleep(2)
        
        # 4. Turnstile 2 再次检查
        token2 = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
        if not token2:
            print("4. Turnstile 2 需要点击...", flush=True)
            info = await page.evaluate("""() => {
                const resp = document.querySelector("[name=cf-turnstile-response]");
                return resp ? resp.parentElement.getBoundingClientRect() : null;
            }""")
            if info:
                await page.mouse.click(info["x"] + 30, info["y"] + 36)
                for _ in range(15):
                    await asyncio.sleep(1)
                    t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
                    if t:
                        print(f"✅ Turnstile 2 通过! Token: {t[:20]}...", flush=True)
                        break
                        
        # 5. 提交注册
        print("5. 提交注册表单...", flush=True)
        reg_btn = await page.query_selector('button[type="submit"], button:has-text("Create account")')
        print("Create account 按钮 disabled:", await reg_btn.is_disabled(), flush=True)
        await reg_btn.click(force=True)
        print("🚀 已点击 Create account!", flush=True)
        
        await asyncio.sleep(6)
        print("注册后 URL:", page.url, flush=True)
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/tk1688_after_reg.png")
        
        # 6. 登录处理
        jwt_token = None
        if "sign-in" in page.url or "login" in page.url:
            print("6. 处于登录页面，执行精准登录...", flush=True)
            await page.wait_for_selector('input[name="username"]', timeout=15000)
            u_inp = await page.query_selector('input[name="username"]')
            await u_inp.click()
            await page.keyboard.insert_text(USERNAME)
            await page.keyboard.press("Space")
            await page.keyboard.press("Backspace")
            
            p_inp = await page.query_selector('input[name="password"]')
            await p_inp.click()
            await page.keyboard.insert_text(PASSWORD)
            await page.keyboard.press("Space")
            await page.keyboard.press("Backspace")
            
            # 点击登录 Turnstile
            info = await page.evaluate("""() => {
                const resp = document.querySelector("[name=cf-turnstile-response]");
                return resp ? resp.parentElement.getBoundingClientRect() : null;
            }""")
            if info:
                print("点击登录 Turnstile...", flush=True)
                await page.mouse.click(info["x"] + 30, info["y"] + 36)
                
            login_ts_token = None
            for _ in range(15):
                await asyncio.sleep(1)
                t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
                if t:
                    login_ts_token = t
                    print(f"✅ 登录 Turnstile 通过! Token: {t[:20]}...", flush=True)
                    break
                    
            if login_ts_token:
                print(f"调用 /api/user/login?turnstile= 登录...", flush=True)
                login_res = await page.evaluate(f"""async () => {{
                    try {{
                        const res = await fetch("/api/user/login?turnstile={login_ts_token}", {{
                            method: "POST",
                            headers: {{"Content-Type": "application/json"}},
                            body: JSON.stringify({{
                                username: "{USERNAME}",
                                password: "{PASSWORD}"
                            }})
                        }});
                        return await res.json();
                    }} catch(e) {{
                        return {{error: e.toString()}};
                    }}
                }}""")
                print("登录 API 结果:", login_res, flush=True)
                if login_res and isinstance(login_res.get("data"), dict):
                    jwt_token = login_res["data"].get("access_token")
                    
        # 7. 创建 Token 并提取 Key
        print(f"7. 创建 Token 并起获 Key (JWT: {jwt_token[:15] if jwt_token else 'Cookie session'})...", flush=True)
        auth_hdr = f"Bearer {jwt_token}" if jwt_token else ""
        create_res = await page.evaluate(f"""async () => {{
            try {{
                const headers = {{"Content-Type": "application/json"}};
                if ("{auth_hdr}") headers["Authorization"] = "{auth_hdr}";
                const res = await fetch("/api/token/", {{
                    method: "POST",
                    headers: headers,
                    body: JSON.stringify({{
                        name: "Auto-GPM-Muling",
                        remain_quota: -1,
                        expired_time: -1,
                        unlimited_quota: true
                    }})
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("创建 Token 返回:", create_res, flush=True)
        
        tokens_res = await page.evaluate(f"""async () => {{
            try {{
                const headers = {{}};
                if ("{auth_hdr}") headers["Authorization"] = "{auth_hdr}";
                const res = await fetch("/api/token/?p=1&size=10", {{headers}});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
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
                    const headers = {{}};
                    if ("{auth_hdr}") headers["Authorization"] = "{auth_hdr}";
                    const res = await fetch("/api/token/{token_id}/key", {{
                        method: "POST",
                        headers: headers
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
                print(f"🎉🎉🎉 {BASE_URL} 攻破成功! 成功获取 LIVE KEY: {key}", flush=True)
                test_cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "curl -s -m 8 -H \\"Authorization: Bearer {key}\\" {BASE_URL}/v1/models"'
                test_run = subprocess.run(test_cmd, shell=True, capture_output=True, text=True)
                print(f"🧪 /v1/models on 147: {test_run.stdout[:200]}", flush=True)
                update_147_db(BASE_URL, key)

if __name__ == "__main__":
    asyncio.run(main())
