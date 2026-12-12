import asyncio
import json
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0]
        
        jwt = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJ0b2tlbl91c2UiOiJhY2Nlc3MiLCJzaWQiOiI1OTZlYTNmMi05N2NiLTRmYmYtODE4MS01MGZjMzBhYzc2OTciLCJ1diI6MSwic3YiOjEsImlzcyI6Im5ldy1hcGkiLCJzdWIiOiIxMTQiLCJhdWQiOlsibmV3LWFwaS1kYXNoYm9hcmQiXSwiZXhwIjoxNzkzNzk4MzYxLCJuYmYiOjE3OTM3OTc0NTYsImlhdCI6MTc5Mzc5NzQ2MSwianRpIjoiMDk0ZWRmYTYtNzQwMC00NjBmLTlkZWItZDQ4YTU5YmVjOGIzIn0.Ah8IssAAnk1SL8e62CRNq9hwZ6tK2LJJmtc-ufzL2m8"
        
        # Set localStorage
        await page.goto("https://91tokenai.top/console/token", wait_until="domcontentloaded")
        await page.wait_for_timeout(2000)
        await page.evaluate(f"""(token) => {{
            localStorage.setItem("token", token);
            localStorage.setItem("access_token", token);
            localStorage.setItem("user", JSON.stringify({{"id": 114, "username": "u1378484330", "token": token}}));
        }}""", jwt)
        
        await page.goto("https://91tokenai.top/console/token", wait_until="domcontentloaded")
        await page.wait_for_timeout(3000)
        
        print("Page URL:", page.url)
        print("Page Title:", await page.title())
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/91token_tokens_page.png")
        
        # Look for buttons
        buttons = await page.evaluate("""() => Array.from(document.querySelectorAll("button")).map(b => b.innerText.trim())""")
        print("Buttons found:", buttons)

asyncio.run(main())
