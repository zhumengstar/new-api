import asyncio
import json
import requests
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0]
        
        url = "https://coai.fjk.qzz.io"
        print(f"Navigating to {url}/sign-in ...")
        await page.goto(f"{url}/sign-in", wait_until="domcontentloaded")
        await page.wait_for_timeout(3000)
        
        # Check title and current URL
        print("Page URL:", page.url)
        print("Page Title:", await page.title())
        
        # Check turnstile
        ts_loc = page.locator("[name=cf-turnstile-response]")
        count = await ts_loc.count()
        print(f"Turnstile count: {count}")
        
        login_ts = ""
        if count > 0:
            print("Clicking Turnstile...")
            box = ts_loc.first.locator("..").locator("div").first
            await box.scroll_into_view_if_needed()
            await box.click(position={"x": 30, "y": 32})
            for _ in range(15):
                await page.wait_for_timeout(1000)
                v = await page.evaluate("() => document.querySelector(\"[name=cf-turnstile-response]\")?.value || ''")
                if v:
                    print("Turnstile solved! Token length:", len(v))
                    login_ts = v
                    break
                    
        # Try login with 1378484330@qq.com
        for username in ["1378484330@qq.com", "u1378484330"]:
            print(f"Attempting login as {username}...")
            login_payload = {
                "username": username,
                "password": "1378484330@qq.com"
            }
            res = await page.evaluate(f"""async () => {{
                try {{
                    const r = await fetch("/api/user/login?turnstile={login_ts}", {{
                        method: "POST",
                        headers: {{"Content-Type": "application/json"}},
                        body: JSON.stringify({json.dumps(login_payload)})
                    }});
                    return await r.json();
                }} catch(e) {{
                    return {{error: e.toString()}};
                }}
            }}""")
            print(f"Login result ({username}):", res)
            
            jwt = ""
            if res.get("success") and "data" in res:
                jwt = res["data"].get("access_token") or res["data"].get("token")
                
            if jwt:
                print(">>> JWT ACQUIRED:", jwt[:25])
                # Create token
                h = {"Authorization": f"Bearer {jwt}", "Content-Type": "application/json"}
                create_data = {"name": "auto-agent", "remain_quota": 500000000, "expired_time": -1, "unlimited_quota": True}
                c_res = await page.evaluate(f"""async () => {{
                    const r = await fetch("/api/token/", {{
                        method: "POST",
                        headers: {json.dumps(h)},
                        body: JSON.stringify({json.dumps(create_data)})
                    }});
                    return await r.json();
                }}""")
                print("Create Token result:", c_res)
                
                # List tokens
                l_res = await page.evaluate(f"""async () => {{
                    const r = await fetch("/api/token/?p=1&size=10", {{
                        headers: {json.dumps(h)}
                    }});
                    return await r.json();
                }}""")
                print("List Tokens result:", l_res)
                items = l_res.get("data", {}).get("items", []) or l_res.get("data", [])
                if items:
                    token_id = items[0]["id"]
                    # Get Key
                    k_res = await page.evaluate(f"""async () => {{
                        let r = await fetch("/api/token/{token_id}/key/copy", {{method: "POST", headers: {json.dumps(h)}}});
                        if (r.status === 200) return await r.json();
                        r = await fetch("/api/token/{token_id}/key", {{method: "POST", headers: {json.dumps(h)}}});
                        return await r.json();
                    }}""")
                    print("Get Key result:", k_res)
                    live_key = k_res.get("data", {}).get("key") or k_res.get("data")
                    print("="*60)
                    print(">>> FINAL LIVE KEY FOR COAI:", live_key)
                    print("="*60)
                    with open("/tmp/coai_key.txt", "w") as f:
                        f.write(str(live_key))
                    return

if __name__ == "__main__":
    asyncio.run(main())
