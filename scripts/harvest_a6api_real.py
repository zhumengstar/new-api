import asyncio
import subprocess
import imaplib
import email
import re
import time
import base64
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

def get_email_code(timeout=35):
    print("⏳ [QQ IMAP] 监听 a6api 新邮件验证码...")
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
                                print(f"🎉 [QQ IMAP] 收到 a6api 验证码: {code}")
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
        
        # 拦截响应捕获 token
        token_captured = []
        async def on_resp(resp):
            if "api" in resp.url:
                try:
                    data = await resp.json()
                    if data.get("success") and "data" in data:
                        tok = data["data"].get("token") or data["data"].get("access_token")
                        if tok:
                            print(f"🔥 INTERCEPTED TOKEN: {tok}")
                            token_captured.append(tok)
                except:
                    pass
        page.on("response", on_resp)
        
        print("1. 访问 https://a6api.vip/login ...")
        await page.goto(f"{BASE_URL}/login", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 打印当前所有输入框
        inputs = await page.query_selector_all("input")
        print(f"Inputs count: {len(inputs)}")
        
        # 首先尝试登录：查找登录界面的三个输入框
        u_login = await page.query_selector('input[placeholder*="用户名或邮箱"]')
        p_login = await page.query_selector('input[placeholder*="请输入密码"]')
        c_login = await page.query_selector('input[placeholder*="图形验证码"]')
        
        if u_login and p_login and c_login:
            print("尝试在页面解析 SVG 图形验证码并登录...")
            # 查找验证码图片
            img_el = await page.query_selector('img[src*="data:image"], svg')
            captcha_code = ""
            if img_el:
                src = await img_el.get_attribute("src")
                if src and "base64," in src:
                    svg_text = base64.b64decode(src.split("base64,")[1]).decode("utf-8", errors="ignore")
                    chars = re.findall(r'>([a-zA-Z0-9])</text>', svg_text)
                    captcha_code = "".join(chars)
                    print(f"Decoded SVG Captcha: {captcha_code}")
                    
            await u_login.fill(EMAIL)
            await p_login.fill(PASSWORD)
            await c_login.fill(captcha_code)
            
            # 点击登录
            login_btn = await page.query_selector('button:has-text("登录"), button:has-text("Log in")')
            if login_btn:
                await login_btn.click(force=True)
                await asyncio.sleep(3)
                
        # 检查是否成功
        if token_captured:
            print("Login SUCCESS via intercepted token!")
            update_147_db(BASE_URL, token_captured[0])
            await page.close()
            return
            
        # 若未成功，尝试注册
        print("登录未命中，尝试进行注册...")
        u_reg = await page.query_selector('input[placeholder*="请输入用户名"]')
        e_reg = await page.query_selector('input[placeholder*="请输入邮箱地址"]')
        p_reg = await page.query_selector('input[placeholder*="至少包含 6 位字符"]')
        c_reg = await page.query_selector('input[placeholder*="输入 6 位验证码"]')
        
        if u_reg and e_reg and p_reg and c_reg:
            print("填写注册表单...")
            await u_reg.fill(USERNAME)
            await e_reg.fill(EMAIL)
            await p_reg.fill(PASSWORD)
            
            # 点击发送验证码按钮
            send_btn = await page.query_selector('button:has-text("获取验证码"), button:has-text("发送")')
            if send_btn:
                print("点击获取验证码按钮...")
                await send_btn.click(force=True)
                code = get_email_code()
                if code:
                    await c_reg.fill(code)
                    # 点击注册按钮
                    reg_btn = await page.query_selector('button:has-text("注册"), button:has-text("Sign Up")')
                    if reg_btn:
                        await reg_btn.click(force=True)
                        await asyncio.sleep(4)
                        
        # 再次检查是否有 token
        if token_captured:
            print("Registered and acquired token!")
            update_147_db(BASE_URL, token_captured[0])
            
        await page.close()

if __name__ == "__main__":
    asyncio.run(run())
