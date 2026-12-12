import requests
import base64
import re

session = requests.Session()
r = session.get("https://a6api.vip/api/login_captcha").json()
data = r.get("data", {})
c_id = data.get("captcha_id")
img_b64 = data.get("image", "").split(",")[-1]
svg_text = base64.b64decode(img_b64).decode("utf-8")
code = "".join(re.findall(r'>([a-zA-Z0-9])</text>', svg_text))
print("Captcha ID:", c_id, "Code:", code)

# 测试几种常见的 payload
attempts = [
    {"username": "dcc9698a36fe", "password": "1378484330@qq.com", "captcha": code, "captcha_id": c_id},
    {"username": "dcc9698a36fe", "password": "1378484330@qq.com", "code": code, "captcha_id": c_id},
    {"username": "dcc9698a36fe", "password": "1378484330@qq.com", "captcha_code": code, "captcha_id": c_id},
    {"username": "1378484330@qq.com", "password": "1378484330@qq.com", "captcha": code, "captcha_id": c_id},
]

for p in attempts:
    res = session.post("https://a6api.vip/api/user/login", json=p)
    print("Payload keys:", list(p.keys()), "Resp:", res.status_code, res.text)
    if res.status_code == 200 and res.json().get("success"):
        print("🎉 SUCCESS with payload:", p)
        break
