import asyncio
import time
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        
        t0 = time.time()
        print(f"[{time.time()-t0:.2f}] goto /sign-up...", flush=True)
        await page.goto("https://91tokenai.top/sign-up", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        print(f"[{time.time()-t0:.2f}] typing username...", flush=True)
        user_inp = await page.wait_for_selector('input[name="username"]', timeout=3000)
        await user_inp.click(timeout=3000)
        await page.keyboard.type("u1378484330", delay=20)
        
        print(f"[{time.time()-t0:.2f}] typing password...", flush=True)
        pwd_inp = await page.wait_for_selector('input[name="password"]', timeout=3000)
        await pwd_inp.click(timeout=3000)
        await page.keyboard.type("1378484330@qq.com", delay=20)
        
        print(f"[{time.time()-t0:.2f}] typing confirmPassword...", flush=True)
        cpwd_inp = await page.wait_for_selector('input[name="confirmPassword"]', timeout=3000)
        await cpwd_inp.click(timeout=3000)
        await page.keyboard.type("1378484330@qq.com", delay=20)
        
        print(f"[{time.time()-t0:.2f}] typing email...", flush=True)
        email_inp = await page.wait_for_selector('input[name="email"]', timeout=3000)
        await email_inp.click(timeout=3000)
        await page.keyboard.type("1378484330@qq.com", delay=20)
        
        print(f"[{time.time()-t0:.2f}] all fields typed!", flush=True)
        await page.close()

asyncio.run(run())
