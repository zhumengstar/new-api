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
            
        # 输入密钥名称
        name_input = await page.query_selector('input[name="name"][placeholder="输入名称"]')
        if name_input:
            await name_input.fill("GPM-Muling-Exclusive")
            print("Filled name: GPM-Muling-Exclusive")
            
        # 点击【保存更改】
        btn = await page.query_selector('button:has-text("保存更改")')
        if btn:
            print("Clicking '保存更改'...")
            await btn.click()
            await asyncio.sleep(3)
            
        # 获取创建成功的密钥（弹窗里的 input 或 code 或复制按钮）
        key = await page.evaluate("""() => {
            let found = '';
            document.querySelectorAll('input, code, span, div').forEach(el => {
                const val = (el.value || el.innerText || '').trim();
                if (val.startsWith('sk-') && val.length > 25) {
                    found = val;
                }
            });
            return found;
        }""")
        print("Captured Key:", key)
        
        if not key:
            # 刷新页面重新在表格里寻找
            await page.goto("https://claudefoy.com/keys", wait_until="networkidle")
            await asyncio.sleep(2)
            key = await page.evaluate("""() => {
                let found = '';
                document.querySelectorAll('input, code, span, td').forEach(el => {
                    const val = (el.value || el.innerText || '').trim();
                    if (val.startsWith('sk-') && val.length > 25) {
                        found = val;
                    }
                });
                return found;
            }""")
            print("Captured Key after refresh:", key)
            
        if key:
            print(f"🎉 SUCCESS! API Key: {key}")
            # 更新到 147 数据库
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
            print("✅ 147 Database updated!")

asyncio.run(run())
