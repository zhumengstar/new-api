import asyncio
import json
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        b = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = b.contexts[0].pages[0]
        
        print("Current page:", page.url)
        if "teamsoclo.site" not in page.url:
            await page.goto("https://gpt.teamsoclo.site/sign-in", wait_until="domcontentloaded")
            await page.wait_for_timeout(3000)
            
        ts_loc = page.locator("[name=cf-turnstile-response]").locator("..").locator("div").first
        if await ts_loc.count() > 0:
            print("Clicking Turnstile on TeamSocLo...")
            await ts_loc.scroll_into_view_if_needed()
            await ts_loc.click(position={"x": 30, "y": 32})
            for _ in range(15):
                await page.wait_for_timeout(1000)
                v = await page.evaluate("() => document.querySelector(\"[name=cf-turnstile-response]\")?.value || ''")
                if v:
                    print("Turnstile solved! Length:", len(v))
                    login_ts = v
                    break
            else:
                login_ts = ""
        else:
            login_ts = ""
            
        print("Submitting login...")
        for uname in ["1378484330@qq.com", "u1378484330"]:
            payload = {"username": uname, "password": "1378484330@qq.com"}
            res = await page.evaluate(f"""async () => {{
                try {{
                    const r = await fetch("/api/user/login?turnstile={login_ts}", {{
                        method: "POST",
                        headers: {{"Content-Type": "application/json"}},
                        body: JSON.stringify({json.dumps(payload)})
                    }});
                    return await r.json();
                }} catch(e) {{
                    return {{error: e.toString()}};
                }}
            }}""")
            print(f"Login response ({uname}):", res)
            
            jwt = ""
            if res.get("success") and "data" in res:
                jwt = res["data"].get("access_token") or res["data"].get("token")
                
            if not jwt and not res.get("success") and ("not found" in str(res).lower() or "incorrect" in str(res).lower()):
                # Try register
                print(f"User not found, trying register as {uname}...")
                reg_payload = {
                    "username": uname if uname.startswith("u") else "u1378484330",
                    "password": "1378484330@qq.com",
                    "email": "1378484330@qq.com"
                }
                reg_res = await page.evaluate(f"""async () => {{
                    try {{
                        const r = await fetch("/api/user/register?turnstile={login_ts}", {{
                            method: "POST",
                            headers: {{"Content-Type": "application/json"}},
                            body: JSON.stringify({json.dumps(reg_payload)})
                        }});
                        return await r.json();
                    }} catch(e) {{
                        return {{error: e.toString()}};
                    }}
                }}""")
                print("Register response:", reg_res)
                if reg_res.get("success"):
                    # Re-click TS and login
                    print("Registration success! Re-logging in...")
                    # ...
            if jwt:
                print(">>> JWT ACQUIRED:", jwt[:30])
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
                
                l_res = await page.evaluate(f"""async () => {{
                    const r = await fetch("/api/token/?p=1&size=10", {{headers: {json.dumps(h)}}});
                    return await r.json();
                }}""")
                print("List Tokens result:", l_res)
                items = l_res.get("data", {}).get("items", []) or l_res.get("data", [])
                if items:
                    token_id = items[0]["id"]
                    k_res = await page.evaluate(f"""async () => {{
                        let r = await fetch("/api/token/{token_id}/key/copy", {{method: "POST", headers: {json.dumps(h)}}});
                        if (r.status === 200) return await r.json();
                        r = await fetch("/api/token/{token_id}/key", {{method: "POST", headers: {json.dumps(h)}}});
                        return await r.json();
                    }}""")
                    print("Get Key result:", k_res)
                    live_key = k_res.get("data", {}).get("key") or k_res.get("data")
                    print("="*60)
                    print(">>> FINAL LIVE KEY FOR TEAMSOCLO:", live_key)
                    print("="*60)
                    with open("/tmp/teamsoclo_key.txt", "w") as f:
                        f.write(str(live_key))
                    return

asyncio.run(main())
