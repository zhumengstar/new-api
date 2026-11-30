import asyncio
import imaplib
import email
import re
import time
import json
import subprocess
import urllib3
from playwright.async_api import async_playwright

urllib3.disable_warnings()

USERNAME = "u1378484330"
EMAIL = "1378484330@qq.com"
PASSWORDS = ["1378484330@qq.com", "zgh19951110.", "12345678"]
DEFAULT_PWD = "1378484330@qq.com"

IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"

SITES = [
    "https://688821.xyz",
    "https://api.aliuapi.top",
    "https://azemm.cc",
    "https://fuckoai.trade",
    "https://guangying.store",
    "https://kitool.ai",
    "https://llxzz.store",
    "https://oobb.ai",
    "https://web.ymocode.com"
]

def update_db(base_url, key, balance=0.0, groups=None):
    groups_json = json.dumps(groups or ["default"])
    clean_url = base_url.rstrip("/")
    sql = f"""
    UPDATE upstream_sources 
    SET 
        upstream_access_token = '{key}',
        upstream_balance = {balance},
        upstream_username = '{EMAIL}',
        upstream_groups = '{groups_json}',
        upstream_updated_at = extract(epoch from now())::bigint
    WHERE base_url LIKE '{clean_url}%';
    """
    cmd = ["docker", "exec", "493790aa913b_postgres", "psql", "-U", "root", "-d", "new-api", "-c", sql]
    subprocess.run(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    print(f"✅ [DB UPDATED] {clean_url} -> Key: {key[:14]}... Balance: {balance}", flush=True)

def get_email_code(sent_after_ts, timeout=45):
    print(f"⏳ [QQ IMAP] 等待接收验证码 (基准: {int(sent_after_ts)})...", flush=True)
    start = time.time()
    while time.time() - start < timeout:
        time.sleep(3)
        try:
            mail = imaplib.IMAP4_SSL(IMAP_SERVER, 993)
            mail.login(IMAP_USER, IMAP_PASS)
            mail.select("INBOX")
            status, messages = mail.search(None, "UNSEEN")
            mail_ids = messages[0].split()
            if not mail_ids:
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
                        
                        m_date = email.utils.parsedate_to_datetime(msg["Date"]).timestamp() if msg["Date"] else 0
                        if m_date >= sent_after_ts - 30:
                            codes = re.findall(r"\b(\d{6})\b", body)
                            if codes:
                                print(f"🎉 [QQ IMAP] 提取到验证码: {codes[0]}", flush=True)
                                mail.logout()
                                return codes[0]
            mail.logout()
        except Exception as e:
            print(f"  [IMAP ERR] {e}", flush=True)
    return None

async def handle_turnstile(page):
    try:
        # Check for turnstile iframe or container
        ts_frames = [f for f in page.frames if "challenges.cloudflare.com" in f.url or "turnstile" in f.url]
        if ts_frames:
            print("  [Turnstile] 检测到 Cloudflare Turnstile 验证码，尝试触发...", flush=True)
            for f in ts_frames:
                box = await f.query_selector("input[type=checkbox]") or await f.query_selector(".ctp-checkbox-label")
                if box:
                    await box.click()
                    await asyncio.sleep(2)
        # Check main page
        ts_elem = await page.query_selector(".cf-turnstile") or await page.query_selector("iframe[src*='challenges.cloudflare.com']")
        if ts_elem:
            box = await ts_elem.bounding_box()
            if box:
                await page.mouse.click(box["x"] + box["width"]/2, box["y"] + box["height"]/2)
                await asyncio.sleep(2)
    except Exception as e:
        pass

async def process_site(context, site_url):
    print(f"\n=======================================================", flush=True)
    print(f"🚀 [START] 处理站点: {site_url}", flush=True)
    page = await context.new_page()
    
    # Listen to responses to capture JWT / Token
    captured_tokens = []
    page.on("response", lambda res: asyncio.create_task(inspect_response(res, captured_tokens)))

    try:
        # 1. 访问首页
        await page.goto(site_url, timeout=15000, wait_until="domcontentloaded")
        await asyncio.sleep(3)
        await handle_turnstile(page)
        
        title = await page.title()
        url = page.url
        print(f"  [PAGE LOAD] title='{title}', current_url='{url}'", flush=True)

        # 检查是否已经是已登录状态
        logged_in = await check_if_logged_in(page)
        
        # 2. 如果未登录，尝试去登录页
        if not logged_in:
            if "/login" not in page.url and "/auth" not in page.url:
                login_btn = await page.query_selector("a[href*='login'], button:has-text('登录'), a:has-text('登录')")
                if login_btn:
                    await login_btn.click()
                    await asyncio.sleep(2)
                else:
                    try:
                        await page.goto(f"{site_url}/login", timeout=10000, wait_until="domcontentloaded")
                        await asyncio.sleep(2)
                    except Exception:
                        pass
            
            await handle_turnstile(page)
            
            # 3. 尝试登录
            print(f"  [LOGIN ATTEMPT] 尝试使用已有密码登录...", flush=True)
            for pwd in PASSWORDS:
                success = await try_fill_login(page, EMAIL, pwd)
                if success:
                    await asyncio.sleep(3)
                    logged_in = await check_if_logged_in(page)
                    if logged_in:
                        print(f"  🎉 登录成功 (密码: {pwd})!", flush=True)
                        break
        
        # 4. 如果仍未登录，尝试注册
        if not logged_in:
            print(f"  [REGISTER ATTEMPT] 登录未成功，转入注册流程...", flush=True)
            if "/register" not in page.url and "/signup" not in page.url:
                reg_btn = await page.query_selector("a[href*='register'], a[href*='signup'], button:has-text('注册'), a:has-text('注册')")
                if reg_btn:
                    await reg_btn.click()
                    await asyncio.sleep(2)
                else:
                    try:
                        await page.goto(f"{site_url}/register", timeout=10000, wait_until="domcontentloaded")
                        await asyncio.sleep(2)
                    except Exception:
                        pass
            
            await handle_turnstile(page)
            reg_ok = await try_register(page)
            if reg_ok:
                await asyncio.sleep(3)
                logged_in = await check_if_logged_in(page)

        # 5. 已登录状态下，提取或创建 API Key
        if logged_in:
            print(f"  [HARVESTING] 已成功进入系统，正在提取 API Key...", flush=True)
            key, bal = await harvest_token_and_balance(page, site_url, captured_tokens)
            if key:
                update_db(site_url, key, bal)
                print(f"  🏆 站点 {site_url} 攻破并更新完毕! Key: {key}", flush=True)
            else:
                print(f"  ⚠️ 已登录但未能自动提取到 Key，尝试通过 UI 页面提取...", flush=True)
                key = await ui_harvest_token(page, site_url)
                if key:
                    update_db(site_url, key, bal)
                    print(f"  🏆 站点 {site_url} UI 提取成功! Key: {key}", flush=True)
        else:
            print(f"  ❌ 站点 {site_url} 本次未能自动登录/注册", flush=True)
            await page.screenshot(path=f"/tmp/site_{site_url.replace('https://', '').replace('/', '_')}.png")

    except Exception as e:
        print(f"  [ERROR] {site_url} 处理发生异常: {e}", flush=True)
    finally:
        await page.close()

async def inspect_response(res, token_list):
    try:
        url = res.url
        if any(kw in url for kw in ["/api/user/login", "/api/user/self", "/api/token"]):
            txt = await res.text()
            if "token" in txt or "access_token" in txt or "key" in txt:
                token_list.append(txt)
    except Exception:
        pass

async def check_if_logged_in(page):
    try:
        # Check URL or UI elements
        if any(kw in page.url for kw in ["/console", "/dashboard", "/panel", "/tokens"]):
            return True
        elem = await page.query_selector("button:has-text('退出'), a:has-text('退出'), a[href*='logout'], a:has-text('个人中心'), a[href*='token']")
        return bool(elem)
    except Exception:
        return False

async def try_fill_login(page, user, pwd):
    try:
        user_input = await page.query_selector("input[name='username'], input[type='email'], input[placeholder*='邮箱'], input[placeholder*='账号'], input[placeholder*='用户名']")
        pwd_input = await page.query_selector("input[name='password'], input[type='password']")
        if user_input and pwd_input:
            await user_input.fill("")
            await user_input.type(user, delay=30)
            await pwd_input.fill("")
            await pwd_input.type(pwd, delay=30)
            await handle_turnstile(page)
            
            submit_btn = await page.query_selector("button[type='submit'], button:has-text('登录'), button:has-text('Sign In'), button:has-text('Log in')")
            if submit_btn:
                await submit_btn.click()
                return True
    except Exception as e:
        pass
    return False

async def try_register(page):
    try:
        user_input = await page.query_selector("input[name='username'], input[placeholder*='用户名']")
        email_input = await page.query_selector("input[name='email'], input[type='email'], input[placeholder*='邮箱']")
        pwd_input = await page.query_selector("input[name='password'], input[placeholder*='密码']")
        pwd2_input = await page.query_selector("input[placeholder*='确认密码'], input[name='confirm_password']")
        
        if user_input:
            await user_input.fill(USERNAME)
        if email_input:
            await email_input.fill(EMAIL)
        if pwd_input:
            await pwd_input.fill(DEFAULT_PWD)
        if pwd2_input:
            await pwd2_input.fill(DEFAULT_PWD)
            
        await handle_turnstile(page)
        
        # Check for send email code button
        send_btn = await page.query_selector("button:has-text('发送'), button:has-text('获取验证码'), button:has-text('发送验证码')")
        if send_btn:
            print("  [EMAIL VERIFY] 发现获取验证码按钮，点击发送...", flush=True)
            sent_ts = time.time()
            await send_btn.click()
            await asyncio.sleep(2)
            await handle_turnstile(page)
            
            code = get_email_code(sent_ts)
            if code:
                code_input = await page.query_selector("input[placeholder*='验证码'], input[name='code'], input[name='email_verification_code']")
                if code_input:
                    await code_input.fill(code)
            else:
                print("  ❌ 未收到验证码，可能发送失败或上游拦截", flush=True)
                return False
                
        submit_btn = await page.query_selector("button[type='submit'], button:has-text('注册'), button:has-text('Sign Up'), button:has-text('Register')")
        if submit_btn:
            await submit_btn.click()
            await asyncio.sleep(3)
            return True
    except Exception as e:
        print(f"  [REG ERR] {e}", flush=True)
    return False

async def harvest_token_and_balance(page, site_url, captured_tokens):
    try:
        # Evaluate in page to fetch tokens list or create token
        res = await page.evaluate("""async () => {
            let key = null;
            let balance = 0;
            // 1. Try get self info
            try {
                const ures = await fetch('/api/user/self');
                const uj = await ures.json();
                if (uj && uj.data) {
                    balance = (uj.data.quota || 0) / 500000;
                }
            } catch(e) {}
            
            // 2. Try get token list
            try {
                const tres = await fetch('/api/token/?p=1&size=10');
                const tj = await tres.json();
                const list = (tj && tj.data) ? (tj.data.items || tj.data) : [];
                if (Array.isArray(list) && list.length > 0) {
                    key = list[0].key;
                    if (!key && list[0].id) {
                        const kres = await fetch('/api/token/' + list[0].id + '/key', {method: 'POST'});
                        const kj = await kres.json();
                        key = (kj && kj.data) ? (kj.data.key || kj.data) : null;
                    }
                }
            } catch(e) {}
            
            // 3. If no key, create one
            if (!key) {
                try {
                    const cres = await fetch('/api/token/', {
                        method: 'POST',
                        headers: {'Content-Type': 'application/json'},
                        body: JSON.stringify({
                            name: 'Auto-Muling',
                            remain_quota: -1,
                            expired_time: -1,
                            unlimited_quota: true
                        })
                    });
                    const cj = await cres.json();
                    if (cj && cj.data && cj.data.key) {
                        key = cj.data.key;
                    }
                } catch(e) {}
            }
            return {key: key, balance: balance};
        }""")
        if res and res.get("key"):
            return res["key"], res.get("balance", 0.0)
    except Exception as e:
        pass
    return None, 0.0

async def ui_harvest_token(page, site_url):
    try:
        # Navigate to /token or /tokens
        for token_path in ["/token", "/tokens", "/panel/token"]:
            try:
                await page.goto(f"{site_url}{token_path}", timeout=8000, wait_until="domcontentloaded")
                await asyncio.sleep(2)
                # Look for copy button or key text
                key_elem = await page.query_selector("span:has-text('sk-'), div:has-text('sk-'), code:has-text('sk-')")
                if key_elem:
                    txt = await key_elem.inner_text()
                    m = re.search(r"sk-[a-zA-Z0-9_-]{20,}", txt)
                    if m:
                        return m.group(0)
            except Exception:
                pass
    except Exception:
        pass
    return None

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0] if browser.contexts else await browser.new_context()
        for site in SITES:
            await process_site(context, site)
            await asyncio.sleep(2)

if __name__ == "__main__":
    asyncio.run(main())
