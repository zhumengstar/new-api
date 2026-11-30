import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        await page.goto("https://a6api.vip/#/token", wait_until="domcontentloaded")
        await asyncio.sleep(3)
        print("Final URL:", page.url)
        print("Page Title:", await page.title())
        
        links = await page.query_selector_all("a, button")
        for l in links[:20]:
            h = await l.get_attribute("href")
            txt = (await l.inner_text()).strip()
            if txt:
                print(f" - [{txt}] -> {h}")
                
        await page.close()

asyncio.run(run())
