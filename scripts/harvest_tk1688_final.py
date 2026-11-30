import asyncio
import subprocess
from playwright.async_api import async_playwright

USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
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
        
        login_ts = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
        print("Login Turnstile Token:", login_ts[:20])
        
        # 1. Login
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
        print("Login API Response:", login_res)
        
        jwt_token = None
        if login_res and isinstance(login_res.get("data"), dict):
            jwt_token = login_res["data"].get("access_token")
            
        auth_hdr = f"Bearer {jwt_token}" if jwt_token else ""
        print("JWT Token:", jwt_token[:25] if jwt_token else "NONE")
        
        # 2. Create Token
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
        
        # 3. Query Token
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
