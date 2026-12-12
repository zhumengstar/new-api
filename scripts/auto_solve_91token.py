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
BASE_URL = "https://91tokenai.top"

def get_latest_email_code(sent_after_ts, timeout=60):
    print(f"⏳ [QQ IMAP] 等待接收验证码 (发信时间基准: {int(sent_after_ts)})...", flush=True)
    start = time.time()
    while time.time() - start < timeout:
        time.sleep(3)
        try:
            mail = imaplib.IMAP4_SSL(IMAP_SERVER, 993)
            mail.login(IMAP_USER, IMAP_PASS)
            mail.select("INBOX")
            # 搜索未读邮件，如果没有未读则搜索所有邮件
            status, messages = mail.search(None, "UNSEEN")
            mail_ids = messages[0].split()
            if not mail_ids:
                status, messages = mail.search(None, "ALL")
                mail_ids = messages[0].split()
            
            for m_id in reversed(mail_ids[-5:]):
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
                                
                        matches = re.findall(r'\b(\d{6})\b', body)
                        if matches:
                            code = matches[0]
                            print(f"🎉 [QQ IMAP] 成功提取到验证码: {code} (来自主题: {msg.get('Subject')})", flush=True)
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
    print(f"✅ 147 Database Successfully UPDATED with LIVE API KEY for {base_url}!", flush=True)

async def solve_91token():
    print(f"=== 开始全自动化攻破并注册 {BASE_URL} ===", flush=True)
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        await page.goto(f"{BASE_URL}/sign-up", wait_until="domcontentloaded")
        await asyncio.sleep(3)
        print("Page URL:", page.url, flush=True)
        
        # 1. 逐字输入各输入框
        print("1. 逐字键入用户名、密码、邮箱...", flush=True)
        user_inp = await page.wait_for_selector('input[name="username"]', timeout=5000)
        await user_inp.click()
        await page.keyboard.type(USERNAME, delay=20)
        
        pwd_inp = await page.wait_for_selector('input[name="password"]', timeout=5000)
        await pwd_inp.click()
        await page.keyboard.type(PASSWORD, delay=20)
        
        cpwd_inp = await page.wait_for_selector('input[name="confirmPassword"]', timeout=5000)
        await cpwd_inp.click()
        await page.keyboard.type(PASSWORD, delay=20)
        
        email_inp = await page.wait_for_selector('input[name="email"]', timeout=5000)
        await email_inp.click()
        await page.keyboard.type(EMAIL, delay=20)
        
        # 勾选条款 checkbox
        cbs = await page.query_selector_all('input[type="checkbox"]')
        for cb in cbs:
            try:
                if not await cb.is_checked():
                    await cb.click(force=True)
            except Exception:
                pass
                
        await asyncio.sleep(2)
        
        # 2. 点击 Turnstile 1
        print("2. 自动定位并点击 Turnstile 1...", flush=True)
        for f in page.frames:
            if "challenges.cloudflare.com" in f.url:
                try:
                    el = await f.frame_element()
                    box = await el.bounding_box()
                    if box and box['y'] < 920: # 第一个 Turnstile
                        print(f"Clicking Turnstile 1 at x={box['x']+30}, y={box['y']+32}", flush=True)
                        await page.mouse.click(box['x']+30, box['y']+32)
                        break
                except Exception as e:
                    print("Turnstile 1 click err:", e, flush=True)
                    
        # 等待 Turnstile 1 验证通过
        print("3. 等待 Turnstile 1 生成响应 Token...", flush=True)
        for i in range(15):
            vals = await page.evaluate("() => Array.from(document.querySelectorAll('[name=\"cf-turnstile-response\"]')).map(e => e.value)")
            if vals and vals[0]:
                print(f"✅ Turnstile 1 已通过: {vals[0][:20]}...", flush=True)
                break
            await asyncio.sleep(1)
            
        # 4. 点击 Send code
        print("4. 检查并点击 Send code 按钮...", flush=True)
        send_btn = await page.query_selector('button:has-text("Send code"), button:has-text("Send"), button:has-text("获取验证码")')
        if send_btn:
            is_dis = await send_btn.is_disabled()
            print(f"Send code disabled: {is_dis}", flush=True)
            sent_ts = time.time()
            await send_btn.click(force=True)
            print("🚀 已点击 Send code!", flush=True)
            await asyncio.sleep(2)
        else:
            print("❌ 未找到 Send code 按钮!", flush=True)
            await page.close()
            return
            
        # 5. 监听 QQ IMAP 提取验证码
        code = get_latest_email_code(sent_ts, timeout=50)
        if not code:
            print("❌ 未在规定时间内获取到邮件验证码", flush=True)
            await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/91token_failed_code.png")
            await page.close()
            return
            
        # 6. 填入验证码
        print(f"5. 逐字填入验证码 {code}...", flush=True)
        code_inp = await page.query_selector('input[placeholder*="Verification" i], input[placeholder*="验证码" i]')
        if code_inp:
            await code_inp.click()
            await page.keyboard.type(code, delay=20)
            
        await asyncio.sleep(2)
        
        # 7. 点击 Turnstile 2
        print("6. 自动定位并点击 Turnstile 2...", flush=True)
        for f in page.frames:
            if "challenges.cloudflare.com" in f.url:
                try:
                    el = await f.frame_element()
                    box = await el.bounding_box()
                    if box and box['y'] >= 920: # 第二个 Turnstile
                        print(f"Clicking Turnstile 2 at x={box['x']+30}, y={box['y']+32}", flush=True)
                        await page.mouse.click(box['x']+30, box['y']+32)
                        break
                except Exception as e:
                    print("Turnstile 2 click err:", e, flush=True)
                    
        # 等待 Turnstile 2 验证通过
        print("7. 等待 Turnstile 2 生成响应 Token...", flush=True)
        for i in range(15):
            vals = await page.evaluate("() => Array.from(document.querySelectorAll('[name=\"cf-turnstile-response\"]')).map(e => e.value)")
            if len(vals) > 1 and vals[1]:
                print(f"✅ Turnstile 2 已通过: {vals[1][:20]}...", flush=True)
                break
            await asyncio.sleep(1)
            
        # 8. 点击 Create account / 注册
        print("8. 提交注册...", flush=True)
        reg_btn = await page.query_selector('button:has-text("Create account"), button:has-text("Sign up"), button:has-text("注册")')
        if reg_btn:
            await reg_btn.click(force=True)
            print("🚀 已点击 Create account!", flush=True)
            await asyncio.sleep(5)
            
        print("URL after registration:", page.url, flush=True)
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/91token_reg_success.png")
        
        # 9. 检查并获取 API Key
        # 如果已经自动登录，进入 /tokens 或者调用 in-browser fetch 创建 token
        print("9. 尝试创建 Token 并获取完整 Live Key...", flush=True)
        token_res = await page.evaluate("""async () => {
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
        print("Create Token response:", token_res, flush=True)
        
        # 获取 token 列表
        tokens_list = await page.evaluate("""async () => {
            try {
                const res = await fetch('/api/token/?p=1&size=10');
                return await res.json();
            } catch(e) {
                return {error: e.toString()};
            }
        }""")
        print("Tokens list response:", tokens_list, flush=True)
        
        token_id = None
        if tokens_list and isinstance(tokens_list.get("data"), dict):
            items = tokens_list["data"].get("items", [])
            if items:
                token_id = items[0].get("id")
        elif tokens_list and isinstance(tokens_list.get("data"), list):
            if tokens_list["data"]:
                token_id = tokens_list["data"][0].get("id")
                
        if token_id:
            print(f"Found Token ID: {token_id}, calling POST /api/token/{token_id}/key to get unmasked key...", flush=True)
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
            print("Key response:", key_res, flush=True)
            full_key = None
            if key_res and isinstance(key_res.get("data"), dict):
                full_key = key_res["data"].get("key")
            elif key_res and isinstance(key_res.get("data"), str):
                full_key = key_res.get("data")
                
            if full_key:
                print(f"🎉🎉🎉 SUCCESS! LIVE API KEY: {full_key}", flush=True)
                update_147_db(BASE_URL, full_key)
            else:
                print("⚠️ Failed to parse full key from response", flush=True)
        else:
            print("⚠️ No token ID found", flush=True)
            
        await page.close()

if __name__ == "__main__":
    asyncio.run(solve_91token())
