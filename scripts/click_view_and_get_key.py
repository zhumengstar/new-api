import asyncio
import json
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        await context.grant_permissions(["clipboard-read", "clipboard-write"])
        page = context.pages[0]
        
        print("Connected to:", page.url)
        
        # Monitor all responses
        async def on_response(response):
            try:
                url = response.url
                if "/token" in url or "/key" in url:
                    txt = await response.text()
                    print(f"[NET RESP] {url} -> {txt[:200]}")
            except:
                pass
        page.on("response", on_response)
        
        # Dismiss any modal if present
        confirm_btn = page.locator("button:has-text('I have read and confirm')")
        if await confirm_btn.count() > 0:
            print("Dismissing confirm modal...")
            await confirm_btn.click()
            await page.wait_for_timeout(1000)
            
        # Try clicking "View"
        view_btn = page.locator("button:has-text('View')").first
        if await view_btn.count() > 0:
            print("Clicking View button...")
            await view_btn.click()
            await page.wait_for_timeout(2000)
            
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/91token_after_view_click.png")
        
        # Check if a dialog or modal opened
        dialog_text = await page.evaluate("""() => {
            const dialog = document.querySelector('[role=\"dialog\"]');
            return dialog ? dialog.innerText : null;
        }""")
        print("Dialog text:", dialog_text)
        
        # Try clicking the token button itself (often copies)
        key_btn = page.locator("button:has-text('sk-')").first
        if await key_btn.count() > 0:
            print("Clicking key button directly...")
            await key_btn.click()
            await page.wait_for_timeout(1000)
            
        clip = await page.evaluate("() => navigator.clipboard.readText()")
        print("Clipboard content:", clip)
        
        # Check input elements in dialog
        dialog_inputs = await page.evaluate("""() => {
            return Array.from(document.querySelectorAll('[role=\"dialog\"] input')).map(i => ({
                placeholder: i.placeholder,
                value: i.value,
                type: i.type
            }));
        }""")
        print("Dialog inputs:", dialog_inputs)

if __name__ == "__main__":
    asyncio.run(main())
