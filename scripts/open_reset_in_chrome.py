import asyncio
from playwright.async_api import async_playwright

RESET_URL = "https://a6api.vip/user/reset?email=1378484330@qq.com&token=a26f4c6fdb8c46459c47b8974402d104"

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        
        print("Opening reset link in server Chrome...")
        await page.goto(RESET_URL, wait_until="domcontentloaded")
        await asyncio.sleep(2)
        print("URL:", page.url)
        print("Title:", await page.title())
        
        inputs = await page.query_selector_all("input")
        print(f"Inputs count: {len(inputs)}")
        for inp in inputs:
            p = await inp.get_attribute("placeholder")
            t = await inp.get_attribute("type")
            print(f" - Input: placeholder={p}, type={t}")
            
        buttons = await page.query_selector_all("button")
        for b in buttons:
            txt = (await b.inner_text()).strip()
            print(f" - Button: '{txt}'")
            
        await page.close()

asyncio.run(run())
