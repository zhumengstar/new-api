import asyncio
import subprocess
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        ctx = browser.contexts[0]
        page = next((pg for pg in ctx.pages if "claudefoy" in pg.url), None)
        if not page:
            page = await ctx.new_page()
            
        print("Navigating to https://claudefoy.com/keys ...")
        await page.goto("https://claudefoy.com/keys", wait_until="networkidle")
        await asyncio.sleep(2)
        
        # 查找创建密钥按钮
        btn = await page.query_selector('button:has-text("创建 API 密钥"), button:has-text("创建"), button:has-text("新建")')
        if btn:
            print(f"Clicking: '{await btn.inner_text()}'...")
            await btn.click()
            await asyncio.sleep(1.5)
            
            # 输入名称
            name_inp = await page.query_selector('input[placeholder*="名称"], input[name="name"]')
            if name_inp:
                await name_inp.fill("Muling-Production-Key")
                
            # 点击确定/保存
            save_btn = await page.query_selector('button:has-text("创建密钥"), button:has-text("确认"), button:has-text("确定"), button:has-text("提交")')
            if save_btn:
                print(f"Submitting: '{await save_btn.inner_text()}'...")
                await save_btn.click()
                await asyncio.sleep(2)
                
        # 查找页面上的 sk- 密钥
        keys = await page.evaluate("""() => {
            const res = [];
            document.querySelectorAll('input, td, span, code, div').forEach(el => {
                const text = (el.value || el.innerText || '').trim();
                if (text.startsWith('sk-') && text.length > 20) {
                    res.push(text);
                }
            });
            return Array.from(new Set(res));
        }""")
        print("Found API keys:", keys)
        
        if keys:
            key = keys[0]
            print(f"🎉 SUCCESS! Acquired Key: {key}")
            # 更新 147 数据库
            sql = f"""
            UPDATE upstream_sources 
            SET 
                upstream_access_token = '{key}',
                upstream_balance = 0.0,
                upstream_platform = 'newapi',
                upstream_updated_at = extract(epoch from now())::bigint
            WHERE base_url = 'https://claudefoy.com';
            """
            cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
            subprocess.run(cmd, shell=True, check=True)
            print("✅ Database updated successfully!")

asyncio.run(run())
