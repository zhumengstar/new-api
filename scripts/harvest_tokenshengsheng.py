import requests
import imaplib
import email
import re
import time

BASE_URL = "https://tokenshengsheng.com"
EMAIL = "1378484330@qq.com"
PWD = "1378484330@qq.com"
IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"

session = requests.Session()
session.headers.update({
    "User-Agent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
})

def get_email_code(since_ts):
    print("⏳ 等待 QQ 邮箱验证码...")
    for _ in range(12):
        time.sleep(3)
        try:
            mail = imaplib.IMAP4_SSL(IMAP_SERVER)
            mail.login(IMAP_USER, IMAP_PASS)
            mail.select("INBOX")
            status, messages = mail.search(None, "UNSEEN")
            if not messages[0]:
                status, messages = mail.search(None, "ALL")
            mail_ids = messages[0].split()
            for m_id in reversed(mail_ids[-10:]):
                status, data = mail.fetch(m_id, "(RFC822)")
                for response_part in data:
                    if isinstance(response_part, tuple):
                        msg = email.message_from_bytes(response_part[1])
                        # 获取时间
                        body = ""
                        if msg.is_multipart():
                            for part in msg.walk():
                                if part.get_content_type() in ["text/plain", "text/html"]:
                                    body += str(part.get_payload(decode=True))
                        else:
                            body = str(msg.get_payload(decode=True))
                        match = re.search(r'\b(\d{6})\b', body)
                        if match:
                            code = match.group(1)
                            print(f"✅ 抓取到验证码: {code}")
                            mail.logout()
                            return code
            mail.logout()
        except Exception as e:
            print("IMAP error:", e)
    return None

# 1. 触发发送验证码
start_ts = time.time()
print("1. 触发发送验证码...")
res = session.get(f"{BASE_URL}/api/verification?email={EMAIL}")
print("Send verify resp:", res.status_code, res.text)

# 2. 收取验证码
code = get_email_code(start_ts)
if not code:
    print("❌ 未获取到验证码")
    exit(1)

# 3. 提交注册
reg_payload = {
    "username": "u1378484330",
    "password": PWD,
    "email": EMAIL,
    "verification_code": code
}
print("2. 提交注册...", reg_payload)
r_reg = session.post(f"{BASE_URL}/api/user/register", json=reg_payload)
print("Register resp:", r_reg.status_code, r_reg.text)

# 4. 若注册成功或提示已注册，尝试登录
r_login = session.post(f"{BASE_URL}/api/user/login", json={"username": EMAIL, "password": PWD})
if not r_login.json().get("success"):
    r_login = session.post(f"{BASE_URL}/api/user/login", json={"username": "u1378484330", "password": PWD})

print("Login resp:", r_login.status_code, r_login.text)
if r_login.json().get("success"):
    user_info = r_login.json().get("data", {})
    token = user_info.get("access_token") or user_info.get("token")
    print(f"🎉🎉 SUCCESS! Token: {token}")
