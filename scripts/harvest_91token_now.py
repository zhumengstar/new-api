import asyncio
import json
import subprocess
import time
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0]
        
        print("Navigating to https://91tokenai.top/sign-in ...")
        await page.goto("https://91tokenai.top/sign-in", wait_until="domcontentloaded")
        await page.wait_for_timeout(3000)
        
        # Click login Turnstile
        ts_loc = page.locator("[name=cf-turnstile-response]")
        if await ts_loc.count() > 0:
            print("Clicking login Turnstile...")
            box = ts_loc.first.locator("..").locator("div").first
            await box.scroll_into_view_if_needed()
            await box.click(position={"x": 30, "y": 32})
            
            for _ in range(15):
                await page.wait_for_timeout(1000)
                v = await page.evaluate("() => document.querySelector(\"[name=cf-turnstile-response]\")?.value || ''")
                if v:
                    print("Turnstile solved! Token length:", len(v))
                    break
            login_ts = await page.evaluate("() => document.querySelector(\"[name=cf-turnstile-response]\")?.value || ''")
        else:
            login_ts = ""
            
        print("Submitting login...")
        login_payload = {
            "username": "u1378484330",
            "password": "1378484330@qq.com"
        }
        login_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/user/login?turnstile={login_ts}", {{
                    method: "POST",
                    headers: {{"Content-Type": "application/json"}},
                    body: JSON.stringify({json.dumps(login_payload)})
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("Login result:", login_res)
        
        jwt_token = ""
        if login_res.get("success") and "data" in login_res:
            jwt_token = login_res["data"].get("token", "")
            
        if not jwt_token:
            storage = await page.evaluate("() => ({...localStorage})")
            if "token" in storage:
                jwt_token = storage["token"]
            elif "user" in storage:
                try:
                    u = json.loads(storage["user"])
                    jwt_token = u.get("token", "")
                except:
                    pass
                    
        print("JWT Token acquired:", jwt_token[:25] if jwt_token else "NONE")
        assert jwt_token, f"Failed to acquire JWT: {login_res}"
        
        headers = {
            "Authorization": f"Bearer {jwt_token}",
            "Content-Type": "application/json"
        }
        create_payload = {
            "name": "auto-agent",
            "remain_quota": 500000000,
            "expired_time": -1,
            "unlimited_quota": True
        }
        create_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/token/", {{
                    method: "POST",
                    headers: {json.dumps(headers)},
                    body: JSON.stringify({json.dumps(create_payload)})
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("Create Token response:", create_res)
        
        # List tokens to get ID
        list_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/token/?p=1&size=10", {{
                    headers: {json.dumps(headers)}
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("List tokens response:", list_res)
        
        items = list_res.get("data", {}).get("items", []) or list_res.get("data", [])
        assert items, f"No tokens found in list: {list_res}"
        token_id = items[0].get("id")
        print("Acquiring plain key for token ID:", token_id)
        
        key_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/token/{token_id}/key", {{
                    method: "POST",
                    headers: {json.dumps(headers)}
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("Plain Key Response:", key_res)
        live_key = key_res.get("data", {}).get("key") or key_res.get("data")
        assert live_key, f"Could not extract live key: {key_res}"
        
        print("="*60)
        print(">>> 91tokenai LIVE KEY:", live_key)
        print("="*60)
        
        # Save key
        with open("/tmp/91token_live_key.txt", "w") as f:
            f.write(str(live_key))
            
if __name__ == "__main__":
    asyncio.run(main())
