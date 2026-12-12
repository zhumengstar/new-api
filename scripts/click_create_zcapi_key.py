import asyncio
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

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp('http://127.0.0.1:19222')
        context = browser.contexts[0]
        page = context.pages[0]
        
        # 监听所有发往 /api/ 的请求及响应
        async def on_request(req):
            if "/api/" in req.url:
                print(f">> REQ: {req.method} {req.url}")
                print(f"   Headers: {req.headers}")
                
        async def on_response(resp):
            if "/api/" in resp.url and "text/html" not in (resp.headers.get("content-type") or ""):
                try:
                    body = await resp.text()
                    print(f"<< RESP: {resp.status} {resp.url} -> {body[:200]}")
                except Exception:
                    pass
                    
        page.on("request", on_request)
        page.on("response", on_response)
        
        # 点击左侧侧边栏的 "API Keys"
        print("Clicking 'API Keys' sidebar link...")
        api_keys_link = await page.query_selector('a:has-text("API Keys"), span:has-text("API Keys")')
        if api_keys_link:
            await api_keys_link.click()
            await asyncio.sleep(4)
            
        print("Current URL:", page.url)
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/zcapi_tokens_page.png")
        
        # 查找新建 API Key 按钮
        new_key_btn = await page.query_selector('button:has-text("New API Key"), button:has-text("Create API Key"), button:has-text("新建"), button:has-text("添加")')
        if new_key_btn:
            print("Found new key button, clicking...")
            await new_key_btn.click()
            await asyncio.sleep(2)
            
            # 填入名称并点击提交
            name_inp = await page.query_selector('input[name="name"], input[placeholder*="name" i]')
            if name_inp:
                await name_inp.fill("Auto-GPM-Muling")
                
            submit_btn = await page.query_selector('button:has-text("Submit"), button:has-text("Save"), button:has-text("Confirm"), button:has-text("确定")')
            if submit_btn:
                print("Clicking submit button...")
                await submit_btn.click()
                await asyncio.sleep(4)
                
        # 截屏
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/zcapi_after_create_key.png")

asyncio.run(run())
