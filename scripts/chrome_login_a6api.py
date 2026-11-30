import asyncio
import base64
import re
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        # 拦截 /api/user/login 响应
        async def handle_response(response):
            if "api/user/login" in response.url:
                print(">>> LOGIN API RESPONSE:", response.status, await response.text())
        page.on("response", handle_response)
        
        print("Navigating to https://a6api.vip/login ...")
        await page.goto("https://a6api.vip/login", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 清除遮罩
        await page.evaluate("""() => {
            document.querySelectorAll('.arco-modal, .auth-window-overlay, .semi-modal').forEach(e => e.remove());
        }""")
        
        # 查找验证码图片 (svg 或 img)
        captcha_img = await page.query_selector('img[src^="data:image/svg"], svg')
        captcha_code = ""
        if captcha_img:
            src = await captcha_img.get_attribute("src")
            if src and "base64," in src:
                b64 = src.split("base64,")[1]
                svg_text = base64.b64decode(b64).decode("utf-8", errors="ignore")
                chars = re.findall(r'>([a-zA-Z0-9])</text>', svg_text)
                captcha_code = "".join(chars)
                print(f"Extracted captcha from UI: {captcha_code}")
                
        user_input = await page.query_selector('input[placeholder*="用户名或邮箱"]')
        pwd_input = await page.query_selector('input[placeholder*="密码"]')
        code_input = await page.query_selector('input[placeholder*="图形验证码"]')
        
        if user_input and pwd_input and code_input:
            await user_input.fill("1378484330@qq.com")
            await pwd_input.fill("1378484330@qq.com")
            await code_input.fill(captcha_code)
            print("Filled inputs. Clicking login button...")
            
            # 点击登录按钮
            btn = await page.query_selector('button:has-text("登录")')
            if btn:
                await btn.click()
                await asyncio.sleep(4)
                
        # 检查是否登录成功，打印 Cookie 和 localStorage
        cookies = await context.cookies()
        session_cookie = [c for c in cookies if "session" in c["name"].lower() or "token" in c["name"].lower()]
        print("Cookies captured:", session_cookie)
        
        ls = await page.evaluate("() => Object.assign({}, window.localStorage)")
        print("LocalStorage keys:", list(ls.keys()))
        if "user" in ls:
            print("User data in localStorage:", ls["user"][:200])
            
        await page.close()

asyncio.run(run())
