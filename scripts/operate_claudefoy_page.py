import asyncio
import subprocess
import json
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        ctx = browser.contexts[0]
        # 寻找 claudefoy page
        page = None
        for pg in ctx.pages:
            if "claudefoy" in pg.url:
                page = pg
                break
                
        if not page:
            print("Page not found")
            return
            
        print("Found active page:", page.url)
        # 跳转到 token 页面
        await page.goto("https://claudefoy.com/dashboard/tokens", wait_until="networkidle")
        await asyncio.sleep(2)
        print("Page url after nav:", page.url)
        
        # 检查页面上的添加令牌按钮
        btn = await page.query_selector('button:has-text("添加令牌"), button:has-text("创建"), button:has-text("新建令牌")')
        if btn:
            print(f"Found button: '{await btn.inner_text()}'. Clicking...")
            await btn.click()
            await asyncio.sleep(2)
            
            # 输入名称
            name_input = await page.query_selector('input[placeholder*="名称"], input[name="name"]')
            if name_input:
                await name_input.fill("Auto-Muling")
                
            # 点击提交
            submit_btn = await page.query_selector('.arco-modal button:has-text("提交"), .arco-modal button:has-text("确定"), button:has-text("提交")')
            if submit_btn:
                await submit_btn.click()
                await asyncio.sleep(3)
                
        # 提取页面上的令牌 key
        keys = await page.evaluate("""() => {
            const res = [];
            document.querySelectorAll('input, td, span').forEach(el => {
                const text = el.value || el.innerText || '';
                if (text.startsWith('sk-')) {
                    res.push(text);
                }
            });
            return Array.from(new Set(res));
        }""")
        print("Extracted API Keys:", keys)
        
        # 提取额度和分组
        user_info = await page.evaluate("""() => {
            const data = {};
            document.querySelectorAll('.arco-statistic-value, .stat-value').forEach(el => {
                data['stat'] = el.innerText;
            });
            return data;
        }""")
        print("Page info:", user_info)
        
        if keys:
            key = keys[0]
            sql = f"""
            UPDATE upstream_sources 
            SET 
                upstream_access_token = '{key}',
                upstream_balance = 0.0,
                upstream_updated_at = extract(epoch from now())::bigint
            WHERE base_url = 'https://claudefoy.com';
            """
            print("Updating DB...")
            cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
            subprocess.run(cmd, shell=True, check=True)
            print("🎉 claudefoy.com API Key successfully saved to DB!")

asyncio.run(run())
