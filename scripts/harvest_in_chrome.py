import asyncio
import subprocess
from playwright.async_api import async_playwright

JWT = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJ0b2tlbl91c2UiOiJhY2Nlc3MiLCJzaWQiOiJlNWY5N2EzOS1mYWIyLTRlMmQtOGUwYS1jYzRjM2FmMjBjZTUiLCJ1diI6MSwic3YiOjEsImlzcyI6Im5ldy1hcGkiLCJzdWIiOiI4NjMiLCJhdWQiOlsibmV3LWFwaS1kYXNoYm9hcmQiXSwiZXhwIjoxNzkzNzk2MDE5LCJuYmYiOjE3OTM3OTUxMTQsImlhdCI6MTc5Mzc5NTExOSwianRpIjoiYWRiMDM2YzUtNDc5NC00ZjdkLWI0ODEtZjE5Mjc5Nzc4ZWUwIn0.2vnyLzNPLvTA39ck8Prc6JbxJ0bj6AhImvt6IozLyhs"
BASE_URL = "https://api-models.com"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"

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
        
        # 1. Create token
        create_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/token/", {{
                    method: "POST",
                    headers: {{
                        "Authorization": "Bearer {JWT}",
                        "Content-Type": "application/json"
                    }},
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
        
        # 2. Get tokens list
        tokens_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/token/?p=1&size=10", {{
                    headers: {{"Authorization": "Bearer {JWT}"}}
                }});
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
                    const res = await fetch("/api/token/{token_id}/key", {{
                        method: "POST",
                        headers: {{"Authorization": "Bearer {JWT}"}}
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
                # Test on 147 server
                test_cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "curl -s -m 8 -H \\"Authorization: Bearer {key}\\" {BASE_URL}/v1/models"'
                test_run = subprocess.run(test_cmd, shell=True, capture_output=True, text=True)
                print(f"🧪 /v1/models on 147: {test_run.stdout[:200]}")
                update_147_db(BASE_URL, key)

if __name__ == "__main__":
    asyncio.run(main())
