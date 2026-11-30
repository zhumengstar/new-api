import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        page = await browser.contexts[0].new_page()
        await page.goto("https://foxrouter.org/sign-in", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        buttons = await page.query_selector_all("button, [role='tab'], a")
        print("Buttons/Tabs count:", len(buttons))
        for b in buttons:
            txt = (await b.inner_text()).strip().replace('\n', ' ')
            if txt:
                print(f" - Element: '{txt}'")
        await page.close()

asyncio.run(run())
