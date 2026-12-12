import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp('http://127.0.0.1:19222')
        page = await browser.contexts[0].new_page()
        await page.goto('https://91tokenai.top/sign-up', wait_until='domcontentloaded')
        await asyncio.sleep(4)
        
        # 截屏前
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/turnstile_before_click.png")
        
        # 点击 Frame 1: x=1040, y=895
        print("Clicking Turnstile 1 checkbox at (1040, 895)...")
        await page.mouse.click(1040, 895)
        await asyncio.sleep(3)
        
        # 点击 Frame 2: x=1040, y=995
        print("Clicking Turnstile 2 checkbox at (1040, 995)...")
        await page.mouse.click(1040, 995)
        await asyncio.sleep(4)
        
        # 截屏后
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/turnstile_after_click.png")
        
        # 查看 Turnstile values
        vals = await page.evaluate('''() => {
            return Array.from(document.querySelectorAll('[name=\"cf-turnstile-response\"]')).map(e => e.value);
        }''')
        print("Turnstile values after clicks:", [v[:20] + "..." if v else "EMPTY" for v in vals])
        
        await page.close()

asyncio.run(run())
