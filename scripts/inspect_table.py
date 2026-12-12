import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        ctx = browser.contexts[0]
        page = next((pg for pg in ctx.pages if "claudefoy" in pg.url), None)
        if not page:
            return
            
        rows = await page.query_selector_all("tr")
        print("Rows count:", len(rows))
        for r in rows:
            print("Row text:", (await r.inner_text()).replace('\n', ' | '))

asyncio.run(run())
