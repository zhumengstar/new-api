import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        await page.goto("https://a6api.vip/#/token", wait_until="domcontentloaded")
        await asyncio.sleep(3)
        
        body_text = await page.evaluate("() => document.body.innerText")
        print("Page Body Text:\n", body_text[:1200])
        await page.close()

asyncio.run(run())
