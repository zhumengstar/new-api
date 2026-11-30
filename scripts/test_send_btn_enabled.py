import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        
        print("1. 打开 91tokenai.top/sign-up ...")
        await page.goto("https://91tokenai.top/sign-up", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 填入表单
        await page.fill('input[name="username"]', "u1378484330")
        await page.fill('input[name="password"]', "1378484330@qq.com")
        await page.fill('input[name="confirmPassword"]', "1378484330@qq.com")
        
        email_inp = await page.query_selector('input[name="email"], input[type="email"]')
        await email_inp.fill("1378484330@qq.com")
        await email_inp.dispatch_event("input")
        await email_inp.dispatch_event("change")
        await email_inp.dispatch_event("blur")
        
        # 勾选复选框
        for cb in await page.query_selector_all('input[type="checkbox"]'):
            try:
                await cb.check(force=True)
            except:
                pass
                
        print("2. 先等待 Turnstile 完成...")
        for i in range(15):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                print(f"Turnstile ready at second {i}!")
                break
            await asyncio.sleep(1)
            
        # 查找发送验证码按钮
        btn = await page.query_selector('button:has-text("Get Verification Code"), button:has-text("获取验证码"), button:has-text("Send")')
        if btn:
            is_disabled = await btn.is_disabled()
            print(f"Send button text: '{await btn.inner_text()}', is_disabled: {is_disabled}")
            if not is_disabled:
                print("Clicking enabled send button...")
                await btn.click()
                await asyncio.sleep(3)
                print("Clicked successfully!")
            else:
                # 打印按钮的 html 属性
                attrs = await page.evaluate("el => el.outerHTML", btn)
                print("Button outerHTML:", attrs)
                
        await page.close()

asyncio.run(run())
