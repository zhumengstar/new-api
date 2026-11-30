import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        await page.goto("https://a6api.vip/#/token", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 寻找右上角的用户按钮
        user_btn = await page.query_selector('button:has-text("u1378484330"), div:has-text("u1378484330")')
        if user_btn:
            print("Clicking user avatar...")
            await user_btn.click()
            await asyncio.sleep(1.5)
            
        items = await page.query_selector_all('a, button, [role="menuitem"]')
        for it in items:
            t = (await it.inner_text()).strip()
            h = await it.get_attribute("href")
            if any(k in t for k in ["Token", "令牌", "密钥", "Key", "Console", "控制台", "Dashboard"]):
                print(f"Menu item: '{t}' -> {h}")
                
        await page.close()

asyncio.run(run())
