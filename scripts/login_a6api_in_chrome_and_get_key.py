import asyncio
import subprocess
import base64
import re
from playwright.async_api import async_playwright

USERNAME = "1378484330@qq.com"
PASSWORD = "a29e9667fea6"
BASE_URL = "https://a6api.vip"

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        
        # 拦截剪贴板
        await page.add_init_script("""
            window.__copiedKey = '';
            navigator.clipboard.writeText = async (text) => {
                window.__copiedKey = text;
                return Promise.resolve();
            };
        """)
        
        print("1. 访问登录页...")
        await page.goto(f"{BASE_URL}/login", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 查找验证码并解码
        img_el = await page.query_selector('img[src*="data:image"], svg')
        captcha_code = ""
        if img_el:
            src = await img_el.get_attribute("src")
            if src and "base64," in src:
                svg_text = base64.b64decode(src.split("base64,")[1]).decode("utf-8", errors="ignore")
                chars = re.findall(r'>([a-zA-Z0-9])</text>', svg_text)
                captcha_code = "".join(chars)
                print(f"Decoded Captcha from Chrome DOM: {captcha_code}")
                
        # 填入登录表单
        inputs = await page.query_selector_all("input")
        # [3] username or email, [4] password, [5] captcha
        await inputs[3].fill(USERNAME)
        await inputs[4].fill(PASSWORD)
        await inputs[5].fill(captcha_code)
        
        print("2. 点击登录按钮...")
        # 找到表单内登录按钮
        login_btn = await page.query_selector('button:has-text("Log in"), button:has-text("Log In"), button:has-text("登录")')
        if login_btn:
            await login_btn.click(force=True)
            await asyncio.sleep(4)
            
        print("当前页面 URL:", page.url)
        # 访问控制台/密钥页面
        await page.goto(f"{BASE_URL}/token", wait_until="domcontentloaded")
        await asyncio.sleep(3)
        if "/token" not in page.url and "/keys" not in page.url:
            await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
            await asyncio.sleep(3)
            
        print("Token/Keys 页面 URL:", page.url)
        
        # 检查是否已有 Key
        rows = await page.query_selector_all("tr")
        key = None
        if len(rows) > 1:
            for b in await rows[1].query_selector_all("button, svg, i"):
                try:
                    await b.click()
                    await asyncio.sleep(0.3)
                    c = await page.evaluate("() => window.__copiedKey")
                    if c and c.startswith("sk-") and len(c) > 20:
                        key = c
                        break
                except:
                    pass
                    
        # 若无 key，创建新 key
        if not key:
            print("创建新令牌...")
            create_btn = await page.query_selector('button:has-text("添加令牌"), button:has-text("创建 API 密钥"), button:has-text("新建"), button:has-text("Create")')
            if create_btn:
                await create_btn.click(force=True)
                await asyncio.sleep(1.5)
                name_inp = await page.query_selector('input[name="name"], input[placeholder*="名称"], input[placeholder*="name" i]')
                if name_inp:
                    await name_inp.fill("GPM-Muling-Key")
                save_btn = await page.query_selector('button:has-text("提交"), button:has-text("保存更改"), button:has-text("确定")')
                if save_btn:
                    await save_btn.click(force=True)
                    await asyncio.sleep(3)
                    
            rows = await page.query_selector_all("tr")
            if len(rows) > 1:
                for b in await rows[1].query_selector_all("button, svg, i"):
                    try:
                        await b.click()
                        await asyncio.sleep(0.3)
                        c = await page.evaluate("() => window.__copiedKey")
                        if c and c.startswith("sk-") and len(c) > 20:
                            key = c
                            break
                    except:
                        pass
                        
        print(f"🎉 a6api.vip 完整真实 Key: {key}")
        if key:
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
            WHERE base_url = '{BASE_URL}';
            """
            cmd_db = ["ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251", f"""docker exec 493790aa913b_postgres psql -U newapi -d new-api -c "{sql}" """]
            subprocess.run(cmd_db, check=True)
            print("✅ 147 Database Successfully UPDATED for a6api.vip!")
            
        await page.close()

asyncio.run(run())
