import json
import time
import requests
import subprocess
import urllib3
from concurrent.futures import ThreadPoolExecutor, as_completed
urllib3.disable_warnings(urllib3.exceptions.InsecureRequestWarning)

PASSWORDS = ["1378484330@qq.com", "12345678", "zgh19951110.", "1378484330"]
USERNAMES = ["1378484330", "u1378484330", "1378484330@qq.com"]
EMAIL = "1378484330@qq.com"

ADMIN_API = "http://127.0.0.1:3001"
ADMIN_AUTH = "Bearer eBHZOL73DWYkCQE7pD2ZsnYKoowxRA=="

def get_unauthenticated_sources():
    raw = subprocess.check_output([
        "docker", "exec", "493790aa913b_postgres",
        "psql", "-U", "root", "-d", "new-api", "-t", "-A", "-c",
        "SELECT id, base_url, upstream_platform FROM upstream_sources WHERE (upstream_access_token IS NULL OR upstream_access_token = '') AND base_url NOT LIKE '%147.124.216.251%' ORDER BY id;"
    ]).decode()
    items = []
    for line in raw.strip().splitlines():
        if "|" in line:
            parts = line.split("|")
            items.append({"id": int(parts[0]), "base_url": parts[1].strip().rstrip("/"), "platform": parts[2]})
    return items

def update_db_source(source_id, base_url, api_key, balance, groups, username=EMAIL, user_id=None):
    groups_json = json.dumps(groups) if groups else "{}"
    user_id_str = str(user_id) if user_id else ""
    balance_val = float(balance) if balance is not None else 0.0

    sql = f"""
UPDATE upstream_sources 
SET upstream_access_token = '{api_key}',
    upstream_balance = {balance_val},
    group_cost_ratios = '{groups_json}'::jsonb,
    upstream_username = '{username}',
    upstream_user_id = '{user_id_str}',
    updated_at = NOW()
WHERE id = {source_id};
"""
    cmd = ["docker", "exec", "493790aa913b_postgres", "psql", "-U", "root", "-d", "new-api", "-c", sql]
    subprocess.run(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    print(f"[{source_id}] [DB UPDATED] key={api_key[:10]}..., bal={balance_val}, groups={len(groups)}", flush=True)

def attempt_site(item):
    sid = item["id"]
    url = item["base_url"]
    s = requests.Session()
    s.headers.update({
        "User-Agent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36",
        "Accept": "application/json, text/plain, */*"
    })

    # Step 1: Status check
    st_data = {}
    try:
        r = s.get(f"{url}/api/status", timeout=4, verify=False)
        if r.status_code == 200:
            st_data = r.json().get("data", {})
    except Exception as e:
        print(f"[{sid}] {url} -> Unreachable: {str(e)[:40]}", flush=True)
        return {"id": sid, "url": url, "status": "unreachable", "error": str(e)[:40]}

    turnstile = bool(st_data.get("turnstile_check") or st_data.get("turnstile_site_key"))
    email_verification = bool(st_data.get("email_verification"))
    register_enabled = st_data.get("register_enabled", True)

    logged_in = False
    uid = None
    access_token = None
    login_user = ""

    # Step 2: Try Login first
    for uname in USERNAMES:
        for pwd in PASSWORDS:
            try:
                lr = s.post(f"{url}/api/user/login", json={"username": uname, "password": pwd}, timeout=4, verify=False)
                if lr.status_code == 200:
                    lj = lr.json()
                    if lj.get("success"):
                        logged_in = True
                        uid = lj.get("data", {}).get("id")
                        access_token = lj.get("data", {}).get("access_token") or lj.get("token")
                        login_user = uname
                        print(f"[{sid}] {url} -> LOGIN SUCCESS: user={uname}, uid={uid}", flush=True)
                        break
            except Exception:
                pass
        if logged_in:
            break

    # Step 3: If not logged in, try Register
    if not logged_in and not turnstile:
        for uname in ["u1378484330", "1378484330", "1378484330@qq.com"]:
            for pwd in [EMAIL, "12345678", "zgh19951110."]:
                try:
                    reg_body = {
                        "username": uname,
                        "password": pwd,
                        "email": EMAIL,
                        "verification_code": "",
                        "aff_code": ""
                    }
                    rr = s.post(f"{url}/api/user/register", json=reg_body, timeout=4, verify=False)
                    if rr.status_code == 200:
                        rj = rr.json()
                        msg = rj.get("message", "")
                        if rj.get("success"):
                            print(f"[{sid}] {url} -> REGISTER SUCCESS: user={uname}", flush=True)
                            lr = s.post(f"{url}/api/user/login", json={"username": uname, "password": pwd}, timeout=4, verify=False)
                            if lr.status_code == 200 and lr.json().get("success"):
                                logged_in = True
                                uid = lr.json().get("data", {}).get("id")
                                access_token = lr.json().get("data", {}).get("access_token") or lr.json().get("token")
                                login_user = uname
                                print(f"[{sid}] {url} -> POST-REG LOGIN SUCCESS: user={uname}, uid={uid}", flush=True)
                                break
                except Exception:
                    pass
            if logged_in:
                break

    # Step 4: Extract Key and Balance if logged in
    if logged_in:
        headers_user = {}
        if access_token:
            headers_user["Authorization"] = f"Bearer {access_token}"
        if uid:
            headers_user["New-Api-User"] = str(uid)

        # 4a. Get balance
        balance = 0.0
        try:
            self_res = s.get(f"{url}/api/user/self", headers=headers_user, timeout=4, verify=False)
            if self_res.status_code == 200:
                self_data = self_res.json().get("data", {})
                quota = self_data.get("quota", 0)
                balance = round(quota / 500000.0, 4)
        except Exception:
            pass

        # 4b. Find or create API token
        api_key = None
        try:
            tokens_res = s.get(f"{url}/api/token/?p=0&size=10", headers=headers_user, timeout=4, verify=False)
            if tokens_res.status_code == 200:
                toks = tokens_res.json().get("data", [])
                if toks and isinstance(toks, list) and len(toks) > 0:
                    api_key = toks[0].get("key")
        except Exception:
            pass

        if not api_key:
            try:
                new_tok = s.post(f"{url}/api/token/", headers=headers_user, json={
                    "name": "default",
                    "remain_quota": -1,
                    "expired_time": -1,
                    "unlimited_quota": True
                }, timeout=4, verify=False)
                if new_tok.status_code == 200:
                    tok_data = new_tok.json().get("data", {})
                    if isinstance(tok_data, dict):
                        api_key = tok_data.get("key")
                    elif isinstance(tok_data, str):
                        api_key = tok_data
            except Exception:
                pass

        if not api_key and access_token:
            api_key = access_token

        # 4c. Fetch groups
        groups = {}
        try:
            gr_res = s.get(f"{url}/api/user/self/groups", headers=headers_user, timeout=4, verify=False)
            if gr_res.status_code == 200:
                groups = gr_res.json().get("data", {})
                if not isinstance(groups, dict):
                    groups = {}
        except Exception:
            pass

        if not groups:
            try:
                gr_res2 = s.get(f"{url}/api/group_ratio", headers=headers_user, timeout=4, verify=False)
                if gr_res2.status_code == 200:
                    groups = gr_res2.json().get("data", {})
                    if not isinstance(groups, dict):
                        groups = {}
            except Exception:
                pass

        if api_key:
            update_db_source(sid, url, api_key, balance, groups, username=login_user or EMAIL, user_id=uid)
            return {"id": sid, "url": url, "status": "success", "key": api_key, "balance": balance, "groups": groups}
        else:
            return {"id": sid, "url": url, "status": "no_key", "balance": balance}

    reason = "Turnstile required" if turnstile else ("Email verification required" if email_verification else "Registration failed / manual approval")
    print(f"[{sid}] {url} -> {reason}", flush=True)
    return {"id": sid, "url": url, "status": "failed", "reason": reason}

def main():
    items = get_unauthenticated_sources()
    print(f"Total unauthenticated sources to process concurrently: {len(items)}", flush=True)
    results = []

    with ThreadPoolExecutor(max_workers=10) as executor:
        future_to_item = {executor.submit(attempt_site, item): item for item in items}
        for future in as_completed(future_to_item):
            try:
                res = future.result()
                results.append(res)
            except Exception as e:
                item = future_to_item[future]
                results.append({"id": item["id"], "url": item["base_url"], "status": "error", "error": str(e)})

    with open("/tmp/auto_register_results.json", "w") as f:
        json.dump(results, f, indent=2, ensure_ascii=False)

    successes = [r for r in results if r.get("status") == "success"]
    print("\n" + "="*50, flush=True)
    print(f"Execution complete! Successfully acquired keys: {len(successes)} / {len(items)}", flush=True)
    for s in successes:
        print(f"  + [{s['id']}] {s['url']} | Key: {s['key'][:12]}... | Bal: ${s.get('balance', 0)} | Groups: {len(s.get('groups', {}))}", flush=True)

if __name__ == "__main__":
    main()
