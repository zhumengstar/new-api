import asyncio
import subprocess
from playwright.async_api import async_playwright

USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
EMAIL = "1378484330@qq.com"
CODE = "0e274f"
BASE_URL = "https://tk1688.com"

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
    print(f"✅ 147 Database Successfully UPDATED for {base_url} with Live Key: {key}")

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0]
        
        # 1. 刷新注册页面以获得全新的 Turnstile 容器
        print("1. 访问 https://tk1688.com/sign-up 获得全新 Turnstile...")
        await page.goto(f"{BASE_URL}/sign-up", wait_until="domcontentloaded")
        await page.wait_for_selector('input[name="username"]', timeout=15000)
        await asyncio.sleep(2)
        
        # 点击 Turnstile
        info = await page.evaluate("""() => {
            const resp = document.querySelector("[name=cf-turnstile-response]");
            return resp ? resp.parentElement.getBoundingClientRect() : null;
        }""")
        print("Turnstile box:", info)
        if info:
            print(f"点击 Turnstile: ({info['x']+30}, {info['y']+36})...")
            await page.mouse.click(info["x"] + 30, info["y"] + 36)
            
        reg_ts = None
        for i in range(15):
            await asyncio.sleep(1)
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                reg_ts = t
                print(f"✅ 获取到全新的 Turnstile Token: {t[:20]}...")
                break
                
        if not reg_ts:
            print("未能获取到 Turnstile Token")
            return
            
        # 2. 提交注册
        print(f"2. 调用注册接口 POST /api/user/register?turnstile={reg_ts[:15]}...")
        reg_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/user/register?turnstile={reg_ts}", {{
                    method: "POST",
                    headers: {{"Content-Type": "application/json"}},
                    body: JSON.stringify({{
                        username: "{USERNAME}",
                        password: "{PASSWORD}",
                        email: "{EMAIL}",
                        verification_code: "{CODE}"
                    }})
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("Register Response:", reg_res)
        
        # 3. 前往登录页
        print("3. 前往登录页获取 JWT...")
        await page.goto(f"{BASE_URL}/sign-in", wait_until="domcontentloaded")
        await page.wait_for_selector('input[name="username"]', timeout=15000)
        await asyncio.sleep(2)
        
        # 点击登录 Turnstile
        info = await page.evaluate("""() => {
            const resp = document.querySelector("[name=cf-turnstile-response]");
            return resp ? resp.parentElement.getBoundingClientRect() : null;
        }""")
        if info:
            print(f"点击登录 Turnstile: ({info['x']+30}, {info['y']+36})...")
            await page.mouse.click(info["x"] + 30, info["y"] + 36)
            
        login_ts = None
        for i in range(15):
            await asyncio.sleep(1)
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                login_ts = t
                print(f"✅ Login Turnstile Token: {t[:20]}...")
                break
                
        if not login_ts:
            print("未能获取到 Login Turnstile Token")
            return
            
        # 4. 调用登录接口
        print(f"4. 调用登录接口 POST /api/user/login?turnstile={login_ts[:15]}...")
        login_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/user/login?turnstile={login_ts}", {{
                    method: "POST",
                    headers: {{"Content-Type": "application/json"}},
                    body: JSON.stringify({{
                        username: "{USERNAME}",
                        password: "{PASSWORD}"
                    }})
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("Login Response:", login_res)
        
        jwt_token = None
        if login_res and isinstance(login_res.get("data"), dict):
            jwt_token = login_res["data"].get("access_token")
            
        auth_hdr = f"Bearer {jwt_token}" if jwt_token else ""
        print(f"JWT Token: {jwt_token[:20] if jwt_token else 'NONE'}")
        
        # 5. 创建 Token
        print("5. 创建 API Token...")
        create_res = await page.evaluate(f"""async () => {{
            try {{
                const headers = {{"Content-Type": "application/json"}};
                if ("{auth_hdr}") headers["Authorization"] = "{auth_hdr}";
                const res = await fetch("/api/token/", {{
                    method: "POST",
                    headers: headers,
                    body: JSON.stringify({{
                        name: "Auto-GPM-Muling",
                        remain_quota: -1,
                        expired_time: -1,
                        unlimited_quota: true
                    }})
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("Create Token Response:", create_res)
        
        # 6. 查询 Token
        tokens_res = await page.evaluate(f"""async () => {{
            try {{
                const headers = {{}};
                if ("{auth_hdr}") headers["Authorization"] = "{auth_hdr}";
                const res = await fetch("/api/token/?p=1&size=10", {{headers}});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("Tokens List Response:", tokens_res)
        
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
                    const headers = {{}};
                    if ("{auth_hdr}") headers["Authorization"] = "{auth_hdr}";
                    const res = await fetch("/api/token/{token_id}/key", {{
                        method: "POST",
                        headers: headers
                    }});
                    return await res.json();
                }} catch(e) {{
                    return {{error: e.toString()}};
                }}
            }}""")
            print("Key Response:", key_res)
            key = None
            if key_res and isinstance(key_res.get("data"), dict):
                key = key_res["data"].get("key")
            elif key_res and isinstance(key_res.get("data"), str):
                key = key_res.get("data")
                
            if key:
                print(f"🎉🎉🎉 {BASE_URL} 攻破成功! LIVE KEY: {key}")
                test_cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "curl -s -m 8 -H \\"Authorization: Bearer {key}\\" {BASE_URL}/v1/models"'
                test_run = subprocess.run(test_cmd, shell=True, capture_output=True, text=True)
                print(f"🧪 /v1/models on 147: {test_run.stdout[:200]}")
                update_147_db(BASE_URL, key)

if __name__ == "__main__":
    asyncio.run(main())
