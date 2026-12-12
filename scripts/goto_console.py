import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        await page.goto("https://a6api.vip/#/token", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 点击用户头像
        user_btn = await page.query_selector('button:has-text("u1378484330"), div:has-text("u1378484330")')
        if user_btn:
            await user_btn.click()
            await asyncio.sleep(1)
            
        console_item = await page.query_selector('[role="menuitem"]:has-text("Console"), div:has-text("Console")')
        if console_item:
            print("Clicking Console menu item...")
            await console_item.click()
            await asyncio.sleep(3)
            print("Current URL:", page.url)
            
        # 打印左侧边栏菜单
        menus = await page.query_selector_all('nav a, aside a, .arco-menu-item, [role="menuitem"]')
        print(f"Menus found: {len(menus)}")
        for m in menus:
            txt = (await m.inner_text()).strip()
            href = await m.get_attribute("href")
            print(f" - Menu: '{txt}' -> {href}")
            
        await page.close()

asyncio.run(run())
