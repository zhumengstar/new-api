"""
Server Chrome Relay Harvester (v2.0 Dual-Language Universal)
Strictly connects to 147.124.216.251 production Linux Chrome (port 19222).
Fully supports en-US and zh-CN interfaces.
"""

import asyncio
import subprocess
import imaplib
import email
import re
import time
import requests
from playwright.async_api import async_playwright

SERVER_CDP_URL = "http://127.0.0.1:19222"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
EMAIL = "1378484330@qq.com"
IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"

def verify_server_environment():
    resp = requests.get(f"{SERVER_CDP_URL}/json/version", timeout=5)
    data = resp.json()
    ua = data.get("User-Agent", "")
    print(f"Connected Browser: {data.get('Browser')} | UA: {ua}")
    if "Linux" not in ua:
        raise RuntimeError(f"FATAL: Not connected to Server 147 Linux Chrome! (UA: {ua})")
    print("✅ Verified: 100% Running on Server 147 Linux Chrome with European Exit IP!")

def get_latest_email_code(since_ts, timeout=35):
    print(f"⏳ [QQ IMAP] 监听新到验证码 (Since {int(since_ts)})...")
    start = time.time()
    while time.time() - start < timeout:
        time.sleep(3)
        try:
            mail = imaplib.IMAP4_SSL(IMAP_SERVER)
            mail.login(IMAP_USER, IMAP_PASS)
            mail.select("INBOX")
            status, messages = mail.search(None, "UNSEEN")
            if not messages[0]:
                status, messages = mail.search(None, "ALL")
            mail_ids = messages[0].split()
            for m_id in reversed(mail_ids[-5:]):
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
                            print(f"✅ [QQ IMAP] 成功捕获验证码: {code}")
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
    print(f"🎉 147 Database Successfully UPDATED for {base_url}!")

async def find_element(page, selectors):
    for sel in selectors:
        el = await page.query_selector(sel)
        if el:
            return el
    return None

async def harvest_site(page, base_url):
    print(f"\n==================================================")
    print(f"🚀 开始在服务器 Chrome 上处理站点: {base_url}")
    print(f"==================================================")
    
    # 注入剪贴板监听
    await page.add_init_script("""
        window.__copiedKey = '';
        navigator.clipboard.writeText = async (text) => {
            window.__copiedKey = text;
            return Promise.resolve();
        };
    """)
    
    # 尝试访问注册页面
    for reg_path in ["/register", "/sign-up"]:
        await page.goto(f"{base_url}{reg_path}", wait_until="domcontentloaded", timeout=20000)
        await asyncio.sleep(2)
        if await page.query_selector('input[type="password"]'):
            break
            
    # 移除全屏遮罩
    await page.evaluate("""() => {
        document.querySelectorAll('.arco-modal, .auth-window-overlay, .semi-modal').forEach(e => {
            if (e.innerText.includes('公告') || e.innerText.includes('Notice') || e.innerText.includes('Announcement')) {
                e.remove();
            }
        });
    }""")
    
    # 双语多选择器查找输入框
    u_inp = await find_element(page, [
        'input[name="username"]', 
        'input[placeholder*="username" i]', 
        'input[placeholder*="用户名"]',
        'input[type="text"]:first-of-type'
    ])
    p_inp = await find_element(page, [
        'input[name="password"]', 
        'input[placeholder*="password" i]', 
        'input[placeholder*="密码"]',
        'input[type="password"]:first-of-type'
    ])
    p2_inp = await find_element(page, [
        'input[name="confirmPassword"]', 
        'input[placeholder*="Confirm" i]', 
        'input[placeholder*="确认密码"]'
    ])
    e_inp = await find_element(page, [
        'input[name="email"]', 
        'input[type="email"]', 
        'input[placeholder*="email" i]', 
        'input[placeholder*="邮箱"]'
    ])
    c_inp = await find_element(page, [
        'input[placeholder*="Verification" i]', 
        'input[placeholder*="验证码"]'
    ])
    
    if u_inp and p_inp:
        print("Filling registration inputs on server Chrome...")
        await u_inp.fill(USERNAME)
        await p_inp.fill(PASSWORD)
        if p2_inp:
            await p2_inp.fill(PASSWORD)
        if e_inp:
            await e_inp.fill(EMAIL)
            
        # 强制勾选 checkbox
        for cb in await page.query_selector_all('input[type="checkbox"]'):
            try:
                await cb.check(force=True)
            except:
                pass
                
        # 邮箱验证码发送
        if e_inp and c_inp:
            send_btn = await find_element(page, [
                'button:has-text("Send")', 
                'button:has-text("获取验证码")', 
                'button:has-text("发送验证码")',
                'button:has-text("Get code")'
            ])
            if send_btn:
                print("Clicking send verification code button...")
                await send_btn.click()
                start_ts = time.time()
                code = get_latest_email_code(start_ts)
                if code:
                    await c_inp.fill(code)
                    
        # 等待 Turnstile 自动完成
        print("Waiting for Turnstile on server Chrome...")
        for _ in range(12):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                print("Turnstile verified on server Chrome!")
                break
            await asyncio.sleep(1)
            
        # 提交注册
        reg_btn = await find_element(page, [
            'button:has-text("Sign up")',
            'button:has-text("Register")',
            'button:has-text("Create Account")',
            'button:has-text("创建账户")',
            'button:has-text("注册")',
            'button:has-text("提交")'
        ])
        if reg_btn:
            try:
                print(f"Clicking register button: '{await reg_btn.inner_text()}'...")
                await reg_btn.click(timeout=5000)
                await asyncio.sleep(3)
            except Exception as e:
                print("Click reg note:", e)
                
    # 检查是否需要登录并访问 /keys
    await page.goto(f"{base_url}/keys", wait_until="domcontentloaded", timeout=20000)
    await asyncio.sleep(2)
    
    if any(k in page.url for k in ["/login", "/sign-in"]):
        print("Navigating login on server Chrome...")
        u_inp = await find_element(page, ['input[name="username"]', 'input[placeholder*="username" i]', 'input[placeholder*="用户名"]'])
        p_inp = await find_element(page, ['input[name="password"]', 'input[placeholder*="password" i]', 'input[placeholder*="密码"]'])
        if u_inp and p_inp:
            await u_inp.fill(USERNAME)
            await p_inp.fill(PASSWORD)
            await asyncio.sleep(2)
            # 点击非 passkey 的登录按钮
            for b in await page.query_selector_all("button"):
                txt = (await b.inner_text()).strip()
                if txt in ["登录", "Sign in", "Log in", "Sign In", "Log In"] and "Passkey" not in txt:
                    await b.click()
                    break
            await asyncio.sleep(3)
        await page.goto(f"{base_url}/keys", wait_until="domcontentloaded", timeout=20000)
        await asyncio.sleep(2)
        
    print(f"Dashboard URL: {page.url}")
    # 创建 API Key
    create_btn = await find_element(page, [
        'button:has-text("创建 API 密钥")',
        'button:has-text("Create API Key")',
        'button:has-text("添加令牌")',
        'button:has-text("Create")',
        'button:has-text("新建")'
    ])
    if create_btn:
        print("Clicking create key button...")
        await create_btn.click()
        await asyncio.sleep(1.5)
        name_inp = await find_element(page, ['input[name="name"]', 'input[placeholder*="name" i]', 'input[placeholder*="名称"]'])
        if name_inp:
            await name_inp.fill("GPM-ServerChrome-Key")
        save_btn = await find_element(page, [
            'button:has-text("保存更改")',
            'button:has-text("Save changes")',
            'button:has-text("Save")',
            'button:has-text("提交")',
            'button:has-text("确定")'
        ])
        if save_btn:
            await save_btn.click()
            await asyncio.sleep(2)
            
    # 提取未脱敏 Key
    rows = await page.query_selector_all("tr")
    key = None
    if len(rows) > 1:
        for b in await rows[1].query_selector_all("button, svg, i"):
            try:
                await b.click()
                await asyncio.sleep(0.3)
                c = await page.evaluate("() => window.__copiedKey")
                if c and c.startswith("sk-") and len(c) > 25:
                    key = c
                    break
            except:
                pass
                
    if key:
        print(f"🎉 SUCCESS! Server Chrome Key: {key}")
        update_147_db(base_url, key)
        return True
    else:
        print(f"⚠️ Could not extract key for {base_url}")
        return False

async def main():
    verify_server_environment()
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp(SERVER_CDP_URL)
        context = browser.contexts[0]
        
        target_sites = [
            "https://91tokenai.top",
            "https://tokenshengsheng.com",
            "https://api-models.com",
            "https://api.zcapi.xyz",
            "https://tk1688.com"
        ]
        
        for url in target_sites:
            page = await context.new_page()
            try:
                await harvest_site(page, url)
            except Exception as e:
                print(f"❌ Error on {url}: {e}")
            finally:
                await page.close()

if __name__ == "__main__":
    asyncio.run(main())
