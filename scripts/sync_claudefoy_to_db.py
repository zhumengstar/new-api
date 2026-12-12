import asyncio
import json
import subprocess
from playwright.async_api import async_playwright

BASE_URL = "https://claudefoy.com"

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        await page.goto(f"{BASE_URL}/token", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 1. 提取个人信息
        user_info = await page.evaluate("""async () => {
            const r = await fetch('/api/user/self');
            return await r.json();
        }""")
        print("User self:", user_info)
        
        balance = 0.0
        used_quota = 0.0
        groups = []
        if user_info.get("success"):
            data = user_info.get("data", {})
            quota = data.get("quota", 0)
            balance = round(quota / 500000.0, 4)
            used_quota = round(data.get("used_quota", 0) / 500000.0, 4)
            groups = data.get("groups", [])
            
        # 2. 提取分组信息
        groups_resp = await page.evaluate("""async () => {
            const r = await fetch('/api/user/self/groups');
            return await r.json();
        }""")
        if groups_resp.get("success") and groups_resp.get("data"):
            groups = groups_resp.get("data")
            
        # 3. 检查是否已有 token，没有则创建一个
        tokens_resp = await page.evaluate("""async () => {
            const r = await fetch('/api/token/?p=1&size=20');
            return await r.json();
        }""")
        tokens = []
        if tokens_resp.get("success") and tokens_resp.get("data"):
            tokens = [t.get("key") for t in tokens_resp.get("data", []) if t.get("key")]
            
        if not tokens:
            print("Creating new API token...")
            new_token_resp = await page.evaluate("""async () => {
                const r = await fetch('/api/token/', {
                    method: 'POST',
                    headers: {'Content-Type': 'application/json'},
                    body: JSON.stringify({
                        name: 'Auto-GPM-Muling',
                        remain_quota: -1,
                        expired_time: -1,
                        unlimited_quota: true
                    })
                });
                return await r.json();
            }""")
            print("Create token resp:", new_token_resp)
            if new_token_resp.get("success") and new_token_resp.get("data"):
                tokens = [new_token_resp["data"].get("key")]
                
        print(f"🎉 claudefoy.com Extracted: Balance=${balance}, Groups={groups}, Tokens={tokens}")
        
        # 4. 同步到 147 数据库
        token_str = tokens[0] if tokens else "session_auth_active"
        groups_json = json.dumps(groups, ensure_ascii=False)
        
        sql = f"""
        UPDATE upstream_sources 
        SET 
            upstream_access_token = '{token_str}',
            upstream_balance = {balance},
            upstream_used_quota = {used_quota},
            upstream_groups = '{groups_json}',
            upstream_updated_at = extract(epoch from now())::bigint
        WHERE base_url = '{BASE_URL}';
        """
        print("Updating 147 database...")
        cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
        subprocess.run(cmd, shell=True, check=True)
        print("✅ 147 Database UPDATED successfully!")
        
        await page.close()

asyncio.run(run())
