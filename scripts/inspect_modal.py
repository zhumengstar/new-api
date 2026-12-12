import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        ctx = browser.contexts[0]
        page = next((pg for pg in ctx.pages if "claudefoy" in pg.url), None)
        if not page:
            return
            
        print("Page URL:", page.url)
        inputs = await page.query_selector_all("input")
        print("Inputs count:", len(inputs))
        for inp in inputs:
            n = await inp.get_attribute("name")
            p = await inp.get_attribute("placeholder")
            t = await inp.get_attribute("type")
            print(f" - Input: name={n}, placeholder={p}, type={t}")
            
        buttons = await page.query_selector_all("button")
        print("Buttons count:", len(buttons))
        for b in buttons:
            txt = await b.inner_text()
            print(f" - Button: text='{txt.strip()}'")

asyncio.run(run())
