import asyncio
import subprocess
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        ctx = browser.contexts[0]
        page = next((pg for pg in ctx.pages if "claudefoy" in pg.url), None)
        if not page:
            return
            
        # 给页面注入监听 clipboard 的脚本
        await page.evaluate("""() => {
            window.__copiedText = '';
            navigator.clipboard.writeText = async (text) => {
                window.__copiedText = text;
                return Promise.resolve();
            };
        }""")
        
        # 寻找第二行（即数据行）里的复制按钮或图标
        row = (await page.query_selector_all("tr"))[1]
        buttons = await row.query_selector_all("button, [role='button'], svg, i")
        print("Buttons/icons in row:", len(buttons))
        
        key = None
        for b in buttons:
            try:
                await b.click()
                await asyncio.sleep(0.5)
                copied = await page.evaluate("() => window.__copiedText")
                if copied and copied.startswith("sk-") and len(copied) > 25:
                    key = copied
                    print(f"🎉 COPIED KEY FOUND: {key}")
                    break
            except Exception as e:
                pass
                
        # 如果还没拿到，点击操作列里的菜单
        if not key:
            print("Try clicking actions dropdown...")
            # 找到操作按钮
            action_btn = await row.query_selector('button:last-child')
            if action_btn:
                await action_btn.click()
                await asyncio.sleep(1)
                # 寻找复制选项
                copy_item = await page.query_selector('[role="menuitem"]:has-text("复制"), [role="menuitem"]:has-text("Copy"), button:has-text("复制")')
                if copy_item:
                    await copy_item.click()
                    await asyncio.sleep(0.5)
                    key = await page.evaluate("() => window.__copiedText")
                    
        print("Final Acquired Key:", key)
        if key:
            sql = f"""
            UPDATE upstream_sources 
            SET 
                upstream_access_token = '{key}',
                upstream_balance = 0.0,
                upstream_platform = 'newapi',
                upstream_groups = '["default"]',
                upstream_updated_at = extract(epoch from now())::bigint
            WHERE base_url = 'https://claudefoy.com';
            """
            cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
            subprocess.run(cmd, shell=True, check=True)
            print("🎉 147 Database UPDATED with live Key!")

asyncio.run(run())
