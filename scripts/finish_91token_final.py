import asyncio
import json
import requests
from playwright.async_api import async_playwright

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0]
        
        print("Connected to page:", page.url)
        vals = await page.evaluate("() => Array.from(document.querySelectorAll(\"[name=cf-turnstile-response]\")).map(e => e.value)")
        ts1 = vals[1] if len(vals) > 1 else ""
        print("Registration Turnstile (ts1) length:", len(ts1))
        
        # 1. Register
        code = "94fc55"
        reg_payload = {
            "username": "u1378484330",
            "password": "1378484330@qq.com",
            "email": "1378484330@qq.com",
            "verification_code": code
        }
        print("Submitting registration...")
        reg_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/user/register?turnstile={ts1}", {{
                    method: "POST",
                    headers: {{"Content-Type": "application/json"}},
                    body: JSON.stringify({json.dumps(reg_payload)})
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("Registration result:", reg_res)
        
        # 2. Go to /sign-in
        print("Navigating to https://91tokenai.top/sign-in ...")
        await page.goto("https://91tokenai.top/sign-in", wait_until="networkidle")
        await page.wait_for_timeout(3000)
        
        # Check login turnstile
        loc = page.locator("[name=cf-turnstile-response]").locator("..").locator("div").first
        if await loc.count() > 0:
            print("Clicking Turnstile on sign-in...")
            await loc.scroll_into_view_if_needed()
            await loc.click(position={"x": 30, "y": 32})
            for _ in range(15):
                await page.wait_for_timeout(1000)
                ts_login = await page.evaluate("() => document.querySelector(\"[name=cf-turnstile-response]\")?.value || ''")
                if ts_login:
                    print("Obtained login turnstile, length:", len(ts_login))
                    break
        else:
            ts_login = ""
            
        # 3. Login
        login_payload = {
            "username": "u1378484330",
            "password": "1378484330@qq.com"
        }
        print("Submitting login...")
        login_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/user/login?turnstile={ts_login}", {{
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
            # Check local storage or cookies
            storage = await page.evaluate("() => ({...localStorage})")
            print("LocalStorage keys:", list(storage.keys()))
            if "token" in storage:
                jwt_token = storage["token"]
            elif "user" in storage:
                try:
                    u = json.loads(storage["user"])
                    jwt_token = u.get("token", "")
                except:
                    pass
                    
        print("JWT Token acquired:", jwt_token[:20] if jwt_token else "NONE")
        
        if jwt_token:
            # Create API token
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
            print("Create Token result:", create_res)
            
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
            print("List tokens result:", list_res)
            
            tokens = list_res.get("data", {}).get("items", []) or list_res.get("data", [])
            if tokens:
                token_id = tokens[0].get("id")
                print("Token ID:", token_id)
                # Fetch plain key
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
                print("Token key API result:", key_res)
                live_key = key_res.get("data", {}).get("key") or key_res.get("data")
                print(">>> LIVE KEY ACQUIRED:", live_key)
                
                with open("/tmp/91token_live_key.txt", "w") as f:
                    f.write(str(live_key))

if __name__ == "__main__":
    asyncio.run(run())
