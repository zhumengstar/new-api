import asyncio
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = await browser.contexts[0].new_page()
        await page.goto("https://a6api.vip", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        btn = await page.query_selector('button:has-text("Sign Up"), a:has-text("Sign Up")')
        if btn:
            await btn.click(force=True)
            await asyncio.sleep(2)
            
        # 查找所有包含 input 的容器
        dialog_html = await page.evaluate("""() => {
            const modals = document.querySelectorAll('.modal, .dialog, [role="dialog"], .auth-modal');
            return Array.from(modals).map(m => m.innerHTML).join('---');
        }""")
        print("Dialogs HTML snippet:", dialog_html[:400])
        
        # 查找 iframe
        frames = page.frames
        print(f"Frames count: {len(frames)}")
        for f in frames:
            print(f" - Frame: {f.name} -> {f.url}")
            
        await page.close()

asyncio.run(run())
