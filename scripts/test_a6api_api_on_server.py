import requests

PROXIES = {"http": "socks5://127.0.0.1:11080", "https": "socks5://127.0.0.1:11080"}
headers = {
    "User-Agent": "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36"
}

# 1. 尝试发送验证码
r1 = requests.get("https://a6api.vip/api/verification?email=1378484330@qq.com", headers=headers, proxies=PROXIES, timeout=10)
print("Verify Resp:", r1.status_code, r1.text)

# 2. 检查 status
r2 = requests.get("https://a6api.vip/api/status", headers=headers, proxies=PROXIES, timeout=10)
print("Status Resp:", r2.status_code, r2.text[:200])
