import asyncio
import subprocess
import json
from playwright.async_api import async_playwright

BASE_URL = "https://foxrouter.org"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        # 拦截响应
        async def on_resp(resp):
            if "api" in resp.url:
                try:
                    text = await resp.text()
                    if "token" in resp.url or "login" in resp.url:
                        print(f"API [{resp.status}] {resp.url}: {text[:120]}")
                except:
                    pass
        page.on("response", on_resp)
        
        print("1. 访问 foxrouter.org/login ...")
        await page.goto(f"{BASE_URL}/login", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 移除可能的弹窗
        await page.evaluate("""() => {
            document.querySelectorAll('.arco-modal, .auth-window-overlay').forEach(e => e.remove());
        }""")
        
        # 填写表单
        await page.fill('input[name="username"]', USERNAME)
        await page.fill('input[name="password"]', PASSWORD)
        
        print("2. 等待 Turnstile ...")
        for _ in range(15):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                print("Turnstile ready!")
                break
            await asyncio.sleep(1)
            
        btn = await page.query_selector('button:has-text("登录")')
        if btn:
            print("Clicking login...")
            await btn.click()
            await asyncio.sleep(4)
            
        print("3. 当前 URL:", page.url)
        # 访问 /keys
        await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
        await asyncio.sleep(3)
        print("Keys URL:", page.url)
        
        # 检查是否已有 Key
        await page.evaluate("""() => {
            window.__copiedText = '';
            navigator.clipboard.writeText = async (text) => {
                window.__copiedText = text;
                return Promise.resolve();
            };
        }""")
        
        rows = await page.query_selector_all("tr")
        print("Table rows:", len(rows))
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
                    
        # 如果没有 key，创建新 key
        if not key:
            print("No existing key, creating new key...")
            create_btn = await page.query_selector('button:has-text("创建 API 密钥"), button:has-text("创建"), button:has-text("新建")')
            if create_btn:
                await create_btn.click()
                await asyncio.sleep(2)
                name_inp = await page.query_selector('input[name="name"], input[placeholder*="名称"]')
                if name_inp:
                    await name_inp.fill("GPM-Muling-Key")
                save_btn = await page.query_selector('button:has-text("保存更改"), button:has-text("提交"), button:has-text("确定")')
                if save_btn:
                    await save_btn.click()
                    await asyncio.sleep(3)
                    
            rows = await page.query_selector_all("tr")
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
                        
        print(f"🎉 FINAL FOXROUTER KEY: {key}")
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
