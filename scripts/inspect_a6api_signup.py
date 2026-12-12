import asyncio
import sys
from playwright.async_api import async_playwright

sys.stdout.reconfigure(line_buffering=True)

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        
        print("Navigating to https://a6api.vip ...")
        await page.goto("https://a6api.vip", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 点击 Sign Up 按钮唤起弹窗
        signup_btn = await page.query_selector('button:has-text("Sign Up"), a:has-text("Sign Up"), button:has-text("注册")')
        if signup_btn:
            print(f"Clicking: '{await signup_btn.inner_text()}'...")
            await signup_btn.click()
            await asyncio.sleep(2)
            
        inputs = await page.query_selector_all("input")
        print(f"Inputs count: {len(inputs)}")
        for inp in inputs:
            p_holder = await inp.get_attribute("placeholder")
            n = await inp.get_attribute("name")
            t = await inp.get_attribute("type")
            print(f" - Input: name={n}, placeholder={p_holder}, type={t}")
            
        imgs = await page.query_selector_all('img[src*="data:image"], svg')
        print(f"Captchas count: {len(imgs)}")
        
        await page.close()

asyncio.run(run())
