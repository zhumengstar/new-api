import asyncio
import sys
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        
        # 寻找已打开的页面或新建
        pages = context.pages
        target_page = None
        for pg in pages:
            if "a6api.vip" in pg.url:
                target_page = pg
                break
        if not target_page:
            target_page = await context.new_page()
            await target_page.goto("https://a6api.vip/#/console/tokens", wait_until="networkidle")
            
        print("Page URL:", target_page.url)
        sys.stdout.flush()
        
        # 覆写剪贴板
        await target_page.evaluate("""() => {
            window.__copied = [];
            const orig = navigator.clipboard.writeText;
            navigator.clipboard.writeText = async (text) => {
                window.__copied.push(text);
                console.log('INTERCEPTED CLIPBOARD:', text);
                return true;
            };
        }""")
        
        # 查找表格中的行
        rows = await target_page.query_selector_all("table tbody tr, .arco-table-tr")
        print(f"Found {len(rows)} table rows.")
        sys.stdout.flush()
        
        # 查找所有包含 Copy 或 复制 的图标/按钮
        btns = await target_page.query_selector_all("button, [role='button'], svg, a")
        print(f"Total clickable elements: {len(btns)}")
        sys.stdout.flush()
        
        # 点击所有可能触发表格复制的按钮
        for i, b in enumerate(btns):
            try:
                title = await b.get_attribute("title") or ""
                aria = await b.get_attribute("aria-label") or ""
                text = (await b.inner_text()).strip()
                cls = await b.get_attribute("class") or ""
                
                # 如果包含 copy 相关的属性或类名
                if any(k in (title + aria + text + cls).lower() for k in ["copy", "复制"]):
                    print(f"Clicking candidate {i}: title='{title}', aria='{aria}', text='{text}', class='{cls[:30]}'")
                    sys.stdout.flush()
                    await b.click(force=True, timeout=2000)
                    await asyncio.sleep(0.5)
            except Exception as e:
                pass

        copied_list = await target_page.evaluate("() => window.__copied")
        print("Captured clipboard list:", copied_list)
        sys.stdout.flush()
        
        # 如果列表中包含真实 key
        for item in copied_list:
            if item.startswith("sk-") and not "*" in item:
                print(f"🎉 FOUND COMPLETE KEY: {item}")
                return item
                
        # 如果没抓到，尝试在前端调 API 创建新 token 并立即读取返回结果！
        # 在前端环境直接 execute fetch('/api/token', {method: 'POST', body: ...})
        print("Attempting in-browser fetch POST /api/token to get fresh unmasked key...")
        res = await target_page.evaluate("""async () => {
            const resp = await fetch('/api/token', {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json'
                },
                body: JSON.stringify({
                    name: 'GPM-Auto-' + Date.now(),
                    remain_quota: 500000000,
                    expired_time: -1,
                    unlimited_quota: true
                })
            });
            const data = await resp.json();
            return data;
        }""")
        print("Fetch result from browser context:", res)
        sys.stdout.flush()

asyncio.run(run())
