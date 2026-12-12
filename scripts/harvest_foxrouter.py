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
            if "api/user/register" in resp.url or "api/user/login" in resp.url:
                try:
                    print(f"API Resp [{resp.status}] {resp.url}: {await resp.text()}")
                except:
                    pass
        page.on("response", on_resp)
        
        print(f"Navigating to {BASE_URL}/register ...")
        await page.goto(f"{BASE_URL}/register", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 移除遮罩
        await page.evaluate("""() => {
            document.querySelectorAll('.arco-modal, .auth-window-overlay').forEach(e => e.remove());
        }""")
        
        # 填写表单
        u_inp = await page.query_selector('input[name="username"], input[placeholder*="用户名"]')
        p_inp = await page.query_selector('input[name="password"], input[placeholder*="密码"]')
        p2_inp = await page.query_selector('input[name="confirmPassword"], input[placeholder*="确认密码"]')
        
        if u_inp and p_inp:
            await u_inp.fill(USERNAME)
            await p_inp.fill(PASSWORD)
            if p2_inp:
                await p2_inp.fill(PASSWORD)
                
        print("Waiting for turnstile...")
        for _ in range(15):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                print("Turnstile ready!")
                break
            await asyncio.sleep(1)
            
        reg_btn = await page.query_selector('button:has-text("创建账户"), button:has-text("注册"), button:has-text("提交")')
        if reg_btn:
            print(f"Clicking register: '{await reg_btn.inner_text()}'...")
            await reg_btn.click()
            await asyncio.sleep(3)
            
        # 跳转到 /keys 创建密钥
        await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        if "/login" in page.url or "/sign-in" in page.url:
            print("Logging in...")
            u_inp = await page.query_selector('input[name="username"], input[placeholder*="用户名"]')
            p_inp = await page.query_selector('input[name="password"], input[placeholder*="密码"]')
            if u_inp and p_inp:
                await u_inp.fill(USERNAME)
                await p_inp.fill(PASSWORD)
                await asyncio.sleep(2)
                l_btn = await page.query_selector('button:has-text("登录"), button:has-text("Sign in")')
                if l_btn:
                    await l_btn.click()
                    await asyncio.sleep(3)
            await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
            await asyncio.sleep(2)
            
        # 创建密钥
        create_btn = await page.query_selector('button:has-text("创建 API 密钥"), button:has-text("添加令牌"), button:has-text("新建")')
        if create_btn:
            print("Clicking create key...")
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
