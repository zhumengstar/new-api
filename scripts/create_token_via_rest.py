import requests
import json
import subprocess

BASE_URL = "https://foxrouter.org"
ACCESS_TOKEN = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJ0b2tlbl91c2UiOiJhY2Nlc3MiLCJzaWQiOiI2Mjc0MTQ4OC03ZmRjLTRmNjItOGZlNi1jZDJiN2RhN2VmYTUiLCJ1diI6MSwic3YiOjEsImlzcyI6Im5ldy1hcGkiLCJzdWIiOiI5NDMiLCJhdWQiOlsibmV3LWFwaS1kYXNoYm9hcmQiXSwiZXhwIjoxNzkzNzgzOTAzLCJuYmYiOjE3OTM3ODI5OTgsImlhdCI6MTc5Mzc4MzAwMywianRpIjoiMzkyZjc1N2YtNTYxMi00NzYzLWE5MDktZDZlYTU5YmUxZjBmIn0.mVgmcVNTStb2O-FYDcpEdDh01BacnZNoeoRMHs-s-kA"

headers = {
    "Authorization": f"Bearer {ACCESS_TOKEN}",
    "Content-Type": "application/json",
    "User-Agent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36"
}

# 1. 创建 token
res = requests.post(f"{BASE_URL}/api/token/", headers=headers, json={
    "name": "Auto-GPM-Muling",
    "remain_quota": -1,
    "expired_time": -1,
    "unlimited_quota": True
})
print("Create Token Resp:", res.status_code, res.text)

# 2. 查询 token 列表
t_res = requests.get(f"{BASE_URL}/api/token/?p=1&size=20", headers=headers)
print("List Tokens Resp:", t_res.status_code, t_res.text)

key = None
if t_res.status_code == 200:
    items = t_res.json().get("data", {}).get("items", [])
    if items:
        key = items[0].get("key")

print("Acquired Key:", key)
if key:
    sql = f"""
    UPDATE upstream_sources 
    SET 
        upstream_access_token = '{key}',
        upstream_balance = 0.0,
        upstream_platform = 'newapi',
        upstream_groups = '["default"]',
        upstream_updated_at = extract(epoch from now())::bigint
    WHERE base_url = '{BASE_URL}';
    """
    cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
    subprocess.run(cmd, shell=True, check=True)
    print("✅ 147 Database successfully updated for foxrouter.org!")
