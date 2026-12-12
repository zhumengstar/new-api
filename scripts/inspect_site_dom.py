import asyncio
import sys
from playwright.async_api import async_playwright

async def inspect_site(url):
    print(f"=== Inspecting {url} ===")
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = await context.new_page()
        
        try:
            await page.goto(url, wait_until="networkidle", timeout=30000)
        except Exception as e:
            print("Goto timeout or error, continue:", e)
            
        await asyncio.sleep(3)
        print("Final URL:", page.url)
        print("Title:", await page.title())
        
        # 截屏
        sname = url.replace("https://", "").replace("/", "_").replace(".", "_") + ".png"
        spath = f"/Users/zhangguohua/workspace/git/newapi-rc/scripts/{sname}"
        await page.screenshot(path=spath)
        print(f"Screenshot saved to {spath}")
        
        # 检查输入框
        inputs = await page.query_selector_all("input")
        print(f"Found {len(inputs)} inputs:")
        for inp in inputs:
            itype = await inp.get_attribute("type") or "text"
            iname = await inp.get_attribute("name") or ""
            iplace = await inp.get_attribute("placeholder") or ""
            print(f"  Input: type='{itype}', name='{iname}', placeholder='{iplace}'")
            
        # 检查按钮
        buttons = await page.query_selector_all("button")
        print(f"Found {len(buttons)} buttons:")
        for b in buttons:
            txt = (await b.inner_text()).strip()
            dis = await b.get_attribute("disabled")
            print(f"  Button: text='{txt}', disabled={dis is not None}")
            
        # 检查 iframes (如 Turnstile)
        frames = page.frames
        print(f"Found {len(frames)} frames:")
        for f in frames:
            print(f"  Frame: name='{f.name}', url='{f.url[:60]}'")
            
        await page.close()

if __name__ == "__main__":
    url = sys.argv[1] if len(sys.argv) > 1 else "https://91tokenai.top/register"
    asyncio.run(inspect_site(url))
