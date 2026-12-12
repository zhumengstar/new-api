import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        await page.goto("https://a6api.vip", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 打印弹窗内容
        overlay_text = await page.evaluate("""() => {
            const el = document.querySelector('.modal-overlay.open, [role="dialog"]');
            return el ? el.innerText : 'NO_OVERLAY';
        }""")
        print("Overlay Text:\n", overlay_text)
        
        # 寻找关闭按钮
        close_btn = await page.query_selector('.modal-overlay button, .modal-close, button:has-text("关闭"), button:has-text("Close"), button:has-text("我知道了")')
        if close_btn:
            print("Found close button:", await close_btn.inner_text())
            
        await page.close()

asyncio.run(run())
