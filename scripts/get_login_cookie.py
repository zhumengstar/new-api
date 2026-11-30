import subprocess
import json
import base64
import re

USERNAME = "1378484330@qq.com"
PASSWORD = "a29e9667fea6"
BASE_URL = "https://a6api.vip"

# 1. 验证码
cmd_cap = ["ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251", "curl -s --socks5 127.0.0.1:11080 'https://a6api.vip/api/login_captcha'"]
cap_raw = subprocess.run(cmd_cap, capture_output=True, text=True).stdout
cap_json = json.loads(cap_raw)
c_id = cap_json["data"]["captcha_id"]
img_b64 = cap_json["data"]["image"].split(",")[-1]
svg = base64.b64decode(img_b64).decode("utf-8")
chars = re.findall(r'>([a-zA-Z0-9])</text>', svg)
code = "".join(chars)

payload = {
    "username": USERNAME,
    "password": PASSWORD,
    "captcha_code": code,
    "captcha_id": c_id
}

# 2. 抓取登录返回的所有 Response Headers
cmd_login = [
    "ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251",
    f"curl -s -i --socks5 127.0.0.1:11080 -X POST -H 'Content-Type: application/json' -d '{json.dumps(payload)}' 'https://a6api.vip/api/user/login'"
]
res = subprocess.run(cmd_login, capture_output=True, text=True).stdout
print("Login Headers & Body:\n", res[:800])
