import asyncio
import time
import subprocess
from playwright.async_api import async_playwright

USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
BASE_URL = "https://api-models.com"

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
    print(f"✅ 147 Database Successfully UPDATED for {base_url} with Live Key: {key}", flush=True)

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0]
        
        print(f"Current page URL: {page.url}", flush=True)
        if "sign-in" not in page.url:
            await page.goto(f"{BASE_URL}/sign-in", wait_until="domcontentloaded")
            
        await page.wait_for_selector('input[name="username"]', timeout=15000)
        
        # 1. 填入用户名密码
        u_inp = await page.query_selector('input[name="username"]')
        await u_inp.fill(USERNAME)
        p_inp = await page.query_selector('input[name="password"]')
        await p_inp.fill(PASSWORD)
        print("Filled username and password for login", flush=True)
        await asyncio.sleep(1)
        
        # 2. 点击 Turnstile 验证码
        info = await page.evaluate("""() => {
            const resp = document.querySelector("[name=cf-turnstile-response]");
            return resp ? resp.parentElement.getBoundingClientRect() : null;
        }""")
        print("Login Turnstile info:", info, flush=True)
        if info:
            cx = info["x"] + 30
            cy = info["y"] + 36
            print(f"Clicking Turnstile at ({cx}, {cy})...", flush=True)
            await page.mouse.click(cx, cy)
            
            for i in range(12):
                await asyncio.sleep(1)
                t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
                if t:
                    print(f"Login Turnstile passed! Token: {t[:20]}...", flush=True)
                    break
                    
        # 3. 点击 Sign in 按钮
        login_btn = await page.query_selector('button:has-text("Sign in"), button:has-text("Log in"), button:has-text("登录")')
        if login_btn:
            print("Login button disabled:", await login_btn.is_disabled(), flush=True)
            await login_btn.click(force=True)
            print("Clicked Sign in button!", flush=True)
            
        await asyncio.sleep(6)
        print("URL after login:", page.url, flush=True)
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/apimodels_logged_in.png")
        
        # 4. 创建 Token 并提取 Key
        print("4. 创建 Token 并起获 unmasked live key...", flush=True)
        create_res = await page.evaluate("""async () => {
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
        print("创建 Token 返回:", create_res, flush=True)
        
        tokens_res = await page.evaluate("""async () => {
            try {
                const res = await fetch('/api/token/?p=1&size=10');
                return await res.json();
            } catch(e) {
                return {error: e.toString()};
            }
        }""")
        print("Token 列表返回:", tokens_res, flush=True)
        
        token_id = None
        if tokens_res and isinstance(tokens_res.get("data"), dict):
            items = tokens_res["data"].get("items", [])
            if items:
                token_id = items[0].get("id")
        elif tokens_res and isinstance(tokens_res.get("data"), list) and tokens_res["data"]:
            token_id = tokens_res["data"][0].get("id")
            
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
            print("起获明文 Key 返回:", key_res, flush=True)
            key = None
            if key_res and isinstance(key_res.get("data"), dict):
                key = key_res["data"].get("key")
            elif key_res and isinstance(key_res.get("data"), str):
                key = key_res.get("data")
                
            if key:
                print(f"🎉🎉🎉 {BASE_URL} 攻破成功! 提取到 LIVE KEY: {key}", flush=True)
                test_cmd = f"curl -s -m 8 -H 'Authorization: Bearer {key}' {BASE_URL}/v1/models"
                test_run = subprocess.run(test_cmd, shell=True, capture_output=True, text=True)
                print(f"🧪 /v1/models 测试结果: {test_run.stdout[:200]}", flush=True)
                update_147_db(BASE_URL, key)
            else:
                print("未解析出 key", flush=True)
        else:
            print("未获取到 token_id", flush=True)

if __name__ == "__main__":
    asyncio.run(main())
