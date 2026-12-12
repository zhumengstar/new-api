import asyncio
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        b = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = b.contexts[0]
        page = context.pages[0]
        
        # Press Escape multiple times
        await page.keyboard.press("Escape")
        await page.keyboard.press("Escape")
        await page.wait_for_timeout(1000)
        
        # Locate the button with sk-
        sk_btn = page.locator("button:has-text('sk-')").first
        print("sk_btn count:", await sk_btn.count())
        
        # Click sk- button
        await sk_btn.click()
        await page.wait_for_timeout(1000)
        
        # Screenshot
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/91token_popover.png")
        
        # Check all visible popovers or dialogs
        html = await page.evaluate("""() => {
            const els = document.querySelectorAll('[data-slot=\"popover-content\"], [role=\"dialog\"], [role=\"menu\"], [data-slot=\"tooltip-content\"]');
            return Array.from(els).map(e => ({tag: e.tagName, text: e.innerText, html: e.outerHTML}));
        }""")
        print("Visible popovers/dialogs:", html)

asyncio.run(main())
