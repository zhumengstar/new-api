import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        await page.goto("https://a6api.vip/#/token", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        btn = await page.query_selector('button:has-text("Console"), a:has-text("Console")')
        if btn:
            print("Clicking Console...")
            await btn.click()
            await asyncio.sleep(3)
            print("URL after click Console:", page.url)
            
        menu_items = await page.query_selector_all('[role="menuitem"], a, button')
        for m in menu_items:
            t = (await m.inner_text()).strip()
            if any(k in t for k in ["API", "Key", "Token", "密钥", "令牌"]):
                print(f" - Found item: '{t}'")
                
        await page.close()

asyncio.run(run())
