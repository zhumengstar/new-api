import requests
import subprocess

JWT = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJ0b2tlbl91c2UiOiJhY2Nlc3MiLCJzaWQiOiJlNWY5N2EzOS1mYWIyLTRlMmQtOGUwYS1jYzRjM2FmMjBjZTUiLCJ1diI6MSwic3YiOjEsImlzcyI6Im5ldy1hcGkiLCJzdWIiOiI4NjMiLCJhdWQiOlsibmV3LWFwaS1kYXNoYm9hcmQiXSwiZXhwIjoxNzkzNzk2MDE5LCJuYmYiOjE3OTM3OTUxMTQsImlhdCI6MTc5Mzc5NTExOSwianRpIjoiYWRiMDM2YzUtNDc5NC00ZjdkLWI0ODEtZjE5Mjc5Nzc4ZWUwIn0.2vnyLzNPLvTA39ck8Prc6JbxJ0bj6AhImvt6IozLyhs"
BASE_URL = "https://api-models.com"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"

headers = {
    "Authorization": f"Bearer {JWT}",
    "Content-Type": "application/json"
}

# 1. Check user self
r = requests.get(f"{BASE_URL}/api/user/self", headers=headers)
print("User self:", r.status_code, r.json())

# 2. Create Token
r = requests.post(f"{BASE_URL}/api/token/", headers=headers, json={
    "name": "Auto-GPM-Muling",
    "remain_quota": -1,
    "expired_time": -1,
    "unlimited_quota": True
})
print("Create token:", r.status_code, r.json())

# 3. List Tokens
r = requests.get(f"{BASE_URL}/api/token/?p=1&size=10", headers=headers)
print("List tokens:", r.status_code, r.json())
res = r.json()
token_id = None
if isinstance(res.get("data"), dict):
    items = res["data"].get("items", [])
    if items:
        token_id = items[0].get("id")
elif isinstance(res.get("data"), list) and res["data"]:
    token_id = res["data"][0].get("id")
    
if token_id:
    print(f"Token ID: {token_id}, requesting unmasked key...")
    r = requests.post(f"{BASE_URL}/api/token/{token_id}/key", headers=headers)
    print("Key endpoint response:", r.status_code, r.json())
    key_data = r.json().get("data")
    key = key_data.get("key") if isinstance(key_data, dict) else key_data
    print("LIVE KEY:", key)
    
    if key:
        # Test /v1/models
        r_models = requests.get(f"{BASE_URL}/v1/models", headers={"Authorization": f"Bearer {key}"}, timeout=8)
        print("Models test status:", r_models.status_code, "Models sample:", r_models.text[:150])
        
        # Update 147 DB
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
        cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
        subprocess.run(cmd, shell=True, check=True)
        print("🎉🎉🎉 DATABASE UPDATED SUCCESSFULLY FOR api-models.com!")
