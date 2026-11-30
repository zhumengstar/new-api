import asyncio
import json
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        page = await browser.contexts[0].new_page()
        
        page.on("response", lambda r: print("API:", r.status, r.url) if "api" in r.url else None)
        
        print("Navigating to claudefoy.com/login...")
        await page.goto("https://claudefoy.com/login", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        inputs = await page.query_selector_all("input")
        for inp in inputs:
            n = await inp.get_attribute("name")
            p = await inp.get_attribute("placeholder")
            print(f"Input: name={n}, placeholder={p}")
            
        buttons = await page.query_selector_all("button")
        for b in buttons:
            txt = await b.inner_text()
            print(f"Button: text='{txt.strip()}'")
            
        # 填写并等待 turnstile
        await page.fill('input[name="username"]', "u1378484330")
        await page.fill('input[name="password"]', "1378484330@qq.com")
        
        print("Waiting for turnstile...")
        for _ in range(15):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                print("Turnstile ready!")
                break
            await asyncio.sleep(1)
            
        # 点击登录按钮
        login_btn = await page.query_selector('button:has-text("登录"), button:has-text("Sign In"), button:has-text("Log in")')
        if not login_btn:
            # 找到最后一个有文字的按钮
            for b in reversed(buttons):
                t = (await b.inner_text()).strip()
                if t and "注册" not in t:
                    login_btn = b
                    break
                    
        if login_btn:
            print(f"Clicking button: '{await login_btn.inner_text()}'...")
            await login_btn.click()
            await asyncio.sleep(4)
            
        cookies = await browser.contexts[0].cookies()
        print("Cookies:", [(c['name'], c['value'][:20]) for c in cookies if 'claudefoy' in c.get('domain', '')])
        
        ls = await page.evaluate("() => Object.assign({}, window.localStorage)")
        print("LocalStorage keys:", list(ls.keys()))
        for k, v in ls.items():
            if any(x in k.lower() for x in ['user', 'token', 'auth']):
                print(f"Key {k}: {v[:200]}")
                
        await page.close()

asyncio.run(run())
