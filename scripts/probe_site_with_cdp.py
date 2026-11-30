import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        # 监听请求
        page.on("response", lambda r: print(f"Response: {r.status} {r.url}") if "api" in r.url else None)
        
        print("Navigating to a6api.vip/login...")
        await page.goto("https://a6api.vip/login", wait_until="domcontentloaded", timeout=30000)
        await asyncio.sleep(3)
        
        content = await page.content()
        print("Page Title:", await page.title())
        
        # 寻找验证码图片或元素
        inputs = await page.query_selector_all("input")
        print(f"Found {len(inputs)} inputs:")
        for inp in inputs:
            name = await inp.get_attribute("name")
            placeholder = await inp.get_attribute("placeholder")
            t = await inp.get_attribute("type")
            print(f" - input: name={name}, placeholder={placeholder}, type={t}")
            
        await page.close()

asyncio.run(run())
