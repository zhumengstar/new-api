import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        await page.goto("https://a6api.vip/#/console/dashboard", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 查找包含 'API Tokens' 或 'Tokens' 的链接/按钮
        token_nav = await page.query_selector('a:has-text("API Tokens"), a:has-text("Tokens"), span:has-text("API Tokens")')
        if token_nav:
            print("Found token nav, clicking...")
            await token_nav.click()
            await asyncio.sleep(3)
        else:
            print("Trying direct navigation to tokens...")
            await page.goto("https://a6api.vip/#/console/tokens", wait_until="domcontentloaded")
            await asyncio.sleep(3)
            
        print("Current URL:", page.url)
        content = await page.content()
        print("Page title:", await page.title())
        
        # 截图看下页面
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/a6api_tokens_view.png")
        print("Saved screenshot to a6api_tokens_view.png")
        
        # 检查页面上的表格或按钮
        buttons = await page.query_selector_all('button, [role="button"]')
        print(f"Buttons found: {len(buttons)}")
        for b in buttons:
            txt = (await b.inner_text()).strip()
            aria_label = await b.get_attribute("aria-label") or ""
            if any(k in txt.lower() or k in aria_label.lower() for k in ["copy", "复制", "token", "key", "add", "create", "新建"]):
                print(f"Button: text='{txt}', aria-label='{aria_label}'")

        # 查找复制按钮或带有 copy 的元素
        copy_btns = await page.query_selector_all('[aria-label*="Copy" i], [aria-label*="复制" i], button:has-text("Copy"), button:has-text("复制"), svg[class*="copy" i], svg[data-icon*="copy" i]')
        print(f"Copy buttons found: {len(copy_btns)}")
        
        # 覆写 clipboard 捕获剪贴板
        await page.evaluate("""() => {
            window.__copiedText = '';
            navigator.clipboard.writeText = async (text) => {
                window.__copiedText = text;
                console.log('Intercepted clipboard text:', text);
                return true;
            };
        }""")
        
        # 如果有复制按钮，点击它
        for cb in copy_btns:
            try:
                await cb.click(timeout=2000)
                await asyncio.sleep(0.5)
                copied = await page.evaluate("() => window.__copiedText")
                if copied and copied.startswith("sk-"):
                    print("SUCCESS! Captured copied key:", copied)
                    break
            except Exception as e:
                pass
                
        copied = await page.evaluate("() => window.__copiedText")
        print("Final captured clipboard:", copied)
        
        await page.close()

asyncio.run(run())
