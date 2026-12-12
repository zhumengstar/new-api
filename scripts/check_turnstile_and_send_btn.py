import asyncio
import sys
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        await page.goto("https://91tokenai.top/sign-up", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 打印当前 Turnstile inputs
        t_inputs = await page.evaluate("""() => {
            return Array.from(document.querySelectorAll('[name="cf-turnstile-response"]')).map(el => el.value);
        }""")
        print("Initial turnstile values:", t_inputs)
        
        # 填写用户名、密码、邮箱
        await page.focus('input[name="username"]')
        await page.keyboard.type("u1378484330", delay=20)
        
        await page.focus('input[name="password"]')
        await page.keyboard.type("1378484330@qq.com", delay=20)
        
        await page.focus('input[name="confirmPassword"]')
        await page.keyboard.type("1378484330@qq.com", delay=20)
        
        await page.focus('input[name="email"]')
        await page.keyboard.type("1378484330@qq.com", delay=20)
        
        print("Inputs typed. Waiting 5s...")
        await asyncio.sleep(5)
        
        # 再次检查 Turnstile inputs
        t_inputs2 = await page.evaluate("""() => {
            return Array.from(document.querySelectorAll('[name="cf-turnstile-response"]')).map(el => el.value);
        }""")
        print("Turnstile values after typing:", [v[:15] + "..." if v else "EMPTY" for v in t_inputs2])
        
        # 检查 Send code 按钮状态
        send_btn_info = await page.evaluate("""() => {
            const btns = Array.from(document.querySelectorAll('button'));
            const s = btns.find(b => b.innerText.toLowerCase().includes('send'));
            if (!s) return null;
            return {
                text: s.innerText,
                disabled: s.disabled,
                ariaDisabled: s.getAttribute('aria-disabled'),
                dataset: s.dataset
            };
        }""")
        print("Send button info:", send_btn_info)
        
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/91token_typed_status.png")
        print("Saved screenshot to 91token_typed_status.png")
        
        await page.close()

if __name__ == "__main__":
    asyncio.run(run())
