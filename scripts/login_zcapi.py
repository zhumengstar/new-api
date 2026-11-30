import asyncio
import time
import subprocess
from playwright.async_api import async_playwright

USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
BASE_URL = "https://api.zcapi.xyz"

def update_147_db(base_url, key):
    sql = f"""
    UPDATE upstream_sources 
    SET 
        upstream_access_token = '{key}',
        upstream_balance = 0.0,
        upstream_platform = 'newapi',
        upstream_username = '{USERNAME}',
        upstream_password = '{PASSWORD}',
        upstream_groups = '["default"]',
        upstream_updated_at = extract(epoch from now())::bigint
    WHERE base_url = '{base_url}';
    """
    cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
    subprocess.run(cmd, shell=True, check=True)
    print(f"✅ 147 Database Successfully UPDATED for {base_url} with Live Key!")

async def sign_in_and_get_key():
    print("=== 开始在现有 /sign-in 页面登录并收割 Key ===")
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0]
        
        # 输入账号和密码
        print("输入登录账号与密码...")
        user_inp = await page.query_selector('input[placeholder*="username" i], input[name="username"]')
        if user_inp:
            await user_inp.click()
            await page.keyboard.insert_text(USERNAME)
            await page.keyboard.press("Space")
            await page.keyboard.press("Backspace")
            
        pwd_inp = await page.query_selector('input[type="password"], input[name="password"]')
        if pwd_inp:
            await pwd_inp.click()
            await page.keyboard.insert_text(PASSWORD)
            await page.keyboard.press("Space")
            await page.keyboard.press("Backspace")
            
        await asyncio.sleep(1)
        
        # 定位 Turnstile
        parent_box = await page.evaluate('''() => {
            const el = document.querySelector('[name=\"cf-turnstile-response\"]');
            if (!el) return null;
            return el.parentElement.getBoundingClientRect();
        }''')
        print("Turnstile container box:", parent_box)
        
        if parent_box:
            cx = parent_box['x'] + 30
            cy = parent_box['y'] + 36
            print(f"点击 Turnstile 复选框: ({cx}, {cy})...")
            await page.mouse.click(cx, cy)
            
        # 等待 Turnstile 通过
        for _ in range(12):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                print(f"✅ 登录页 Turnstile 已通过! Token: {t[:20]}...")
                break
            await asyncio.sleep(1)
            
        # 点击 Sign in 按钮
        login_btn = await page.query_selector('button:has-text("Sign in")')
        if login_btn:
            print("点击 Sign in 按钮...")
            await login_btn.click(force=True)
            await asyncio.sleep(6)
            
        print("登录后 URL:", page.url)
        print("登录后 Title:", await page.title())
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/zcapi_logged_in.png")
        
        # 创建 Token
        print("调用 API 创建 Token...")
        token_res = await page.evaluate("""async () => {
            try {
                const res = await fetch('/api/token/', {
                    method: 'POST',
                    headers: {'Content-Type': 'application/json'},
                    body: JSON.stringify({
                        name: 'Auto-GPM-Muling',
                        remain_quota: -1,
                        expired_time: -1,
                        unlimited_quota: true
                    })
                });
                return await res.json();
            } catch(e) {
                return {error: e.toString()};
            }
        }""")
        print("Create Token 结果:", token_res)
        
        tokens_list = await page.evaluate("""async () => {
            try {
                const res = await fetch('/api/token/?p=1&size=10');
                return await res.json();
            } catch(e) {
                return {error: e.toString()};
            }
        }""")
        print("Tokens 列表结果:", tokens_list)
        
        token_id = None
        if tokens_list and isinstance(tokens_list.get("data"), dict):
            items = tokens_list["data"].get("items", [])
            if items:
                token_id = items[0].get("id")
        elif tokens_list and isinstance(tokens_list.get("data"), list) and tokens_list["data"]:
            token_id = tokens_list["data"][0].get("id")
            
        if token_id:
            key_res = await page.evaluate(f"""async () => {{
                try {{
                    const res = await fetch('/api/token/{token_id}/key', {{
                        method: 'POST'
                    }});
                    return await res.json();
                }} catch(e) {{
                    return {{error: e.toString()}};
                }}
            }}""")
            print("Key 获取结果:", key_res)
            full_key = None
            if key_res and isinstance(key_res.get("data"), dict):
                full_key = key_res["data"].get("key")
            elif key_res and isinstance(key_res.get("data"), str):
                full_key = key_res.get("data")
                
            if full_key:
                print(f"🎉🎉🎉 {BASE_URL} 成功攻破获取到 LIVE KEY: {full_key}")
                update_147_db(BASE_URL, full_key)
            else:
                print("未能解析出完整 key")
        else:
            print("未能获取到 Token ID")

if __name__ == "__main__":
    asyncio.run(sign_in_and_get_key())
