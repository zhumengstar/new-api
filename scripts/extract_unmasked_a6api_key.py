import asyncio
import subprocess
import json
from playwright.async_api import async_playwright

BASE_URL = "https://a6api.vip"

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        # 从 /tmp/a6_cookie.txt 读取 session cookie
        res = subprocess.run(["ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251", "cat /tmp/a6_cookie.txt"], capture_output=True, text=True)
        session_val = None
        for line in res.stdout.splitlines():
            if "session" in line and not line.startswith("#"):
                parts = line.split()
                if len(parts) >= 7:
                    session_val = parts[6]
                    break
                    
        print("Session value:", session_val[:30] if session_val else "None")
        if session_val:
            await context.add_cookies([{
                "name": "session",
                "value": session_val,
                "domain": "a6api.vip",
                "path": "/"
            }])
            
        await page.add_init_script("""
            window.__copiedKey = '';
            navigator.clipboard.writeText = async (text) => {
                window.__copiedKey = text;
                return Promise.resolve();
            };
        """)
        
        # 设置 localStorage 中的 user 信息
        await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
        await page.evaluate("""() => {
            localStorage.setItem('user', JSON.stringify({
                id: 41766,
                username: 'u1378484330',
                role: 1,
                status: 1
            }));
        }""")
        
        await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        print("Current URL:", page.url)
        
        rows = await page.query_selector_all("tr")
        print(f"Table rows: {len(rows)}")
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
                    
        if not key:
            # 尝试访问 /token
            await page.goto(f"{BASE_URL}/token", wait_until="domcontentloaded")
            await asyncio.sleep(2)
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
                        
        print(f"🎉 FINAL REAL KEY FOR a6api.vip: {key}")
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
