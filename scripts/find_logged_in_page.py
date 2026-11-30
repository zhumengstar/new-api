import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        ctx = browser.contexts[0]
        print(f"Total open pages: {len(ctx.pages)}")
        for i, pg in enumerate(ctx.pages):
            url = pg.url
            title = await pg.title()
            print(f"Page {i}: {url} | {title}")
            
        # 寻找带有 a6api 的页面
        a6_page = next((pg for pg in ctx.pages if "a6api" in pg.url and "login" not in pg.url), None)
        if a6_page:
            print("Found a6 page:", a6_page.url)
            # 点击 Console 按钮
            console_btn = await a6_page.query_selector('button:has-text("Console"), a:has-text("Console"), [role="button"]:has-text("Console")')
            if console_btn:
                print("Clicking Console button...")
                await console_btn.click()
                await asyncio.sleep(3)
                print("After clicking Console, URL:", a6_page.url)

asyncio.run(run())
