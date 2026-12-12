import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0] if context.pages else await context.new_page()
        
        await page.goto("https://api-models.com/sign-up", wait_until="domcontentloaded")
        await page.wait_for_selector('input[name="username"]', timeout=15000)
        
        # 逐字输入
        await page.focus('input[name="username"]')
        await page.keyboard.type("u1378484330", delay=10)
        
        await page.focus('input[name="password"]')
        await page.keyboard.type("1378484330@qq.com", delay=10)
        
        await page.focus('input[name="confirmPassword"]')
        await page.keyboard.type("1378484330@qq.com", delay=10)
        
        await page.focus('input[name="email"]')
        await page.keyboard.type("1378484330@qq.com", delay=10)
        
        # JS 点击 checkbox
        await page.evaluate("""() => {
            const cb = document.querySelector('[role="checkbox"]');
            if (cb && cb.getAttribute('aria-checked') !== 'true') {
                cb.click();
            }
        }""")
        print("Fields typed and checkbox clicked via JS!", flush=True)
        
        await asyncio.sleep(2)
        
        # 查找 Turnstile frame
        tframes = [f for f in page.frames if "challenges.cloudflare.com" in f.url]
        print(f"Turnstile frames found: {len(tframes)}", flush=True)
        for f in tframes:
            try:
                el = await f.frame_element()
                box = await el.bounding_box()
                print("Turnstile box:", box, flush=True)
                if box:
                    # 点击复选框
                    cx = box['x'] + 30
                    cy = box['y'] + 32
                    print(f"Clicking Turnstile at ({cx}, {cy})...", flush=True)
                    await page.mouse.click(cx, cy)
            except Exception as e:
                print("Error inspecting frame:", e, flush=True)
                
        # 轮询 10 次检查 Turnstile token 和 Send code 按钮状态
        for i in range(10):
            await asyncio.sleep(1)
            t_val = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            send_btn = await page.evaluate("""() => {
                const btns = Array.from(document.querySelectorAll('button'));
                const b = btns.find(x => x.innerText.toLowerCase().includes('send'));
                return b ? {text: b.innerText, disabled: b.disabled} : null;
            }""")
            print(f"[{i}s] Turnstile token: '{t_val[:15]}...', Send button: {send_btn}", flush=True)
            if send_btn and not send_btn.get("disabled"):
                print("🎉 SEND BUTTON IS UNLOCKED AND READY!", flush=True)
                break
                
        await page.screenshot(path="/Users/zhangguohua/workspace/git/newapi-rc/scripts/apimodels_ready_to_send.png")
        print("Saved apimodels_ready_to_send.png", flush=True)

asyncio.run(run())
