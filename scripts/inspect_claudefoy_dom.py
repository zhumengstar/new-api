import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        page = await browser.contexts[0].new_page()
        await page.goto("https://claudefoy.com/register", wait_until="domcontentloaded")
        await asyncio.sleep(3)
        
        inputs = await page.query_selector_all("input")
        print("Inputs:", len(inputs))
        for inp in inputs:
            p = await inp.get_attribute("placeholder")
            n = await inp.get_attribute("name")
            print(f"Input: name={n}, placeholder={p}")
            
        buttons = await page.query_selector_all("button")
        print("Buttons:", len(buttons))
        for b in buttons:
            txt = await b.inner_text()
            print(f"Button: text='{txt.strip()}'")
            
        await page.close()

asyncio.run(run())
