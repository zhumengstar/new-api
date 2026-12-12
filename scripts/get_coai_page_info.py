import asyncio
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        b = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = b.contexts[0].pages[0]
        
        btns = await page.evaluate("""() => {
            return Array.from(document.querySelectorAll("button")).map(b => b.innerText);
        }""")
        print("Buttons on page:", btns)
        
        forms = await page.evaluate("""() => {
            return Array.from(document.querySelectorAll("form")).map(f => f.action);
        }""")
        print("Forms:", forms)
        
        # Check turnstile container
        ts = await page.evaluate("""() => {
            const el = document.querySelector(".cf-turnstile") || document.querySelector("[data-sitekey]");
            return el ? el.outerHTML : "NO TS CONTAINER";
        }""")
        print("TS Container:", ts)

asyncio.run(main())
