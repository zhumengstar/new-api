import asyncio
import subprocess
from playwright.async_api import async_playwright

BASE_URL = "https://a6api.vip"
SESSION_COOKIE = "MTc5Mzc4ODg0MHxEWDhFQVFMX2dBQUJFQUVRQUFELUFRel9nQUFIQm5OMGNtbHVad3dFQUFKcFpBTnBiblFFQlFEOUFVWk1Cbk4wY21sdVp3d0tBQWgxYzJWeWJtRnRaUVp6ZEhKcGJtY01EUUFMZFRFek56ZzBPRFF6TXpBR2MzUnlhVzVuREFZQUJISnZiR1VEYVc1MEJBSUFBZ1p6ZEhKcGJtY01DQUFHYzNSaGRIVnpBMmx1ZEFRQ0FBSUdjM1J5YVc1bkRBY0FCV2R5YjNWd0JuTjBjbWx1Wnd3SkFBZGtaV1poZFd4MEJuTjBjbWx1Wnd3TUFBcGhkWFJvWDJWd2IyTm9CV2x1ZERZMEJBSUFCZ1p6ZEhKcGJtY01JZ0FnYldGeWEyVjBjR3hoWTJWZmNtVndiM0owWDNObGMzTnBiMjVmYm05dVkyVUdjM1J5YVc1bkRDSUFJR0ZrTWpjeU5UUXdNVEUyWWpNd01HRmpPR1F4TUdJME5HWmtOMkV6TW1ZMnz-7HgBGXnb9cey6Khxjiu1IXWZmzXfPhDhgoxbH3hFWA=="

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        
        # 写入真实有效的 session cookie
        await context.add_cookies([{
            "name": "session",
            "value": SESSION_COOKIE,
            "domain": ".a6api.vip",
            "path": "/",
            "httpOnly": True,
            "secure": True
        }])
        
        page = await context.new_page()
        
        # 拦截剪贴板
        await page.add_init_script("""
            window.__copiedKey = '';
            navigator.clipboard.writeText = async (text) => {
                window.__copiedKey = text;
                return Promise.resolve();
            };
        """)
        
        # 设置 localStorage
        await page.goto(f"{BASE_URL}/token", wait_until="domcontentloaded")
        await page.evaluate("""() => {
            localStorage.setItem('user', JSON.stringify({
                id: 41766,
                username: 'u1378484330',
                role: 1,
                status: 1
            }));
            localStorage.setItem('New-Api-User', '41766');
        }""")
        
        # 再次刷新进入
        await page.goto(f"{BASE_URL}/token", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        print("Page URL after auth:", page.url)
        
        # 寻找表格里的操作行
        rows = await page.query_selector_all("tr")
        print(f"Table rows found: {len(rows)}")
        key = None
        for i, r in enumerate(rows):
            txt = await r.inner_text()
            print(f"Row {i}: {txt[:80]}")
            if "Auto-GPM" in txt or "2nZS" in txt:
                print(f"Target row found! Clicking copy buttons in row {i}...")
                for b in await r.query_selector_all("button, svg, i, [role='button']"):
                    try:
                        await b.click(force=True)
                        await asyncio.sleep(0.3)
                        c = await page.evaluate("() => window.__copiedKey")
                        if c and c.startswith("sk-") and len(c) > 20:
                            key = c
                            print(f"🎉 COPIED KEY FOUND: {key}")
                            break
                    except:
                        pass
                if key:
                    break
                    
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
            print("✅ 147 Database Successfully UPDATED for a6api.vip!")
            
        await page.close()

asyncio.run(run())
