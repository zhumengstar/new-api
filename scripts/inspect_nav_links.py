import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        ctx = browser.contexts[0]
        page = next((pg for pg in ctx.pages if "claudefoy" in pg.url), None)
        if not page:
            return
            
        links = await page.query_selector_all("a")
        print("Links count:", len(links))
        for a in links:
            href = await a.get_attribute("href")
            txt = await a.inner_text()
            print(f" - Link: '{txt.strip()}' -> {href}")

asyncio.run(run())
