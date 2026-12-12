import asyncio
import sys
from playwright.async_api import async_playwright

sys.stdout.reconfigure(line_buffering=True)

SITES = [
    "https://tokenshengsheng.com",
    "https://api-models.com",
    "https://api.zcapi.xyz",
    "https://tk1688.com"
]

async def check_site(url):
    print(f"\n==========================================", flush=True)
    print(f"Checking {url}...", flush=True)
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0] if context.pages else await context.new_page()
        
        # 尝试访问 /register 或 /login 或 /sign-up
        for path in ["/register", "/sign-up", "/login"]:
            target_url = f"{url}{path}"
            try:
                print(f"Navigating to {target_url}...", flush=True)
                await page.goto(target_url, wait_until="domcontentloaded", timeout=15000)
                await asyncio.sleep(3)
                print(f"Final URL: {page.url}, Title: {await page.title()}", flush=True)
                
                # 检查页面输入框
                inputs = await page.query_selector_all("input")
                print(f"Found {len(inputs)} inputs:")
                for inp in inputs:
                    t = await inp.get_attribute("type") or "text"
                    n = await inp.get_attribute("name") or ""
                    p_txt = await inp.get_attribute("placeholder") or ""
                    print(f"  Input: type='{t}', name='{n}', placeholder='{p_txt}'")
                    
                # 检查按钮
                buttons = await page.query_selector_all("button")
                print(f"Found {len(buttons)} buttons:")
                for b in buttons:
                    txt = (await b.inner_text()).strip()
                    if txt:
                        print(f"  Button: '{txt}'")
                        
                # 检查 iframe
                cf_frames = [f for f in page.frames if "cloudflare" in f.url or "recaptcha" in f.url or "geetest" in f.url]
                print(f"Captcha frames found: {len(cf_frames)}")
                
                # 截图
                sname = url.replace("https://", "").replace(".", "_") + f"_{path.replace('/', '')}.png"
                await page.screenshot(path=f"/Users/zhangguohua/workspace/git/newapi-rc/scripts/{sname}")
                print(f"Saved screenshot: {sname}")
                break
            except Exception as e:
                print(f"Error accessing {target_url}: {e}", flush=True)
                
        await page.goto("about:blank")

async def run():
    for site in SITES:
        await check_site(site)

if __name__ == "__main__":
    asyncio.run(run())
