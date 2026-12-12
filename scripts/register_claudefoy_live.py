import asyncio
import requests
import json
import subprocess
from playwright.async_api import async_playwright

USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
EMAIL = "1378484330@qq.com"
BASE_URL = "https://claudefoy.com"

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        # 捕获请求响应
        async def on_resp(resp):
            if "api/user/register" in resp.url or "api/user/login" in resp.url:
                print(f"Intercepted [{resp.status}] {resp.url}: {await resp.text()}")
        page.on("response", on_resp)
        
        print("1. 打开注册页面...")
        await page.goto(f"{BASE_URL}/register", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 填入表单
        await page.fill('input[name="username"]', USERNAME)
        await page.fill('input[name="password"]', PASSWORD)
        await page.fill('input[name="confirmPassword"]', PASSWORD)
        
        print("2. 等待 Turnstile 自动完成...")
        turnstile_token = ""
        for _ in range(20):
            turnstile_token = await page.evaluate("""() => {
                const el = document.querySelector('[name="cf-turnstile-response"]');
                return el ? el.value : '';
            }""")
            if turnstile_token:
                print(f"✅ Turnstile Token: {turnstile_token[:30]}...")
                break
            await asyncio.sleep(1)
            
        print("3. 点击【创建账户】按钮...")
        btn = await page.query_selector('button:has-text("创建账户")')
        if btn:
            await btn.click()
            await asyncio.sleep(4)
            
        # 检查是否成功登录或需要再登录一次
        cookies = await context.cookies()
        session_cookie = next((c['value'] for c in cookies if 'session' in c['name'].lower()), None)
        
        ls = await page.evaluate("() => Object.assign({}, window.localStorage)")
        token = None
        for k in ["token", "user", "newapi_user"]:
            if k in ls:
                try:
                    ud = json.loads(ls[k])
                    token = ud.get("token") or ud.get("access_token")
                    if token:
                        break
                except:
                    token = ls[k]
                    
        print(f"Captured token: {token}, session: {session_cookie}")
        
        # 如果未自动登录，尝试调用登录
        if not token:
            print("尝试在页面直接登录...")
            await page.goto(f"{BASE_URL}/login", wait_until="domcontentloaded")
            await asyncio.sleep(2)
            u_inp = await page.query_selector('input[name="username"], input[placeholder*="用户名"]')
            p_inp = await page.query_selector('input[name="password"], input[placeholder*="密码"]')
            if u_inp and p_inp:
                await u_inp.fill(USERNAME)
                await p_inp.fill(PASSWORD)
                # 等待登录页面的 turnstile
                await asyncio.sleep(3)
                l_btn = await page.query_selector('button:has-text("登录"), button:has-text("继续")')
                if l_btn:
                    await l_btn.click()
                    await asyncio.sleep(4)
                    
            ls = await page.evaluate("() => Object.assign({}, window.localStorage)")
            for k in ["token", "user"]:
                if k in ls:
                    try:
                        ud = json.loads(ls[k])
                        token = ud.get("token") or ud.get("access_token")
                    except:
                        token = ls[k]

        print("Final token:", token)
        await page.close()
        return token

token = asyncio.run(main())
print("Token result:", token)
