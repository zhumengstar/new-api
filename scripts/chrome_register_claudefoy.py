import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:9222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        async def on_response(response):
            if "api" in response.url:
                try:
                    text = await response.text()
                    print(f"API Resp [{response.status}] {response.url}: {text[:150]}")
                except:
                    pass
        page.on("response", on_response)
        
        print("Navigating to https://claudefoy.com/register ...")
        await page.goto("https://claudefoy.com/register", wait_until="domcontentloaded")
        await asyncio.sleep(4)
        
        # 移除可能存在的阻挡弹窗
        await page.evaluate("""() => {
            document.querySelectorAll('.arco-modal, .auth-window-overlay, .semi-modal').forEach(e => e.remove());
        }""")
        
        # 寻找输入框
        u_input = await page.query_selector('input[placeholder*="用户名"]')
        p_input = await page.query_selector('input[placeholder*="密码"]')
        
        if u_input and p_input:
            await u_input.fill("u1378484330")
            await p_input.fill("1378484330@qq.com")
            
            # 若有确认密码
            p2_input = await page.query_selector('input[placeholder*="确认密码"]')
            if p2_input:
                await p2_input.fill("1378484330@qq.com")
                
            print("Waiting for turnstile...")
            # 轮询等待 turnstile token
            token = None
            for _ in range(15):
                token = await page.evaluate("""() => {
                    const el = document.querySelector('[name="cf-turnstile-response"]') || 
                               document.querySelector('[name="turnstile_token"]') ||
                               document.querySelector('input[name*="turnstile"]');
                    return el ? el.value : (window.turnstile_token || '');
                }""")
                if token:
                    print("✅ Turnstile Token acquired:", token[:30], "...")
                    break
                await asyncio.sleep(1)
                
            # 点击注册按钮
            btn = await page.query_selector('button:has-text("注册"), button:has-text("提交")')
            if btn:
                print("Clicking register button...")
                await btn.click()
                await asyncio.sleep(4)
                
        # 检查是否成功登录
        ls = await page.evaluate("() => Object.assign({}, window.localStorage)")
        print("LocalStorage keys:", list(ls.keys()))
        for k in ["user", "token", "new-api-user"]:
            if k in ls:
                print(f"Found {k}:", ls[k][:200])
                
        await page.close()

asyncio.run(run())
