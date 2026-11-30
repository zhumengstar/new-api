import asyncio
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        b = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = b.contexts[0].pages[0]
        
        print("Connected to:", page.url)
        # Inject TS container
        res = await page.evaluate("""() => {
            if (!document.getElementById("custom-ts-container")) {
                const c = document.createElement("div");
                c.id = "custom-ts-container";
                c.style.position = "fixed";
                c.style.bottom = "20px";
                c.style.right = "20px";
                c.style.zIndex = "99999";
                c.style.background = "white";
                c.style.padding = "10px";
                document.body.appendChild(c);
            }
            try {
                window.__ts_token = null;
                const widgetId = window.turnstile.render("#custom-ts-container", {
                    sitekey: "0x4AAAAAADr6B8KqS0CCi4II",
                    callback: (t) => { window.__ts_token = t; }
                });
                return {widgetId: widgetId};
            } catch(e) {
                return {error: e.toString()};
            }
        }""")
        print("Render result:", res)
        await page.wait_for_timeout(2000)
        
        # Click the rendered Turnstile
        loc = page.locator("#custom-ts-container").locator("iframe, [name=cf-turnstile-response], div").first
        if await loc.count() > 0:
            print("Clicking custom turnstile container...")
            await loc.click(position={"x": 30, "y": 32})
            
        for _ in range(15):
            await page.wait_for_timeout(1000)
            token = await page.evaluate("() => window.__ts_token || document.querySelector(\"#custom-ts-container [name=cf-turnstile-response]\")?.value || ''")
            if token:
                print(">>> PROGRAMMATIC TURNSTILE SOLVED! Length:", len(token))
                print("Token preview:", token[:30])
                with open("/tmp/coai_ts.txt", "w") as f:
                    f.write(token)
                break
        else:
            print("Timed out waiting for custom Turnstile")

asyncio.run(main())
