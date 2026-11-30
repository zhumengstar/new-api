import requests
import json

targets = [
    "https://claudefoy.com",
    "https://api.opusapi.store",
    "https://foxrouter.org",
    "https://91tokenai.top",
    "https://api-models.com",
    "https://api.zcapi.xyz",
    "https://coai.fjk.qzz.io",
    "https://tk1688.com",
    "https://tokenshengsheng.com",
    "https://a6api.vip",
    "https://gpt.teamsoclo.site",
    "https://zendigikey.shop"
]

session = requests.Session()
session.headers.update({
    "User-Agent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
})

results = []

for url in targets:
    info = {"url": url}
    # 1. 探测 status
    try:
        r = session.get(f"{url}/api/status", timeout=8)
        if r.status_code == 200:
            s_data = r.json().get("data", {})
            info["status_ok"] = True
            info["system_name"] = s_data.get("system_name", "")
            info["turnstile_check"] = s_data.get("turnstile_check", False)
            info["turnstile_site_key"] = s_data.get("turnstile_site_key", "")
            info["email_verification"] = s_data.get("email_verification", False)
            info["register_enabled"] = s_data.get("register_enabled", True)
        else:
            info["status_ok"] = False
            info["status_code"] = r.status_code
    except Exception as e:
        info["status_ok"] = False
        info["error"] = str(e)
        
    # 2. 尝试用密码直接登录 (某些可能已经注册过)
    try:
        for u in ["1378484330@qq.com", "u1378484330"]:
            lr = session.post(f"{url}/api/user/login", json={"username": u, "password": "1378484330@qq.com"}, timeout=8)
            if lr.status_code == 200:
                ld = lr.json()
                if ld.get("success"):
                    info["direct_login_success"] = True
                    info["user_data"] = ld.get("data", {})
                    break
                else:
                    info[f"login_msg_{u}"] = ld.get("message")
            else:
                info[f"login_code_{u}"] = lr.status_code
    except Exception as e:
        info["login_err"] = str(e)
        
    results.append(info)
    print(f"[{url}] Checked: status_ok={info.get('status_ok')}, reg_enabled={info.get('register_enabled')}, turnstile={info.get('turnstile_check')}, email_verify={info.get('email_verification')}")
    if info.get("direct_login_success"):
        print(f"  🎉 Direct login SUCCESS for {url}!")
    else:
        print(f"  Msg: {info.get('login_msg_1378484330@qq.com') or info.get('login_code_1378484330@qq.com')}")

with open("/Users/zhangguohua/workspace/git/newapi-rc/scripts/audit_remaining_results.json", "w") as f:
    json.dump(results, f, indent=2, ensure_ascii=False)
