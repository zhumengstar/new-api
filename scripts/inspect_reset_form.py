import asyncio
from playwright.async_api import async_playwright

RESET_URL = "https://a6api.vip/?email=1378484330@qq.com&token=a26f4c6fdb8c46459c47b8974402d104#/reset-confirm"

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        await page.goto(RESET_URL, wait_until="domcontentloaded")
        await asyncio.sleep(3)
        
        form_text = await page.evaluate("""() => {
            const modal = document.querySelector('.modal, .auth-modal, [role="dialog"], form');
            return modal ? modal.innerText : document.body.innerText;
        }""")
        print("Page text snippet:\n", form_text[:600])
        
        inputs = await page.query_selector_all("input")
        for inp in inputs:
            p = await inp.get_attribute("placeholder")
            t = await inp.get_attribute("type")
            v = await inp.get_attribute("value")
            print(f"Input: type={t}, placeholder={p}, value={v}")
            
        await page.close()

asyncio.run(run())
