import asyncio
import subprocess
from playwright.async_api import async_playwright

BASE_URL = "https://foxrouter.org"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        page = await browser.contexts[0].new_page()
        
        async def on_resp(resp):
            if "api" in resp.url and ("login" in resp.url or "token" in resp.url):
                try:
                    print(f"API [{resp.status}] {resp.url}: {await resp.text()}")
                except:
                    pass
        page.on("response", on_resp)
        
        print("Navigating to foxrouter.org/sign-in ...")
        await page.goto(f"{BASE_URL}/sign-in", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        await page.fill('input[name="username"]', USERNAME)
        await page.fill('input[name="password"]', PASSWORD)
        
        print("Waiting for turnstile...")
        for _ in range(15):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                print("Turnstile ready!")
                break
            await asyncio.sleep(1)
            
        # 找到不包含 Passkey 的纯登录按钮
        buttons = await page.query_selector_all("button")
        login_btn = None
        for b in buttons:
            txt = (await b.inner_text()).strip()
            if txt == "登录" or (txt.endswith("登录") and "Passkey" not in txt):
                login_btn = b
                break
                
        if login_btn:
            print(f"Clicking exact button: '{await login_btn.inner_text()}'...")
            await login_btn.click()
            await asyncio.sleep(4)
            
        print("After login URL:", page.url)
        # 跳转 keys
        await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        print("Keys URL:", page.url)
        
        create_btn = await page.query_selector('button:has-text("创建 API 密钥"), button:has-text("创建"), button:has-text("新建")')
        if create_btn:
            print("Clicking create key...")
            await create_btn.click()
            await asyncio.sleep(1.5)
            name_inp = await page.query_selector('input[name="name"], input[placeholder*="名称"]')
            if name_inp:
                await name_inp.fill("GPM-Muling-Key")
            save_btn = await page.query_selector('button:has-text("保存更改"), button:has-text("提交"), button:has-text("确定")')
            if save_btn:
                await save_btn.click()
                await asyncio.sleep(3)
                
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
                    
        print(f"🎉 FINAL KEY FOR FOXROUTER: {key}")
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
            print("✅ 147 Database UPDATED for foxrouter.org!")
            
        await page.close()

asyncio.run(run())
