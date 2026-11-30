import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        
        await page.goto("https://91tokenai.top/sign-up", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 逐字输入
        u_inp = await page.query_selector('input[name="username"]')
        await u_inp.click()
        await page.keyboard.type("u1378484330", delay=30)
        
        p_inp = await page.query_selector('input[name="password"]')
        await p_inp.click()
        await page.keyboard.type("1378484330@qq.com", delay=30)
        
        p2_inp = await page.query_selector('input[name="confirmPassword"]')
        await p2_inp.click()
        await page.keyboard.type("1378484330@qq.com", delay=30)
        
        e_inp = await page.query_selector('input[name="email"]')
        await e_inp.click()
        await page.keyboard.type("1378484330@qq.com", delay=30)
        
        await asyncio.sleep(1)
        btn = await page.query_selector('button:has-text("Send code")')
        is_disabled = await btn.is_disabled()
        print(f"After realistic typing, Send code is_disabled: {is_disabled}")
        
        # 检查页面所有 Turnstile 容器
        cf_elements = await page.query_selector_all('[class*="turnstile"], [id*="turnstile"], [name="cf-turnstile-response"]')
        print(f"Turnstile elements found: {len(cf_elements)}")
        for el in cf_elements:
            tag = await page.evaluate("e => e.tagName + '.' + e.className", el)
            print(" - CF element:", tag)
            
        await page.close()

asyncio.run(run())
