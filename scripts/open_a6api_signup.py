import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        await page.goto("https://a6api.vip", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        btn = await page.query_selector('button:has-text("Sign Up"), a:has-text("Sign Up")')
        if btn:
            print("Force clicking Sign Up...")
            await btn.click(force=True)
            await asyncio.sleep(2)
            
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
            txt = (await b.inner_text()).strip().replace('\n', ' ')
            if txt:
                print(f" - Button: '{txt}'")
                
        await page.close()

asyncio.run(run())
