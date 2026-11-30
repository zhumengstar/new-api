import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        page = await browser.contexts[0].new_page()
        
        async def on_resp(resp):
            if "api" in resp.url:
                try:
                    print(f"API Resp [{resp.status}] {resp.url}: {await resp.text()}")
                except:
                    pass
        page.on("response", on_resp)
        
        await page.goto("https://coai.fjk.qzz.io/sign-in", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        await page.fill('input[name="username"]', "u1378484330")
        await page.fill('input[name="password"]', "1378484330@qq.com")
        
        for _ in range(15):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                break
            await asyncio.sleep(1)
            
        btn = await page.query_selector('button:has-text("登录")')
        if btn:
            await btn.click()
            await asyncio.sleep(3)
            
        # 打印页面上的 toast 或 alert
        alerts = await page.evaluate("""() => {
            const res = [];
            document.querySelectorAll('.arco-notification, .arco-message, [role="alert"]').forEach(el => {
                res.push(el.innerText);
            });
            return res;
        }""")
        print("Page Alerts:", alerts)
        await page.close()

asyncio.run(run())
