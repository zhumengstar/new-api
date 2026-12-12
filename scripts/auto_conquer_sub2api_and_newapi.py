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
PASSWORD = "1378484330@qq.com"

IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"

SITES = [
    "https://688821.xyz",
    "https://api.aliuapi.top",
    "https://fuckoai.trade",
    "https://kitool.ai",
    "https://llxzz.store",
    "https://web.ymocode.com",
    "https://azemm.cc",
    "https://oobb.ai",
    "https://guangying.store"
]

def update_db(base_url, key, balance=0.0, groups=None):
    clean_url = base_url.rstrip("/")
    groups_json = json.dumps(groups or ["default"])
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
    print(f"🎉🎉🎉 [DB UPDATED] {clean_url} -> Key: {key} Balance: {balance}", flush=True)

def fetch_email_code(site_domain, start_ts, timeout=60):
    print(f"⏳ [QQ IMAP] 正在检索验证码 (站点: {site_domain}, 发信基准时间: {int(start_ts)})...", flush=True)
    t0 = time.time()
    while time.time() - t0 < timeout:
        time.sleep(3)
        try:
            mail = imaplib.IMAP4_SSL(IMAP_SERVER, 993)
            mail.login(IMAP_USER, IMAP_PASS)
            
            # 同时检索 INBOX 和 Junk
            for folder in ["Junk", "INBOX"]:
                try:
                    mail.select(folder, readonly=True)
                    status, msgs = mail.search(None, "ALL")
                    ids = msgs[0].split()
                    for mid in reversed(ids[-6:]):
                        _, d = mail.fetch(mid, "(RFC822)")
                        msg = email.message_from_bytes(d[0][1])
                        
                        from_hdr = msg.get("From", "")
                        subj_hdr = msg.get("Subject", "")
                        
                        m_date = email.utils.parsedate_to_datetime(msg["Date"]).timestamp() if msg["Date"] else 0
                        if m_date >= start_ts - 60:
                            body = ""
                            for p in msg.walk():
                                if p.get_content_type() in ["text/plain", "text/html"]:
                                    payload = p.get_payload(decode=True)
                                    if payload:
                                        body += payload.decode("utf-8", errors="ignore")
                            codes = re.findall(r"\b(\d{6})\b", body)
                            if codes:
                                print(f"🎯 [QQ IMAP] 从 [{folder}] 命中邮件! From: {from_hdr} | 验证码: {codes[0]}", flush=True)
                                mail.logout()
                                return codes[0]
                except Exception:
                    pass
            mail.logout()
        except Exception as e:
            print(f"  [IMAP ERR] {e}", flush=True)
    return None

async def click_turnstile_if_present(page):
    try:
        # Check if iframe exists
        for frame in page.frames:
            if "challenges.cloudflare.com" in frame.url or "turnstile" in frame.url:
                chk = await frame.query_selector("input[type=checkbox], .ctp-checkbox-label, #cf-stage")
                if chk:
                    print("  [Turnstile] 点击 Cloudflare 验证复选框...", flush=True)
                    await chk.click()
                    await asyncio.sleep(2)
        # Check main page
        ts_div = await page.query_selector(".cf-turnstile, div[id*='cf-turnstile'], iframe[src*='challenges.cloudflare.com']")
        if ts_div:
            box = await ts_div.bounding_box()
            if box:
                await page.mouse.click(box["x"] + 30, box["y"] + box["height"] / 2)
                await asyncio.sleep(2)
    except Exception:
        pass

async def conquer_sub2api(context, base_url):
    domain = base_url.replace("https://", "").replace("http://", "").split("/")[0]
    print(f"\n=======================================================", flush=True)
    print(f"🚀 开始攻坚 Sub2API 站点: {base_url} ({domain})", flush=True)
    page = await context.new_page()
    
    try:
        # 1. 先尝试以常规账号密码登录
        print(f"  [STEP 1] 尝试登录已有账号...", flush=True)
        await page.goto(f"{base_url}/login", timeout=15000, wait_until="domcontentloaded")
        await asyncio.sleep(2)
        await click_turnstile_if_present(page)
        
        email_inps = await page.query_selector_all("input[type=email], input[name=email], input[name=username]")
        pwd_inps = await page.query_selector_all("input[type=password]")
        if email_inps and pwd_inps:
            await email_inps[0].fill(EMAIL)
            await pwd_inps[0].fill(PASSWORD)
            await click_turnstile_if_present(page)
            
            sub_btn = await page.query_selector("button:has-text('Continue'), button:has-text('登录'), button[type=submit]")
            if sub_btn:
                await sub_btn.click()
                await asyncio.sleep(4)
                
        # 检查是否登录成功
        if "/keys" in page.url or "/dashboard" in page.url or await page.query_selector("a[href*='keys'], button:has-text('退出')"):
            print("  🎉 登录已有账号成功!", flush=True)
            await extract_sub2api_key(page, base_url)
            return

        # 2. 若未登录，执行注册流程
        print(f"  [STEP 2] 未能直接登录，转入注册流程...", flush=True)
        await page.goto(f"{base_url}/register", timeout=15000, wait_until="domcontentloaded")
        await asyncio.sleep(2)
        await click_turnstile_if_present(page)
        
        email_inps = await page.query_selector_all("input[type=email], input[name=email], input[name=username]")
        pwd_inps = await page.query_selector_all("input[type=password]")
        
        if email_inps:
            await email_inps[0].fill(EMAIL)
        for pw in pwd_inps:
            await pw.fill(PASSWORD)
            
        await click_turnstile_if_present(page)
        
        send_ts = time.time()
        cont_btn = await page.query_selector("button:has-text('Continue'), button:has-text('注册'), button[type=submit]")
        if cont_btn:
            print("  点击注册提交按钮 (Continue)...", flush=True)
            await cont_btn.click()
            await asyncio.sleep(4)
            
        print(f"  当前 URL: {page.url}", flush=True)
        
        # 3. 检查是否进入邮箱验证页 /email-verify
        if "email-verify" in page.url or await page.query_selector("input[placeholder*='code'], input[placeholder*='验证码'], input[name='code']"):
            print("  [STEP 3] 进入邮箱验证码页面，等待 IMAP 接码...", flush=True)
            code = fetch_email_code(domain, send_ts, timeout=60)
            if code:
                # 填写 6 位验证码输入框（可能是单框或 6 个连续框）
                single_input = await page.query_selector("input[type=text], input[name=code]")
                digits_inputs = await page.query_selector_all("input[data-index], input[maxlength='1']")
                
                if digits_inputs and len(digits_inputs) == 6:
                    for i, ch in enumerate(code):
                        await digits_inputs[i].fill(ch)
                elif single_input:
                    await single_input.fill(code)
                else:
                    await page.keyboard.type(code, delay=50)
                    
                await asyncio.sleep(1)
                verify_btn = await page.query_selector("button:has-text('Verify'), button:has-text('确认'), button:has-text('Continue')")
                if verify_btn:
                    await verify_btn.click()
                    await asyncio.sleep(5)
            else:
                print("  ❌ 未能从邮箱获取到验证码", flush=True)
                
        # 4. 提取 API Key
        await extract_sub2api_key(page, base_url)
        
    except Exception as e:
        print(f"  [ERROR] {base_url} 处理失败: {e}", flush=True)
    finally:
        await page.close()

async def extract_sub2api_key(page, base_url):
    print(f"  [STEP 4] 提取 API Key 与账户额度...", flush=True)
    try:
        # 打开 Keys 页面
        await page.goto(f"{base_url}/keys", timeout=10000, wait_until="domcontentloaded")
        await asyncio.sleep(3)
        
        # 查找页面上的 Key (sk-...)
        key_elem = await page.query_selector("code, span:has-text('sk-'), div:has-text('sk-'), input[value*='sk-']")
        key = None
        if key_elem:
            val = await key_elem.get_attribute("value") or await key_elem.inner_text()
            m = re.search(r"sk-[a-zA-Z0-9_-]{20,}", val)
            if m:
                key = m.group(0)
                
        # 如果没有 Key，点击新建 Key
        if not key:
            add_btn = await page.query_selector("button:has-text('Add Key'), button:has-text('新建'), button:has-text('Create'), button:has-text('添加')")
            if add_btn:
                print("  点击创建新 Key 按钮...", flush=True)
                await add_btn.click()
                await asyncio.sleep(2)
                confirm_btn = await page.query_selector("button:has-text('Save'), button:has-text('Create'), button:has-text('确认'), button:has-text('保存')")
                if confirm_btn:
                    await confirm_btn.click()
                    await asyncio.sleep(2)
                    
            # 再次寻找
            key_elem = await page.query_selector("code, span:has-text('sk-'), div:has-text('sk-'), input[value*='sk-']")
            if key_elem:
                val = await key_elem.get_attribute("value") or await key_elem.inner_text()
                m = re.search(r"sk-[a-zA-Z0-9_-]{20,}", val)
                if m:
                    key = m.group(0)
                    
        if key:
            print(f"  🎉 提取到有效 API Key: {key}", flush=True)
            update_db(base_url, key, 0.0)
        else:
            print(f"  ⚠️ 未能直接读取到 Key，保存当前截图...", flush=True)
            await page.screenshot(path=f"/tmp/site_{base_url.replace('https://', '').replace('/', '_')}_keys.png")
    except Exception as e:
        print(f"  [EXTRACT ERR] {e}", flush=True)

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0] if browser.contexts else await browser.new_context()
        for site in SITES:
            await conquer_sub2api(context, site)
            await asyncio.sleep(2)

if __name__ == "__main__":
    asyncio.run(main())
