import subprocess
import json
import base64
import re

USERNAME = "a29e9667fea6"
PASSWORD = "1378484330@qq.com"
BASE_URL = "https://a6api.vip"

# 1. 获取图形验证码
print("1. 获取验证码...")
cmd_cap = ["ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251", "curl -s --socks5 127.0.0.1:11080 'https://a6api.vip/api/login_captcha'"]
cap_raw = subprocess.run(cmd_cap, capture_output=True, text=True).stdout
cap_json = json.loads(cap_raw)
c_id = cap_json["data"]["captcha_id"]
img_b64 = cap_json["data"]["image"].split(",")[-1]
svg = base64.b64decode(img_b64).decode("utf-8")
chars = re.findall(r'>([a-zA-Z0-9])</text>', svg)
code = "".join(chars)
print(f"Captcha ID: {c_id}, Code: {code}")

# 2. 登录
print(f"2. 正在以 {USERNAME} 登录...")
payload = {
    "username": USERNAME,
    "password": PASSWORD,
    "captcha_code": code,
    "captcha_id": c_id
}
cmd_login = [
    "ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251",
    f"curl -s --socks5 127.0.0.1:11080 -c /tmp/a6_cookie.txt -X POST -H 'Content-Type: application/json' -d '{json.dumps(payload)}' 'https://a6api.vip/api/user/login'"
]
l_raw = subprocess.run(cmd_login, capture_output=True, text=True).stdout
print("Login Result:", l_raw)

login_data = json.loads(l_raw)
if login_data.get("success"):
    u_info = login_data.get("data", {})
    token = u_info.get("token") or u_info.get("access_token")
    quota = u_info.get("quota", 0)
    balance = round(quota / 500000.0, 4)
    print(f"🎉 a6api.vip 登录完全成功! Token: {token}, Balance: ${balance}")
    
    # 3. 创建 API 密钥
    headers_arg = f"-H 'Authorization: Bearer {token}'" if token else "-b /tmp/a6_cookie.txt"
    cmd_tok = [
        "ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251",
        f"curl -s --socks5 127.0.0.1:11080 {headers_arg} -X POST -H 'Content-Type: application/json' -d '{{\"name\":\"Auto-GPM-Key\",\"remain_quota\":-1,\"expired_time\":-1,\"unlimited_quota\":true}}' 'https://a6api.vip/api/token'"
    ]
    t_res = subprocess.run(cmd_tok, capture_output=True, text=True).stdout
    print("Token Create Result:", t_res)
    
    # 查询 token 列表
    cmd_list = [
        "ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251",
        f"curl -s --socks5 127.0.0.1:11080 {headers_arg} 'https://a6api.vip/api/token/?p=1&size=10'"
    ]
    t_list = subprocess.run(cmd_list, capture_output=True, text=True).stdout
    print("Tokens List:", t_list[:200])
    
    final_key = token
    try:
        items = json.loads(t_list).get("data", [])
        if items and items[0].get("key"):
            final_key = items[0]["key"]
    except:
        pass
        
    # 4. 更新 147 数据库
    sql = f"""
    UPDATE upstream_sources 
    SET 
        upstream_access_token = '{final_key}',
        upstream_balance = {balance},
        upstream_platform = 'newapi',
        upstream_username = '{USERNAME}',
        upstream_groups = '["default"]',
        upstream_updated_at = extract(epoch from now())::bigint
    WHERE base_url = '{BASE_URL}';
    """
    cmd_db = ["ssh", "-p", "222", "-o", "ControlMaster=no", "root@147.124.216.251", f"""docker exec 493790aa913b_postgres psql -U newapi -d new-api -c "{sql}" """]
    subprocess.run(cmd_db, check=True)
    print("🎉🎉 147 Database Successfully UPDATED for a6api.vip!")
