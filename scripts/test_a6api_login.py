import requests
import re
import xml.etree.ElementTree as ET

BASE_URL = "https://a6api.vip"
session = requests.Session()
session.headers.update({
    "User-Agent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
})

# 1. 获取验证码
res = session.get(f"{BASE_URL}/api/verification")
print("Verification resp:", res.status_code, res.text[:100])
try:
    data = res.json()
    svg = data.get("data", "")
    # 提取 svg 中的 text 标签
    # 常见结构: <text ...>X</text>
    chars = re.findall(r'>([a-zA-Z0-9])</text>', svg)
    code = "".join(chars)
    print("Extracted Captcha Code:", code)
except Exception as e:
    print("Error parsing captcha:", e)
    code = ""

# 2. 尝试使用用户名 dcc9698a36fe 登录
payload = {
    "username": "dcc9698a36fe",
    "password": "1378484330@qq.com",
    "code": code
}
login_res = session.post(f"{BASE_URL}/api/user/login", json=payload)
print("Login status:", login_res.status_code, login_res.text)

if login_res.status_code == 200 and login_res.json().get("success"):
    user_info = login_res.json().get("data", {})
    token = user_info.get("access_token") or user_info.get("token")
    print("🎉 Login SUCCESS! User token:", token)
