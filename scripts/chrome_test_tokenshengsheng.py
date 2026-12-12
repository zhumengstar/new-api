import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        page.on("response", lambda r: print("API:", r.status, r.url) if "api" in r.url else None)
        
        print("Navigating to tokenshengsheng.com/register...")
        await page.goto("https://tokenshengsheng.com/register", wait_until="domcontentloaded")
        await asyncio.sleep(3)
        
        inputs = await page.query_selector_all("input")
        print(f"Inputs count: {len(inputs)}")
        for inp in inputs:
            p_holder = await inp.get_attribute("placeholder")
            t = await inp.get_attribute("type")
            print(f" - input: placeholder={p_holder}, type={t}")
            
        imgs = await page.query_selector_all("img, svg")
        print(f"Images/SVGs count: {len(imgs)}")
        for img in imgs:
            src = await img.get_attribute("src")
            if src and ("data:image" in src or "verification" in src or "captcha" in src):
                print(f" - captcha src: {src[:80]}...")
                
        await page.close()

asyncio.run(run())
