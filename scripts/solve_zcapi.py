import asyncio
import sys
import time
import re
import imaplib
import email
import subprocess
from playwright.async_api import async_playwright

sys.stdout.reconfigure(line_buffering=True)

USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
EMAIL = "1378484330@qq.com"
IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"
BASE_URL = "https://api.zcapi.xyz"

def get_latest_email_code(sent_after_ts, timeout=60):
    print(f"⏳ [QQ IMAP] 等待接收验证码 (发信基准: {int(sent_after_ts)})...")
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
                            # 过滤掉常见英文单词，提取最像验证码的 token
                            for code in matches:
                                if any(c.isdigit() for c in code) and not code.lower() in ["strong", "margin", "border"]:
                                    print(f"🎉 [QQ IMAP] 成功提取到验证码: {code} (来源主题: {msg.get('Subject')})")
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
    print(f"✅ 147 Database Successfully UPDATED for {base_url} with Live Key!")

async def solve_zcapi():
    print(f"=== 开始执行 {BASE_URL} 自动化攻破 ===")
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0] if context.pages else await context.new_page()
        
        print(f"1. 导航到 {BASE_URL}/sign-up...")
        await page.goto(f"{BASE_URL}/sign-up", wait_until="domcontentloaded")
        
        # 等待 React 渲染
        await page.wait_for_selector('input[name="username"]', timeout=15000)
        print("表单已就绪，正在输入各字段...")
        
        # 逐字输入
        await page.focus('input[name="username"]')
        await page.keyboard.type(USERNAME, delay=15)
        
        await page.focus('input[name="password"]')
        await page.keyboard.type(PASSWORD, delay=15)
        
        await page.focus('input[name="confirmPassword"]')
        await page.keyboard.type(PASSWORD, delay=15)
        
        await page.focus('input[name="email"]')
        await page.keyboard.type(EMAIL, delay=15)
        
        await asyncio.sleep(2)
        
        # 2. 定位并点击 Turnstile
        print("2. 正在定位 Turnstile iframe...")
        turnstile_frames = [f for f in page.frames if "challenges.cloudflare.com" in f.url]
        print(f"发现 Turnstile 框架数量: {len(turnstile_frames)}")
        
        for f in turnstile_frames:
            try:
                el = await f.frame_element()
                box = await el.bounding_box()
                if box:
                    print(f"点击 Turnstile 复选框: ({box['x']+30}, {box['y']+32})")
                    await page.mouse.click(box['x']+30, box['y']+32)
                    break
            except Exception as e:
                print("点击异常:", e)
                
        # 3. 等待 Turnstile 响应
        print("3. 等待 Turnstile 验证通过...")
        t_token = ""
        for _ in range(12):
            t_token = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t_token:
                print(f"✅ Turnstile 已通过! Token: {t_token[:20]}...")
                break
            await asyncio.sleep(1)
            
        # 4. 点击 Send code
        send_btn = await page.query_selector('button:has-text("Send code"), button:has-text("Send"), button:has-text("获取验证码")')
        if not send_btn:
            print("❌ 未找到 Send code 按钮")
            return
            
        print(f"Send code 按钮 disabled: {await send_btn.is_disabled()}")
        sent_ts = time.time()
        await send_btn.click(force=True)
        print("🚀 已点击 Send code 按钮，等待发信...")
        await asyncio.sleep(3)
        
        # 5. 监听邮件验证码
        code = get_latest_email_code(sent_ts, timeout=50)
        if not code:
            print("❌ 邮箱未收到验证码，检查页面提示信息:")
            msgs = await page.query_selector_all('[role="alert"], .toast, .arco-message, div[class*="toast"]')
            for m in msgs:
                print("页面消息:", await m.inner_text())
            await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/zcapi_failed.png")
            return
            
        # 6. 输入验证码
        print(f"6. 输入验证码 {code}...")
        code_inp = await page.query_selector('input[placeholder*="Verification" i], input[placeholder*="验证码" i]')
        if code_inp:
            await code_inp.focus()
            await page.keyboard.type(code, delay=20)
            
        await asyncio.sleep(2)
        
        # 7. 点击 Create account
        print("7. 点击 Create account 提交注册...")
        reg_btn = await page.query_selector('button:has-text("Create account"), button:has-text("Sign up"), button:has-text("注册")')
        if reg_btn:
            await reg_btn.click(force=True)
            print("🚀 已点击 Create account!")
            await asyncio.sleep(6)
            
        print("注册后 URL:", page.url)
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/zcapi_registered.png")
        
        # 8. 创建 Token 并获取 Key
        print("8. 创建 Token 并提取 unmasked key...")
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
        print("Create Token 结果:", token_res)
        
        tokens_list = await page.evaluate("""async () => {
            try {
                const res = await fetch('/api/token/?p=1&size=10');
                return await res.json();
            } catch(e) {
                return {error: e.toString()};
            }
        }""")
        print("Tokens 列表结果:", tokens_list)
        
        token_id = None
        if tokens_list and isinstance(tokens_list.get("data"), dict):
            items = tokens_list["data"].get("items", [])
            if items:
                token_id = items[0].get("id")
        elif tokens_list and isinstance(tokens_list.get("data"), list) and tokens_list["data"]:
            token_id = tokens_list["data"][0].get("id")
            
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
            print("Key 获取结果:", key_res)
            full_key = None
            if key_res and isinstance(key_res.get("data"), dict):
                full_key = key_res["data"].get("key")
            elif key_res and isinstance(key_res.get("data"), str):
                full_key = key_res.get("data")
                
            if full_key:
                print(f"🎉🎉🎉 {BASE_URL} 成功攻破获取到 LIVE KEY: {full_key}")
                update_147_db(BASE_URL, full_key)
            else:
                print("未能解析出完整 key")
        else:
            print("未能获取到 Token ID")

if __name__ == "__main__":
    asyncio.run(solve_zcapi())
