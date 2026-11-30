import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        print("Navigating to https://tokenshengsheng.com/keys on server Chrome...")
        await page.goto("https://tokenshengsheng.com/keys", wait_until="domcontentloaded")
        await asyncio.sleep(3)
        print("Final URL:", page.url)
        print("Title:", await page.title())
        
        buttons = await page.query_selector_all("button, [role='button']")
        print(f"Buttons count: {len(buttons)}")
        for b in buttons:
            txt = (await b.inner_text()).strip().replace('\n', ' ')
            if txt:
                print(f" - Button: '{txt}'")
                
        rows = await page.query_selector_all("tr")
        print(f"Rows count: {len(rows)}")
        for r in rows:
            print("Row:", (await r.inner_text()).replace('\n', ' | '))
            
        await page.close()

asyncio.run(run())
