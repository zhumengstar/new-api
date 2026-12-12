import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        await page.goto("https://a6api.vip/login", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 寻找切换到注册的 Tab / Button
        tabs = await page.query_selector_all("button, [role='tab'], span, a")
        signup_trigger = None
        for t in tabs:
            txt = (await t.inner_text()).strip()
            if txt in ["Sign Up", "Sign up", "注册", "创建新账号"]:
                signup_trigger = t
                print(f"Found signup trigger: '{txt}'")
                break
                
        if signup_trigger:
            print("Clicking signup trigger...")
            await signup_trigger.click()
            await asyncio.sleep(2)
            
        # 再次检查 inputs 是否 visible
        inputs = await page.query_selector_all("input")
        visible_inputs = []
        for i, inp in enumerate(inputs):
            vis = await inp.is_visible()
            p = await inp.get_attribute("placeholder")
            if vis:
                visible_inputs.append((i, p))
        print("Visible inputs after switch:", visible_inputs)
        await page.close()

asyncio.run(run())
