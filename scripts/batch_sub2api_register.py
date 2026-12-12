#!/usr/bin/env python3
import requests, imaplib, email, time, re, subprocess, json
import urllib3
urllib3.disable_warnings()

email_addr = "1378484330@qq.com"
auth_code = "yqiqcdcokvkujgbc"
sub2_targets = [
    {"id": 46518, "url": "https://llxzz.store", "name": "力量API"},
    {"id": 46545, "url": "https://shengjin.cc", "name": "生金API"},
    {"id": 46581, "url": "https://xddai.xyz.hr", "name": "小哆啦"},
    {"id": 46565, "url": "https://web.ymocode.com", "name": "YimoCode"},
    {"id": 46437, "url": "https://688821.xyz", "name": "小鱼API"}
]

def sync_to_147(url, token):
    payload = {
        "base_url": url,
        "upstream_platform": "sub2api",
        "upstream_username": email_addr,
        "upstream_password": email_addr,
        "upstream_access_token": token
    }
    cmd = [
        "ssh", "root@147.124.216.251",
        f"curl -s -X PUT http://127.0.0.1:3001/api/channel/sources -H 'Authorization: Bearer eBHZOL73DWYkCQE7pD2ZsnYKoowxRA==' -H 'Content-Type: application/json' -d '{json.dumps(payload)}' && curl -s -X POST http://127.0.0.1:3001/api/channel/sources/probe -H 'Authorization: Bearer eBHZOL73DWYkCQE7pD2ZsnYKoowxRA==' -H 'Content-Type: application/json' -d '{{\"base_url\":\"{url}\"}}'"
    ]
    try:
        out = subprocess.check_output(cmd, timeout=15).decode()
        print("Sync & Probe output:", out[:160])
    except Exception as e:
        print("Sync err:", e)

for item in sub2_targets:
    url = item["url"]
    name = item["name"]
    sid = item["id"]
    print(f"\n==================== [{sid}] {name} ({url}) ====================")
    s = requests.Session()
    s.headers.update({"User-Agent": "Mozilla/5.0", "Content-Type": "application/json"})
    
    # 1. Try login first
    try:
        lr = s.post(f"{url}/api/v1/auth/login", json={"email": email_addr, "password": email_addr}, timeout=5, verify=False)
        if lr.status_code == 200 and lr.json().get("code") == 0:
            token = lr.json().get("data", {}).get("access_token")
            print(f"[{name}] Already registered, logged in! Token: {token[:20]}...")
            sync_to_147(url, token)
            continue
    except Exception as e:
        print("Login check err:", e)
        
    # 2. Get start ID from IMAP
    mail = imaplib.IMAP4_SSL("imap.qq.com", 993)
    mail.login(email_addr, auth_code)
    mail.select("INBOX")
    _, msgs = mail.search(None, "ALL")
    start_id = int(msgs[0].split()[-1])
    
    # 3. Request send-verify-code
    try:
        sr = s.post(f"{url}/api/v1/auth/send-verify-code", json={"email": email_addr}, timeout=6, verify=False)
        print("Send code response:", sr.status_code, sr.text[:100])
    except Exception as e:
        print("Send code err:", e)
        mail.logout()
        continue
    
    code = None
    if sr.status_code in [200, 201]:
        for _ in range(8):
            time.sleep(1.5)
            _, msgs = mail.search(None, "ALL")
            latest_id = int(msgs[0].split()[-1])
            if latest_id > start_id:
                _, data = mail.fetch(str(latest_id).encode(), "(RFC822)")
                msg = email.message_from_bytes(data[0][1])
                body = ""
                if msg.is_multipart():
                    for part in msg.walk():
                        if part.get_content_type() in ["text/plain", "text/html"]:
                            body += part.get_payload(decode=True).decode(errors="ignore")
                else:
                    body = msg.get_payload(decode=True).decode(errors="ignore")
                
                matches = re.findall(r">\s*([0-9]{6})\s*<", body) or re.findall(r"<strong>([0-9a-zA-Z]{4,8})</strong>", body) or re.findall(r"(?:code|verification)[^\w]*([0-9a-zA-Z]{4,8})", body, re.I)
                if matches:
                    code = matches[0]
                    print(f"Captured code: {code} from mail #{latest_id}")
                    break
    mail.logout()
    
    if code:
        # Register with verify_code
        try:
            rr = s.post(f"{url}/api/v1/auth/register", json={"email": email_addr, "password": email_addr, "verify_code": code}, timeout=6, verify=False)
            print("Register:", rr.status_code, rr.text[:120])
            if rr.status_code in [200, 201]:
                lr2 = s.post(f"{url}/api/v1/auth/login", json={"email": email_addr, "password": email_addr}, timeout=6, verify=False)
                if lr2.status_code == 200 and lr2.json().get("code") == 0:
                    token = lr2.json().get("data", {}).get("access_token")
                    print(f"[{name}] Registered & logged in! Token: {token[:20]}...")
                    sync_to_147(url, token)
        except Exception as e:
            print("Register execution err:", e)
