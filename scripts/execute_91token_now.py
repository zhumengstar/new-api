import asyncio
import json
import imaplib
import email
import re
import time
from playwright.async_api import async_playwright

def get_latest_code():
    mail = imaplib.IMAP4_SSL("imap.qq.com", 993)
    mail.login("1378484330@qq.com", "yqiqcdcokvkujgbc")
    mail.select("Junk")
    status, messages = mail.search(None, "ALL")
    mail_ids = messages[0].split()
    if not mail_ids:
        mail.logout()
        return None
    status, data = mail.fetch(mail_ids[-1], "(RFC822)")
    code = None
    for part in data:
        if isinstance(part, tuple):
            msg = email.message_from_bytes(part[1])
            body = ""
            if msg.is_multipart():
                for p in msg.walk():
                    if p.get_content_type() in ["text/plain", "text/html"]:
                        body += p.get_payload(decode=True).decode("utf-8", errors="ignore")
            else:
                body = msg.get_payload(decode=True).decode("utf-8", errors="ignore")
            m = re.findall(r"(\b[a-zA-Z0-9]{6}\b)", body)
            for c in m:
                if c.lower() not in ["91toke", "strong", "center", "f3f4f6", "1e40af", "1e3a8a", "bfdbfe"]:
                    code = c
                    break
    mail.logout()
    return code

async def main():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp("http://127.0.0.1:19222")
        context = browser.contexts[0]
        page = context.pages[0]
        
        print("1. Opening /sign-up...")
        await page.goto("https://91tokenai.top/sign-up", wait_until="networkidle")
        await page.wait_for_timeout(3000)
        
        # Check turnstile elements
        ts_locs = page.locator("[name=cf-turnstile-response]")
        count = await ts_locs.count()
        print(f"Found {count} Turnstiles")
        
        # Click all turnstile boxes
        for i in range(count):
            loc = ts_locs.nth(i).locator("..").locator("div").first
            try:
                await loc.scroll_into_view_if_needed()
                await loc.click(position={"x": 30, "y": 32})
                print(f"Clicked Turnstile {i}")
            except Exception as e:
                print(f"Click TS {i} error: {e}")
                
        # Wait for both tokens
        ts_vals = []
        for _ in range(15):
            await page.wait_for_timeout(1000)
            vals = await page.evaluate("() => Array.from(document.querySelectorAll(\"[name=cf-turnstile-response]\")).map(e => e.value)")
            if len(vals) >= 2 and all(v for v in vals):
                ts_vals = vals
                print("Both Turnstiles green!")
                break
        else:
            vals = await page.evaluate("() => Array.from(document.querySelectorAll(\"[name=cf-turnstile-response]\")).map(e => e.value)")
            ts_vals = vals
            print("Current turnstile vals:", [len(v) for v in ts_vals])
            
        code = "94fc55"
        print(f"Using email code: {code}")
        
        # Registration payload
        reg_ts = ts_vals[1] if len(ts_vals) > 1 else (ts_vals[0] if ts_vals else "")
        print("Registration TS length:", len(reg_ts))
        
        reg_payload = {
            "username": "u1378484330",
            "password": "1378484330@qq.com",
            "email": "1378484330@qq.com",
            "verification_code": code
        }
        
        print("Submitting registration to /api/user/register...")
        reg_res = await page.evaluate(f"""async () => {{
            try {{
                const res = await fetch("/api/user/register?turnstile={reg_ts}", {{
                    method: "POST",
                    headers: {{"Content-Type": "application/json"}},
                    body: JSON.stringify({json.dumps(reg_payload)})
                }});
                return await res.json();
            }} catch(e) {{
                return {{error: e.toString()}};
            }}
        }}""")
        print("Registration response:", reg_res)
        
        # If code expired or invalid, request new code
        if not reg_res.get("success") and ("验证码" in str(reg_res) or "expired" in str(reg_res)):
            print("Requesting new verification code...")
            send_ts = ts_vals[0]
            send_res = await page.evaluate(f"""async () => {{
                try {{
                    const res = await fetch("/api/verification?email=1378484330@qq.com&turnstile={send_ts}");
                    return await res.json();
                }} catch(e) {{
                    return {{error: e.toString()}};
                }}
            }}""")
            print("Send code result:", send_res)
            print("Waiting for new email...")
            time.sleep(10)
            code = get_latest_code()
            print("New code:", code)
            
        # If registration succeeded or already registered, proceed to sign-in
        print("Navigating to /sign-in...")
        await page.goto("https://91tokenai.top/sign-in", wait_until="networkidle")
        await page.wait_for_timeout(3000)
        
        # Solve sign-in Turnstile
        ts_login = page.locator("[name=cf-turnstile-response]")
        if await ts_login.count() > 0:
            loc = ts_login.first.locator("..").locator("div").first
            await loc.scroll_into_view_if_needed()
            await loc.click(position={"x": 30, "y": 32})
            for _ in range(15):
                await page.wait_for_timeout(1000)
                v = await page.evaluate("() => document.querySelector(\"[name=cf-turnstile-response]\")?.value || ''")
                if v:
                    print("Sign-in Turnstile green!")
                    break
            login_ts = await page.evaluate("() => document.querySelector(\"[name=cf-turnstile-response]\")?.value || ''")
        else:
            login_ts = ""
            
        # Perform login
        login_payload = {
            "username": "u1378484330",
            "password": "1378484330@qq.com"
        }
        print("Submitting login...")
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
        print("Login response:", login_res)
        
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
                    
        print("JWT Token:", jwt_token[:25] if jwt_token else "NONE")
        
        if jwt_token:
            headers = {
                "Authorization": f"Bearer {jwt_token}",
                "Content-Type": "application/json"
            }
            # Create key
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
            
            # List tokens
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
            if items:
                token_id = items[0].get("id")
                # Get plain live key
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
                print("="*50)
                print(">>> 91tokenai LIVE KEY:", live_key)
                print("="*50)
                with open("/tmp/91token_live_key.txt", "w") as f:
                    f.write(str(live_key))

if __name__ == "__main__":
    asyncio.run(main())
