import asyncio
import time
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp('http://127.0.0.1:19222')
        page = await browser.contexts[0].new_page()
        await page.goto('https://91tokenai.top/sign-up', wait_until='domcontentloaded')
        
        print("Waiting for username input...", flush=True)
        user_inp = await page.wait_for_selector('input[name="username"]', timeout=15000)
        
        # 逐字输入
        print("Typing username...", flush=True)
        await user_inp.click()
        await page.keyboard.type("u1378484330", delay=20)
        
        print("Typing password...", flush=True)
        pwd_inp = await page.query_selector('input[name="password"]')
        await pwd_inp.click()
        await page.keyboard.type("1378484330@qq.com", delay=20)
        
        print("Typing confirmPassword...", flush=True)
        cpwd_inp = await page.query_selector('input[name="confirmPassword"]')
        await cpwd_inp.click()
        await page.keyboard.type("1378484330@qq.com", delay=20)
        
        print("Typing email...", flush=True)
        email_inp = await page.query_selector('input[name="email"]')
        await email_inp.click()
        await page.keyboard.type("1378484330@qq.com", delay=20)
        
        await asyncio.sleep(2)
        
        # 点击 Turnstile 1
        print("Clicking Turnstile 1 at (1040, 895)...", flush=True)
        await page.mouse.click(1040, 895)
        
        # 轮询 10 次检查 Send code 按钮状态与 Turnstile 响应
        for i in range(12):
            await asyncio.sleep(1)
            vals = await page.evaluate("() => Array.from(document.querySelectorAll('[name=\"cf-turnstile-response\"]')).map(e => e.value)")
            btn_state = await page.evaluate("""() => {
                const btns = Array.from(document.querySelectorAll('button'));
                const b = btns.find(x => x.innerText.toLowerCase().includes('send'));
                return b ? {text: b.innerText, disabled: b.disabled} : null;
            }""")
            print(f"Sec {i}: Turnstile={bool(vals and vals[0])}, SendBtn={btn_state}", flush=True)
            if btn_state and not btn_state.get('disabled'):
                print("🎉 SEND BUTTON IS ENABLED!", flush=True)
                break
                
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/91token_send_state.png")
        print("Saved screenshot to 91token_send_state.png", flush=True)
        await page.close()

asyncio.run(run())
