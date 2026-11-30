import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        for i, ctx in enumerate(browser.contexts):
            print(f"Context {i}: {len(ctx.pages)} pages")
            for j, page in enumerate(ctx.pages):
                print(f"  Page {j}: {page.url} ({await page.title()})")

asyncio.run(run())
