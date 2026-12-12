import asyncio
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        b = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = b.contexts[0]
        await context.grant_permissions(["clipboard-read", "clipboard-write"])
        page = context.pages[0]
        
        # Click "Mark all as read"
        btn = page.locator("button:has-text('Mark all as read')")
        if await btn.count() > 0:
            print("Clicking Mark all as read...")
            await btn.click()
            await page.wait_for_timeout(1500)
            
        btn_confirm = page.locator("button:has-text('I have read and confirm')")
        if await btn_confirm.count() > 0:
            print("Clicking I have read and confirm...")
            await btn_confirm.click()
            await page.wait_for_timeout(1500)
            
        print("Overlay dismissed!")
        
        # Click the key button directly
        key_btn = page.locator("button:has-text('sk-')").first
        if await key_btn.count() > 0:
            print("Clicking key button...")
            await key_btn.click()
            await page.wait_for_timeout(1000)
            
        clip = await page.evaluate("() => navigator.clipboard.readText()")
        print(">>> Clipboard content:", clip)
        
        # Also check View button
        view_btn = page.locator("button:has-text('View')").first
        if await view_btn.count() > 0:
            print("Clicking View button...")
            await view_btn.click()
            await page.wait_for_timeout(1000)
            # Check what popped up
            popups = await page.evaluate("""() => {
                const el = document.querySelector('[role=\"menu\"]') || document.querySelector('[role=\"dialog\"]');
                return el ? el.innerText : 'NO POPUP';
            }""")
            print("Popup after View:", popups)
            
            # Click copy if in menu
            copy_item = page.locator("[role=menuitem]:has-text('Copy')")
            if await copy_item.count() > 0:
                print("Clicking Copy menuitem...")
                await copy_item.click()
                await page.wait_for_timeout(500)
                clip = await page.evaluate("() => navigator.clipboard.readText()")
                print(">>> Clipboard after Copy menuitem:", clip)

asyncio.run(main())
