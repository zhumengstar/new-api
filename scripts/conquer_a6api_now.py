import asyncio
import subprocess
import imaplib
import email
import re
import time
import sys
from playwright.async_api import async_playwright

sys.stdout.reconfigure(line_buffering=True)

BASE_URL = "https://a6api.vip"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
EMAIL = "1378484330@qq.com"
IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"
SERVER_CDP = "http://127.0.0.1:19222"

def get_email_code(timeout=40):
    print("⏳ [QQ IMAP] 正在监听 a6api 最新验证码...")
    start = time.time()
    while time.time() - start < timeout:
        time.sleep(3)
        try:
            mail = imaplib.IMAP4_SSL(IMAP_SERVER)
            mail.login(IMAP_USER, IMAP_PASS)
            mail.select("INBOX")
            status, messages = mail.search(None, "UNSEEN")
            if messages[0]:
                for m_id in messages[0].split():
                    status, data = mail.fetch(m_id, "(RFC822)")
                    for part in data:
                        if isinstance(part, tuple):
                            msg = email.message_from_bytes(part[1])
                            body = ""
                            if msg.is_multipart():
                                for p in msg.walk():
                                    if p.get_content_type() in ["text/plain", "text/html"]:
                                        body += str(p.get_payload(decode=True))
                            else:
                                body = str(msg.get_payload(decode=True))
                            match = re.search(r'\b(\d{6})\b', body)
                            if match:
                                code = match.group(1)
                                print(f"🎉 [QQ IMAP] 成功捕获 a6api 验证码: {code}")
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
        upstream_groups = '["default"]',
        upstream_updated_at = extract(epoch from now())::bigint
    WHERE base_url = '{base_url}';
    """
    cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
    subprocess.run(cmd, shell=True, check=True)
    print(f"✅ 147 Database Successfully UPDATED for {base_url}!")

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp(SERVER_CDP)
        page = await browser.contexts[0].new_page()
        
        token_captured = []
        async def on_resp(resp):
            if "api" in resp.url:
                try:
                    data = await resp.json()
                    if data.get("success") and "data" in data:
                        tok = data["data"].get("token") or data["data"].get("access_token")
                        if tok:
                            print(f"🔥 INTERCEPTED a6api TOKEN: {tok}")
                            token_captured.append(tok)
                except:
                    pass
        page.on("response", on_resp)
        
        print("1. 访问 https://a6api.vip/login ...")
        await page.goto(f"{BASE_URL}/login", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        inputs = await page.query_selector_all("input")
        print(f"Inputs found: {len(inputs)}")
        
        # 填入注册区域 inputs[7], inputs[8], inputs[10]
        print("2. 填入注册输入框...")
        await inputs[7].fill(USERNAME)
        await inputs[8].fill(EMAIL)
        await inputs[10].fill(PASSWORD)
        
        # 点击获取验证码按钮：一般紧邻 inputs[9] 或者是发送按钮
        send_btn = await page.evaluate_handle('el => el.parentElement.querySelector("button") || el.closest("div").querySelector("button")', inputs[9])
        if not send_btn:
            send_btn = await page.query_selector('button:has-text("Send"), button:has-text("Get"), button:has-text("获取验证码")')
            
        print("3. 点击发送验证码按钮...")
        await send_btn.click(force=True)
        
        # 收取验证码
        code = get_email_code()
        if code:
            await inputs[9].fill(code)
            print(f"4. 填入验证码 {code}，准备点击注册...")
            
            # 点击注册按钮
            reg_btn = await page.query_selector('button:has-text("Sign up"), button:has-text("Sign Up"), button:has-text("Register"), button:has-text("注册")')
            if reg_btn:
                print(f"点击注册按钮: {await reg_btn.inner_text()}")
                await reg_btn.click(force=True)
                await asyncio.sleep(4)
                
        if token_captured:
            print("🎉 a6api 注册并获取 Token 成功!")
            update_147_db(BASE_URL, token_captured[0])
        else:
            print("Checking cookies and localStorage...")
            cookies = await browser.contexts[0].cookies()
            tok_c = [c['value'] for c in cookies if 'token' in c['name'].lower() or 'session' in c['name'].lower()]
            if tok_c:
                print("Captured Session Cookie:", tok_c[0])
                update_147_db(BASE_URL, tok_c[0])
                
        await page.close()

if __name__ == "__main__":
    asyncio.run(run())
