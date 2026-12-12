import imaplib
import email
import re
import time
import subprocess
import json

IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"
BASE_URL = "https://a6api.vip"
NEW_PASSWORD = "1378484330@qq.com"

print("⏳ 等待最新的重置密码邮件...")
time.sleep(3)

mail = imaplib.IMAP4_SSL(IMAP_SERVER)
mail.login(IMAP_USER, IMAP_PASS)
mail.select("INBOX")
status, messages = mail.search(None, "UNSEEN")
if not messages[0]:
    status, messages = mail.search(None, "ALL")

mail_ids = messages[0].split()
reset_token = None
reset_link = None

for m_id in reversed(mail_ids[-5:]):
    status, data = mail.fetch(m_id, "(RFC822)")
    for part in data:
        if isinstance(part, tuple):
            msg = email.message_from_bytes(part[1])
            body = ""
            if msg.is_multipart():
                for p in msg.walk():
                    if p.get_content_type() in ["text/plain", "text/html"]:
                        body += str(p.get_payload(decode=True))
            else:
                body = str(msg.get_payload(decode=True))
            if "reset" in body or "a6api" in body or "密码" in body:
                print("Found email snippet:", body[:300])
                # 提取 token 或 link
                m = re.search(r'token=([a-zA-Z0-9_-]+)', body)
                if m:
                    reset_token = m.group(1)
                    print(f"🎉 Extracted Reset Token: {reset_token}")
                m_url = re.search(r'https?://[^\s\'"<>]+reset[^\s\'"<>]+', body)
                if m_url:
                    reset_link = m_url.group(0)
                    print(f"🎉 Extracted Reset Link: {reset_link}")
                break
    if reset_token or reset_link:
        break

mail.logout()

if reset_token:
    print(f"Submitting password reset with token: {reset_token}...")
    # 提交重置密码
    cmd = [
        "ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251",
        f"""curl -s --socks5 127.0.0.1:11080 -X POST -H 'Content-Type: application/json' -d '{{"email":"1378484330@qq.com","token":"{reset_token}","password":"{NEW_PASSWORD}"}}' 'https://a6api.vip/api/user/reset'"""
    ]
    res = subprocess.run(cmd, capture_output=True, text=True)
    print("Reset Result:", res.stdout)
