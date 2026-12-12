import asyncio
import subprocess
import imaplib
import email
import re
import time
from playwright.async_api import async_playwright

BASE_URL = "https://91tokenai.top"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
EMAIL = "1378484330@qq.com"
IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"

def get_email_code(since_ts):
    print("⏳ 监听 QQ 邮箱验证码...")
    for _ in range(15):
        time.sleep(3)
        try:
            mail = imaplib.IMAP4_SSL(IMAP_SERVER)
            mail.login(IMAP_USER, IMAP_PASS)
            mail.select("INBOX")
            status, messages = mail.search(None, "UNSEEN")
            if not messages[0]:
                status, messages = mail.search(None, "ALL")
            mail_ids = messages[0].split()
            for m_id in reversed(mail_ids[-10:]):
                status, data = mail.fetch(m_id, "(RFC822)")
                for response_part in data:
                    if isinstance(response_part, tuple):
                        msg = email.message_from_bytes(response_part[1])
                        body = ""
                        if msg.is_multipart():
                            for part in msg.walk():
                                if part.get_content_type() in ["text/plain", "text/html"]:
                                    body += str(part.get_payload(decode=True))
                        else:
                            body = str(msg.get_payload(decode=True))
                        match = re.search(r'\b(\d{6})\b', body)
                        if match:
                            code = match.group(1)
                            print(f"✅ 抓取到 91token 验证码: {code}")
                            mail.logout()
                            return code
            mail.logout()
        except Exception as e:
            print("IMAP polling error:", e)
    return None

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        ctx = browser.contexts[0]
        page = next((pg for pg in ctx.pages if "91token" in pg.url), None)
        if not page:
            page = await ctx.new_page()
            await page.goto(f"{BASE_URL}/sign-up", wait_until="domcontentloaded")
            
        print("Page URL:", page.url)
        # 1. 填入表单
        await page.fill('input[name="username"]', USERNAME)
        await page.fill('input[name="password"]', PASSWORD)
        await page.fill('input[name="confirmPassword"]', PASSWORD)
        await page.fill('input[name="email"]', EMAIL)
        
        # 2. 点击“获取验证码”按钮
        send_btn = await page.query_selector('button:has-text("获取验证码"), button:has-text("发送验证码"), button:has-text("发送")')
        if not send_btn:
            # 找验证码 input 旁边的 button
            code_inp = await page.query_selector('input[placeholder="验证码"]')
            if code_inp:
                send_btn = await page.evaluate_handle('el => el.parentElement.querySelector("button") || el.closest("div").querySelector("button")', code_inp)
                
        if send_btn:
            print("Clicking send verify code...")
            await send_btn.click()
            await asyncio.sleep(2)
            
        # 3. 接收邮件
        start_ts = time.time()
        code = get_email_code(start_ts)
        if code:
            code_inp = await page.query_selector('input[placeholder="验证码"]')
            if code_inp:
                await code_inp.fill(code)
                print("Filled code:", code)
                
        # 4. 点击注册/创建账户
        reg_btn = await page.query_selector('button:has-text("创建账户"), button:has-text("注册"), button:has-text("提交")')
        if reg_btn:
            print("Clicking register...")
            await reg_btn.click()
            await asyncio.sleep(4)
            
        # 5. 导航到 /keys 生成密钥
        await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        if "/sign-in" in page.url or "/login" in page.url:
            await page.fill('input[name="username"]', USERNAME)
            await page.fill('input[name="password"]', PASSWORD)
            await asyncio.sleep(2)
            l_btn = await page.query_selector('button:has-text("登录"), button:has-text("Sign in")')
            if l_btn:
                await l_btn.click()
                await asyncio.sleep(3)
            await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
            await asyncio.sleep(2)
            
        create_btn = await page.query_selector('button:has-text("创建 API 密钥"), button:has-text("添加令牌"), button:has-text("新建")')
        if create_btn:
            await create_btn.click()
            await asyncio.sleep(1.5)
            name_inp = await page.query_selector('input[name="name"], input[placeholder*="名称"]')
            if name_inp:
                await name_inp.fill("GPM-Muling-Exclusive")
            save_btn = await page.query_selector('button:has-text("保存更改"), button:has-text("提交"), button:has-text("确定")')
            if save_btn:
                await save_btn.click()
                await asyncio.sleep(3)
                
        # 复制密钥
        await page.evaluate("""() => {
            window.__copiedText = '';
            navigator.clipboard.writeText = async (text) => {
                window.__copiedText = text;
                return Promise.resolve();
            };
        }""")
        
        rows = await page.query_selector_all("tr")
        key = None
        if len(rows) > 1:
            for b in await rows[1].query_selector_all("button, svg, i"):
                try:
                    await b.click()
                    await asyncio.sleep(0.3)
                    c = await page.evaluate("() => window.__copiedText")
                    if c and c.startswith("sk-") and len(c) > 25:
                        key = c
                        break
                except:
                    pass
                    
        print(f"🎉 FINAL KEY FOR 91TOKEN: {key}")
        if key:
            sql = f"""
            UPDATE upstream_sources 
            SET 
                upstream_access_token = '{key}',
                upstream_balance = 0.0,
                upstream_platform = 'newapi',
                upstream_groups = '["default"]',
                upstream_updated_at = extract(epoch from now())::bigint
            WHERE base_url = '{BASE_URL}';
            """
            cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
            subprocess.run(cmd, shell=True, check=True)
            print("✅ 147 Database UPDATED for 91tokenai.top!")

asyncio.run(run())
