import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        await page.goto("https://tokenshengsheng.com/register", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        inputs = await page.query_selector_all("input")
        print(f"Inputs count: {len(inputs)}")
        for inp in inputs:
            p = await inp.get_attribute("placeholder")
            t = await inp.get_attribute("type")
            print(f" - Input: placeholder={p}, type={t}")
            
        buttons = await page.query_selector_all("button")
        print(f"Buttons count: {len(buttons)}")
        for b in buttons:
            txt = (await b.inner_text()).strip().replace('\n', ' ')
            print(f" - Button: '{txt}'")
            
        await page.close()

asyncio.run(run())
