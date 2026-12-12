import asyncio
import sys
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        
        await page.goto("https://91tokenai.top/sign-up", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        inputs = await page.query_selector_all("input")
        for i, inp in enumerate(inputs):
            name = await inp.get_attribute("name") or ""
            placeholder = await inp.get_attribute("placeholder") or ""
            vis = await inp.is_visible()
            box = await inp.bounding_box()
            print(f"Input {i}: name='{name}', placeholder='{placeholder}', visible={vis}, box={box}", flush=True)
            
        await page.close()

if __name__ == "__main__":
    asyncio.run(run())
