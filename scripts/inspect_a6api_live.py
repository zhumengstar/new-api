import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        print("Opening https://a6api.vip on server Chrome...")
        await page.goto("https://a6api.vip", wait_until="domcontentloaded")
        await asyncio.sleep(3)
        print("Title:", await page.title())
        print("URL:", page.url)
        
        # 查找登录/注册相关按钮
        buttons = await page.query_selector_all("button, a")
        for b in buttons:
            txt = (await b.inner_text()).strip()
            if any(k in txt for k in ["登录", "注册", "Sign", "Log", "控制台"]):
                print(f" - Action element: '{txt}'")
                
        await page.close()

asyncio.run(run())
