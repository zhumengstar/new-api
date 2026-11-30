import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        ctx = browser.contexts[0]
        for i, pg in enumerate(ctx.pages):
            if "coai" in pg.url:
                print(f"Page {i}: {pg.url} - {await pg.title()}")
                links = await pg.query_selector_all("a")
                for a in links[:15]:
                    h = await a.get_attribute("href")
                    t = await a.inner_text()
                    print(f"  Link: '{t.strip()}' -> {h}")

asyncio.run(run())
