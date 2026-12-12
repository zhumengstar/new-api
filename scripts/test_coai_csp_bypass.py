import asyncio
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        b = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = b.contexts[0]
        page = context.pages[0]
        
        # Intercept route and strip CSP
        async def handle_route(route):
            try:
                response = await route.fetch()
                headers = {k: v for k, v in response.headers.items() if "content-security-policy" not in k.lower()}
                await route.fulfill(response=response, headers=headers)
            except Exception as e:
                await route.continue_()
                
        await page.route("**/*", handle_route)
        print("CSP stripping route installed!")
        
        await page.goto("https://coai.fjk.qzz.io/sign-in", wait_until="domcontentloaded")
        await page.wait_for_timeout(3000)
        
        # Check turnstile
        ts_loc = page.locator("[name=cf-turnstile-response]")
        print("Turnstile count:", await ts_loc.count())
        
        # Check if iframe is present now
        iframes = await page.evaluate("""() => Array.from(document.querySelectorAll("iframe")).map(f => f.src)""")
        print("Iframes on page:", iframes)
        
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/coai_no_csp.png")
        await page.unroute("**/*")

asyncio.run(main())
