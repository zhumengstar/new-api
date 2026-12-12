import urllib.request
import urllib.parse
import json
import base64
import re
import subprocess

PROXY = "socks5h://127.0.0.1:11080"
BASE_URL = "https://a6api.vip"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
EMAIL = "1378484330@qq.com"

def run_curl(url, data=None):
    cmd = ["curl", "-s", "--socks5", "127.0.0.1:11080", "-H", "User-Agent: Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36"]
    if data:
        cmd.extend(["-H", "Content-Type: application/json", "-X", "POST", "-d", json.dumps(data)])
    cmd.append(url)
    res = subprocess.run(cmd, capture_output=True, text=True)
    return res.stdout

# 1. 尝试注册
print("1. 尝试直接注册...")
reg_resp = run_curl(f"{BASE_URL}/api/user/register", {
    "username": USERNAME,
    "password": PASSWORD,
    "email": EMAIL
})
print("Register Resp:", reg_resp)

# 2. 获取图形验证码进行登录
print("2. 获取图形验证码...")
cap_resp = json.loads(run_curl(f"{BASE_URL}/api/login_captcha"))
cap_data = cap_resp.get("data", {})
c_id = cap_data.get("captcha_id")
img_b64 = cap_data.get("image", "").split(",")[-1]
svg_text = base64.b64decode(img_b64).decode("utf-8")
code = "".join(re.findall(r'>([a-zA-Z0-9])</text>', svg_text))
print("Captcha ID:", c_id, "Code:", code)

# 3. 提交登录
for u in [USERNAME, EMAIL, "dcc9698a36fe"]:
    login_payload = {
        "username": u,
        "password": PASSWORD,
        "captcha_code": code,
        "captcha_id": c_id
    }
    print(f"3. 尝试使用 {u} 登录...")
    l_resp = run_curl(f"{BASE_URL}/api/user/login", login_payload)
    print("Login Resp:", l_resp)
    try:
        ld = json.loads(l_resp)
        if ld.get("success"):
            token = ld["data"].get("token") or ld["data"].get("access_token")
            print(f"🎉 a6api.vip 登录成功! Token: {token}")
            
            # 创建 API 密钥
            tok_resp = run_curl(f"{BASE_URL}/api/token", {
                "name": "Auto-GPM-Key",
                "remain_quota": -1,
                "expired_time": -1,
                "unlimited_quota": True
            })
            
            # 更新 147 本地数据库
            sql = f"""
            UPDATE upstream_sources 
            SET 
                upstream_access_token = '{token}',
                upstream_balance = 0.0,
                upstream_platform = 'newapi',
                upstream_groups = '["default"]',
                upstream_updated_at = extract(epoch from now())::bigint
            WHERE base_url = '{BASE_URL}';
            """
            subprocess.run(["docker", "exec", "493790aa913b_postgres", "psql", "-U", "newapi", "-d", "new-api", "-c", sql], check=True)
            print("✅ 147 Database Successfully UPDATED for a6api.vip!")
            break
    except Exception as e:
        print("Error parsing login:", e)
