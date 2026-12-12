import asyncio
import json
import requests
from playwright.async_api import async_playwright

async def main():
    async with async_playwright() as p:
        b = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        page = b.contexts[0].pages[0]
        
        print("Connected. URL:", page.url)
        if "sign-up" not in page.url:
            await page.goto("https://gpt.teamsoclo.site/sign-up", wait_until="domcontentloaded")
            await page.wait_for_timeout(3000)
            
        # Click Turnstile on /sign-up
        ts_loc = page.locator("[name=cf-turnstile-response]").locator("..").locator("div").first
        if await ts_loc.count() > 0:
            print("Clicking Turnstile on sign-up...")
            await ts_loc.scroll_into_view_if_needed()
            await ts_loc.click(position={"x": 30, "y": 32})
            for _ in range(15):
                await page.wait_for_timeout(1000)
                v = await page.evaluate("() => document.querySelector(\"[name=cf-turnstile-response]\")?.value || ''")
                if v:
                    print("Turnstile solved! Length:", len(v))
                    reg_ts = v
                    break
            else:
                reg_ts = ""
        else:
            reg_ts = ""
            
        print("Submitting registration...")
        reg_payload = {
            "username": "u1378484330",
            "password": "1378484330@qq.com"
        }
        reg_res = await page.evaluate(f"""async () => {{
            try {{
                const r = await fetch("/api/user/register?turnstile={reg_ts}", {{
                    method: "POST",
                    headers: {{"Content-Type": "application/json"}},
                    body: JSON.stringify({json.dumps(reg_payload)})
                }});
                return await r.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("Registration result:", reg_res)
        
        # Navigate to /sign-in
        print("Navigating to https://gpt.teamsoclo.site/sign-in ...")
        await page.goto("https://gpt.teamsoclo.site/sign-in", wait_until="domcontentloaded")
        await page.wait_for_timeout(3000)
        
        # Click Turnstile on /sign-in
        ts_loc2 = page.locator("[name=cf-turnstile-response]").locator("..").locator("div").first
        if await ts_loc2.count() > 0:
            print("Clicking Turnstile on sign-in...")
            await ts_loc2.scroll_into_view_if_needed()
            await ts_loc2.click(position={"x": 30, "y": 32})
            for _ in range(15):
                await page.wait_for_timeout(1000)
                v = await page.evaluate("() => document.querySelector(\"[name=cf-turnstile-response]\")?.value || ''")
                if v:
                    print("Login Turnstile solved! Length:", len(v))
                    login_ts = v
                    break
            else:
                login_ts = ""
        else:
            login_ts = ""
            
        print("Submitting login...")
        login_payload = {
            "username": "u1378484330",
            "password": "1378484330@qq.com"
        }
        login_res = await page.evaluate(f"""async () => {{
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
        print("Login result:", login_res)
        
        jwt = ""
        if login_res.get("success") and "data" in login_res:
            jwt = login_res["data"].get("access_token") or login_res["data"].get("token")
            
        print("JWT:", jwt[:30] if jwt else "NONE")
        assert jwt, f"Login failed: {login_res}"
        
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
        assert items, f"No tokens created: {l_res}"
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
        print(">>> LIVE KEY ACQUIRED FOR TEAMSOCLO:", live_key)
        print("="*60)
        with open("/tmp/teamsoclo_live_key.txt", "w") as f:
            f.write(str(live_key))

if __name__ == "__main__":
    asyncio.run(main())
