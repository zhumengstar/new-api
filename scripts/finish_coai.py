import asyncio
import subprocess
from playwright.async_api import async_playwright

BASE_URL = "https://coai.fjk.qzz.io"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        ctx = browser.contexts[0]
        page = next((pg for pg in ctx.pages if "coai" in pg.url), None)
        if not page:
            page = await ctx.new_page()
            await page.goto(f"{BASE_URL}/sign-in?redirect=%2Fkeys", wait_until="domcontentloaded")
            
        print("Current URL:", page.url)
        # 输入账号密码
        await page.fill('input[name="username"], input[placeholder*="用户名"], input[placeholder*="账号"]', USERNAME)
        await page.fill('input[name="password"], input[placeholder*="密码"]', PASSWORD)
        
        print("Waiting for turnstile...")
        for _ in range(15):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                print("Turnstile ready!")
                break
            await asyncio.sleep(1)
            
        # 点击登录
        login_btn = await page.query_selector('button:has-text("登录"), button:has-text("Sign in")')
        if login_btn:
            print("Clicking login...")
            await login_btn.click()
            await asyncio.sleep(3)
            
        print("Redirected to:", page.url)
        if "/keys" not in page.url:
            await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
            await asyncio.sleep(2)
            
        # 创建 API 密钥
        create_btn = await page.query_selector('button:has-text("创建 API 密钥"), button:has-text("添加令牌"), button:has-text("新建")')
        if create_btn:
            print("Clicking create key...")
            await create_btn.click()
            await asyncio.sleep(1.5)
            
            name_inp = await page.query_selector('input[name="name"], input[placeholder*="输入名称"], input[placeholder*="名称"]')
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
                    
        print(f"🎉 FINAL KEY FOR COAI: {key}")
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
            print("✅ 147 Database UPDATED for coai.fjk.qzz.io!")
            
        await page.close()

asyncio.run(run())
