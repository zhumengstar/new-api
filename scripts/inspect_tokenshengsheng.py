import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0] if context.pages else await context.new_page()
        
        await page.goto("https://tokenshengsheng.com/register", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 查找图片或 SVG
        imgs = await page.query_selector_all("img, svg")
        print(f"Total img/svg on page: {len(imgs)}")
        for img in imgs:
            src = await img.get_attribute("src") or ""
            cls = await img.get_attribute("class") or ""
            tag = await img.evaluate("el => el.tagName")
            if "captcha" in src.lower() or "verification" in src.lower() or "captcha" in cls.lower() or "code" in cls.lower():
                print(f"Captcha element: tag={tag}, src={src[:80]}, class={cls}")
                
        # 查找页面请求或者 api
        print("Page URL:", page.url)
        print("Page title:", await page.title())

asyncio.run(run())
