import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        await page.goto("https://a6api.vip/login", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        inputs = await page.query_selector_all("input")
        print(f"Total Inputs: {len(inputs)}")
        for i, inp in enumerate(inputs):
            p = await inp.get_attribute("placeholder")
            t = await inp.get_attribute("type")
            n = await inp.get_attribute("name")
            print(f"[{i}] name={n}, type={t}, placeholder='{p}'")
            
        await page.close()

asyncio.run(run())
