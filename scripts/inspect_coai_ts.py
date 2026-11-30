import asyncio
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        b = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = b.contexts[0].pages[0]
        print("Page URL:", page.url)
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/coai_signin.png")
        
        ts_info = await page.evaluate("""() => {
            const els = Array.from(document.querySelectorAll("[name=cf-turnstile-response], iframe[src*='cloudflare'], iframe[src*='challenges']"));
            return els.map(e => ({
                tag: e.tagName,
                name: e.getAttribute("name"),
                src: e.getAttribute("src"),
                val: e.value,
                rect: e.getBoundingClientRect()
            }));
        }""")
        print("TS Info:", ts_info)

asyncio.run(main())
