import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        ctx = browser.contexts[0]
        page = ctx.pages[0]
        print("Page 0 URL:", page.url)
        print("Page 0 Title:", await page.title())
        
        inputs = await page.query_selector_all("input")
        print("Inputs count:", len(inputs))
        for inp in inputs:
            n = await inp.get_attribute("name")
            p = await inp.get_attribute("placeholder")
            t = await inp.get_attribute("type")
            v = await inp.get_attribute("value")
            print(f" - Input: name={n}, placeholder={p}, type={t}, value={v[:20] if v else ''}")
            
        turnstile_token = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
        print("Turnstile Token:", turnstile_token[:30] if turnstile_token else "None")

asyncio.run(run())
