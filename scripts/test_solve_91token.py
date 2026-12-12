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
    print(f"⏳ [QQ IMAP] 等待接收验证码 (发信时间基准: {int(sent_after_ts)})...")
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
                        # 获取邮件时间
                        date_str = msg.get("Date")
                        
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
                                
                        # 查找 6 位数字验证码
                        matches = re.findall(r'\b(\d{6})\b', body)
                        if matches:
                            code = matches[0]
                            print(f"🎉 [QQ IMAP] 提取到最新验证码: {code} (来源主题: {msg.get('Subject')})")
                            # 标记为已读
                            mail.store(m_id, '+FLAGS', '\\Seen')
                            mail.logout()
                            return code
            mail.logout()
        except Exception as e:
            # print("IMAP check error:", e)
            pass
    return None

async def solve_91token():
    print("=== 开始攻破 https://91tokenai.top ===")
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        await page.goto("https://91tokenai.top/sign-up", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        print("Page URL:", page.url)
        
        # 逐字输入 username
        user_inp = await page.wait_for_selector('input[name="username"]', timeout=5000)
        await user_inp.click()
        await page.keyboard.type(USERNAME, delay=30)
        print("Typed username:", USERNAME)
        
        # 逐字输入 password
        pwd_inp = await page.wait_for_selector('input[name="password"]', timeout=5000)
        await pwd_inp.click()
        await page.keyboard.type(PASSWORD, delay=30)
        print("Typed password")
        
        # 逐字输入 confirmPassword
        cpwd_inp = await page.wait_for_selector('input[name="confirmPassword"]', timeout=5000)
        await cpwd_inp.click()
        await page.keyboard.type(PASSWORD, delay=30)
        print("Typed confirm password")
        
        # 逐字输入 email
        email_inp = await page.wait_for_selector('input[name="email"]', timeout=5000)
        await email_inp.click()
        await page.keyboard.type(EMAIL, delay=30)
        print("Typed email:", EMAIL)
        
        # 勾选 checkbox
        cbs = await page.query_selector_all('input[type="checkbox"]')
        for cb in cbs:
            if not await cb.is_checked():
                await cb.click(force=True)
                print("Checked terms checkbox")

        await asyncio.sleep(1)
        
        # 处理第 1 个 Turnstile (验证发信)
        print("检查 Turnstile 状态...")
        for frame in page.frames:
            if "challenges.cloudflare.com" in frame.url:
                try:
                    cbox = await frame.query_selector('input[type="checkbox"], #challenge-stage, .ctp-checkbox-label')
                    if cbox:
                        print("Clicking Turnstile checkbox in frame...")
                        await cbox.click()
                except Exception:
                    pass

        # 检查 Send code 按钮状态
        send_btn = None
        for _ in range(15):
            btns = await page.query_selector_all('button')
            for b in btns:
                txt = (await b.inner_text()).strip()
                if any(k in txt.lower() for k in ["send code", "send", "获取验证码", "发送"]):
                    send_btn = b
                    dis = await b.is_disabled()
                    print(f"Send button found: '{txt}', disabled={dis}")
                    if not dis:
                        break
            if send_btn and not await send_btn.is_disabled():
                break
            await asyncio.sleep(1)

        sent_ts = time.time()
        if send_btn and not await send_btn.is_disabled():
            print("🚀 点击 'Send code' 按钮...")
            await send_btn.click()
        else:
            print("⚠️ Send code 仍为 disabled，尝试 force click...")
            if send_btn:
                await send_btn.click(force=True)
                
        await asyncio.sleep(2)
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/91token_after_send.png")
        
        # 获取邮件验证码
        code = get_latest_email_code(sent_ts, timeout=45)
        if not code:
            print("❌ 未获取到验证码，检查是否有报错提示")
            # 打印页面上的 toast 或 alert
            alerts = await page.query_selector_all('[role="alert"], .toast, .arco-message')
            for a in alerts:
                print("Page message:", await a.inner_text())
            await page.close()
            return
            
        print(f"填入验证码 {code}...")
        code_inp = await page.query_selector('input[placeholder*="Verification" i], input[placeholder*="验证码" i]')
        if code_inp:
            await code_inp.click()
            await page.keyboard.type(code, delay=30)
            
        await asyncio.sleep(1)
        
        # 处理第 2 个 Turnstile
        for frame in page.frames:
            if "challenges.cloudflare.com" in frame.url:
                try:
                    cbox = await frame.query_selector('input[type="checkbox"], #challenge-stage, .ctp-checkbox-label')
                    if cbox:
                        await cbox.click()
                except Exception:
                    pass
                    
        await asyncio.sleep(2)
        
        # 点击 Create account / 注册 按钮
        reg_btn = await page.query_selector('button:has-text("Create account"), button:has-text("Sign up"), button:has-text("注册")')
        if reg_btn:
            print("🚀 点击 Create account / 注册...")
            await reg_btn.click(force=True)
            await asyncio.sleep(5)
            
        print("URL after register:", page.url)
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/91token_after_register.png")
        
        # 检查是否成功登录并进入
        await page.close()

if __name__ == "__main__":
    asyncio.run(solve_91token())
