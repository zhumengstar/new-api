import subprocess
import json
import base64
import re

USERNAME = "1378484330@qq.com"
PASSWORD = "a29e9667fea6"
BASE_URL = "https://a6api.vip"

# 1. 验证码与登录
cmd_cap = ["ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251", "curl -s --socks5 127.0.0.1:11080 'https://a6api.vip/api/login_captcha'"]
cap_raw = subprocess.run(cmd_cap, capture_output=True, text=True).stdout
cap_json = json.loads(cap_raw)
c_id = cap_json["data"]["captcha_id"]
svg = base64.b64decode(cap_json["data"]["image"].split(",")[-1]).decode("utf-8")
code = "".join(re.findall(r'>([a-zA-Z0-9])</text>', svg))

payload = {
    "username": USERNAME,
    "password": PASSWORD,
    "captcha_code": code,
    "captcha_id": c_id
}

# 登录并保存 cookie 到 /tmp/a6_cookie.txt
cmd_login = [
    "ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251",
    f"curl -s -c /tmp/a6_cookie.txt -X POST -H 'Content-Type: application/json' -d '{json.dumps(payload)}' 'https://a6api.vip/api/user/login'"
]
l_res = subprocess.run(cmd_login, capture_output=True, text=True).stdout
print("Login result:", l_res)

# 2. 查询 /api/user/self
cmd_self = [
    "ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251",
    "curl -s -b /tmp/a6_cookie.txt 'https://a6api.vip/api/user/self'"
]
self_res = subprocess.run(cmd_self, capture_output=True, text=True).stdout
print("User Self:", self_res)

# 3. 创建 Token
cmd_create = [
    "ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251",
    """curl -s -b /tmp/a6_cookie.txt -X POST -H 'Content-Type: application/json' -d '{"name":"Auto-GPM-Muling","remain_quota":-1,"expired_time":-1,"unlimited_quota":true}' 'https://a6api.vip/api/token'"""
]
create_res = subprocess.run(cmd_create, capture_output=True, text=True).stdout
print("Create Token:", create_res)

# 4. 获取 Token 列表
cmd_tokens = [
    "ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251",
    "curl -s -b /tmp/a6_cookie.txt 'https://a6api.vip/api/token/?p=1&size=10'"
]
tokens_res = subprocess.run(cmd_tokens, capture_output=True, text=True).stdout
print("Tokens List:", tokens_res)

key = None
try:
    items = json.loads(tokens_res).get("data", [])
    if items:
        key = items[0].get("key")
except Exception as e:
    print("Parse error:", e)

print(f"🎉 FINAL a6api.vip LIVE KEY: {key}")

if key:
    sql = f"""
    UPDATE upstream_sources 
    SET 
        upstream_access_token = '{key}',
        upstream_balance = 0.0,
        upstream_platform = 'newapi',
        upstream_username = '{USERNAME}',
        upstream_password = '{PASSWORD}',
        upstream_groups = '["default"]',
        upstream_updated_at = extract(epoch from now())::bigint
    WHERE base_url = '{BASE_URL}';
    """
    cmd_db = ["ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251", f"""docker exec 493790aa913b_postgres psql -U newapi -d new-api -c "{sql}" """]
    subprocess.run(cmd_db, check=True)
    print("✅ 147 Database Successfully UPDATED with LIVE API KEY for a6api.vip!")
