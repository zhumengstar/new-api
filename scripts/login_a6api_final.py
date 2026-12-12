import requests
import base64
import re
import subprocess

session = requests.Session()
session.headers.update({
    "User-Agent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36"
})

r = session.get("https://a6api.vip/api/login_captcha").json()
data = r.get("data", {})
c_id = data.get("captcha_id")
img_b64 = data.get("image", "").split(",")[-1]
svg_text = base64.b64decode(img_b64).decode("utf-8")
code = "".join(re.findall(r'>([a-zA-Z0-9])</text>', svg_text))
print("Captcha ID:", c_id, "Code:", code)

# 尝试所有可能的用户名组合
usernames = ["dcc9698a36fe", "u1378484330", "1378484330@qq.com"]
pwd = "1378484330@qq.com"

token = None
for u in usernames:
    # 每次刷新一个验证码
    r = session.get("https://a6api.vip/api/login_captcha").json()
    c_id = r.get("data", {}).get("captcha_id")
    img_b64 = r.get("data", {}).get("image", "").split(",")[-1]
    svg_text = base64.b64decode(img_b64).decode("utf-8")
    code = "".join(re.findall(r'>([a-zA-Z0-9])</text>', svg_text))
    
    payload = {
        "username": u,
        "password": pwd,
        "captcha_code": code,
        "captcha_id": c_id
    }
    res = session.post("https://a6api.vip/api/user/login", json=payload)
    print(f"Login try with '{u}':", res.status_code, res.text)
    if res.status_code == 200 and res.json().get("success"):
        ud = res.json().get("data", {})
        token = ud.get("token") or ud.get("access_token")
        print(f"🎉 a6api.vip Login SUCCESS! Token: {token}")
        break

if token:
    sql = f"""
    UPDATE upstream_sources 
    SET 
        upstream_access_token = '{token}',
        upstream_balance = 0.0,
        upstream_platform = 'newapi',
        upstream_groups = '["default"]',
        upstream_updated_at = extract(epoch from now())::bigint
    WHERE base_url = 'https://a6api.vip';
    """
    cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
    subprocess.run(cmd, shell=True, check=True)
    print("✅ 147 Database UPDATED for a6api.vip!")
