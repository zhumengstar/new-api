import asyncio
import subprocess
from playwright.async_api import async_playwright

BASE_URL = "https://a6api.vip"

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        ctx = browser.contexts[0]
        page = await ctx.new_page()
        
        await page.add_init_script("""
            window.__copiedKey = '';
            navigator.clipboard.writeText = async (text) => {
                window.__copiedKey = text;
                return Promise.resolve();
            };
        """)
        
        print("Navigating to https://a6api.vip/token ...")
        await page.goto(f"{BASE_URL}/token", wait_until="domcontentloaded")
        await asyncio.sleep(3)
        
        # 打印当前所有按钮
        buttons = await page.query_selector_all("button")
        print(f"Buttons on /token ({len(buttons)}):")
        for b in buttons:
            txt = (await b.inner_text()).strip().replace('\n', ' ')
            if txt:
                print(f" - Button: '{txt}'")
                
        # 检查是否已有 Key
        rows = await page.query_selector_all("tr")
        print(f"Rows count: {len(rows)}")
        for r in rows:
            print("Row text:", (await r.inner_text()).replace('\n', ' | '))
            
        key = None
        if len(rows) > 1:
            for b in await rows[1].query_selector_all("button, svg, i"):
                try:
                    await b.click(force=True)
                    await asyncio.sleep(0.3)
                    c = await page.evaluate("() => window.__copiedKey")
                    if c and c.startswith("sk-") and len(c) > 20:
                        key = c
                        break
                except:
                    pass
                    
        # 如果没有 key，点击添加令牌
        if not key:
            print("Clicking add token...")
            add_btn = await page.query_selector('button:has-text("添加令牌"), button:has-text("新建"), button:has-text("Create")')
            if add_btn:
                await add_btn.click(force=True)
                await asyncio.sleep(2)
                
                # 寻找输入框
                inputs = await page.query_selector_all('.arco-modal input, .modal input, input[name="name"]')
                for inp in inputs:
                    p_holder = await inp.get_attribute("placeholder")
                    if p_holder and any(k in p_holder for k in ["名称", "name"]):
                        await inp.fill("GPM-Muling-Key")
                        break
                if inputs:
                    await inputs[0].fill("GPM-Muling-Key")
                    
                # 点击提交
                submit_btn = await page.query_selector('.arco-modal button:has-text("提交"), .arco-modal button:has-text("确定"), button:has-text("提交")')
                if submit_btn:
                    await submit_btn.click(force=True)
                    await asyncio.sleep(3)
                    
            rows = await page.query_selector_all("tr")
            if len(rows) > 1:
                for b in await rows[1].query_selector_all("button, svg, i"):
                    try:
                        await b.click(force=True)
                        await asyncio.sleep(0.3)
                        c = await page.evaluate("() => window.__copiedKey")
                        if c and c.startswith("sk-") and len(c) > 20:
                            key = c
                            break
                    except:
                        pass
                        
        print(f"🎉 FINAL a6api KEY: {key}")
        if key:
            sql = f"""
            UPDATE upstream_sources 
            SET 
                upstream_access_token = '{key}',
                upstream_balance = 0.0,
                upstream_platform = 'newapi',
                upstream_username = '1378484330@qq.com',
                upstream_password = 'a29e9667fea6',
                upstream_groups = '["default"]',
                upstream_updated_at = extract(epoch from now())::bigint
            WHERE base_url = '{BASE_URL}';
            """
            cmd_db = ["ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251", f"""docker exec 493790aa913b_postgres psql -U newapi -d new-api -c "{sql}" """]
            subprocess.run(cmd_db, check=True)
            print("✅ 147 Database Successfully UPDATED with LIVE API KEY for a6api.vip!")
            
        await page.close()

asyncio.run(run())
