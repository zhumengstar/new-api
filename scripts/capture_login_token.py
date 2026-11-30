import asyncio
import json
import subprocess
from playwright.async_api import async_playwright

BASE_URL = "https://claudefoy.com"

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        page = await browser.contexts[0].new_page()
        
        login_data = {}
        async def on_resp(resp):
            if "api/user/login" in resp.url and resp.status == 200:
                try:
                    data = await resp.json()
                    login_data.update(data)
                    print(">>> INTERCEPTED LOGIN DATA:", json.dumps(data, indent=2, ensure_ascii=False))
                except Exception as e:
                    print("Error parsing json:", e)
                    
        page.on("response", on_resp)
        await page.goto(f"{BASE_URL}/login", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        await page.fill('input[name="username"]', "u1378484330")
        await page.fill('input[name="password"]', "1378484330@qq.com")
        
        print("Waiting for turnstile...")
        for _ in range(15):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                break
            await asyncio.sleep(1)
            
        btn = await page.query_selector('button:has-text("登录")')
        if btn:
            await btn.click()
            await asyncio.sleep(4)
            
        await page.close()
        return login_data

data = asyncio.run(run())
if data.get("success"):
    u_info = data.get("data", {})
    # 提取 token
    token = u_info.get("token") or u_info.get("access_token")
    print("🎉 REAL ACCESS TOKEN:", token)
