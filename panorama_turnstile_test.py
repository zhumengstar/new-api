#!/usr/bin/env python3
import subprocess, json, urllib.request, ssl, time, re
from concurrent.futures import ThreadPoolExecutor, as_completed

ctx = ssl.create_default_context()
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE

known_console_map = {
    "https://direct.apiloop.top": "https://www.apiloop.top",
    "https://direct-vapi.chuangxiangai.asia": "https://vapi.chuangxiangai.asia",
    "https://global-api.mysandbox.vip": "https://mysandbox.vip",
    "https://cnd-coo-new.pages.dev": "https://api.code-relay.com",
    "https://fuck.cccapi.top": "https://cccapi.top",
    "https://api.vakv.cn": "https://vakv.cn",
    "https://monkeyapi.net": "https://stable.monkeyapi.net",
    "https://api.change2pro.com": "https://change2pro.com",
    "https://direct.hongai.co": "https://hongai.co",
    "https://api.auash.com": "https://auash.com",
    "https://api.pandatk.com": "https://pandatk.com",
}

def resolve_console(base_url, dash_url):
    b = base_url.strip().rstrip('/')
    d = dash_url.strip().rstrip('/') if dash_url else ''
    if d and d != 'default':
        return d
    if b in known_console_map:
        return known_console_map[b]
    return b

def get_db_sites():
    cmd = [
        'docker', 'exec', '493790aa913b_postgres', 'psql', '-U', 'root', '-d', 'new-api',
        '-t', '-A', '-F', '|', '-c',
        "SELECT id, base_url, wechat_name, dashboard_url, upstream_platform, upstream_access_token, upstream_refresh_token FROM upstream_sources WHERE base_url != 'default' AND upstream_platform NOT IN ('internal', 'official') ORDER BY id;"
    ]
    raw = subprocess.check_output(cmd).decode('utf-8')
    sites = []
    for line in raw.strip().split('\n'):
        if not line.strip(): continue
        p = line.split('|')
        sites.append({
            'id': p[0],
            'base_url': p[1],
            'wechat_name': p[2],
            'dashboard_url': p[3],
            'platform': p[4],
            'token': p[5] if len(p) > 5 else '',
            'refresh_token': p[6] if len(p) > 6 else '',
        })
    return sites

def get_channel_stats():
    cmd = [
        'docker', 'exec', '493790aa913b_postgres', 'psql', '-U', 'root', '-d', 'new-api',
        '-t', '-A', '-F', '|', '-c',
        "SELECT base_url, count(*) as total, count(CASE WHEN key != '' AND key NOT LIKE '%\*%' THEN 1 END) as with_key FROM channels WHERE status = 1 GROUP BY base_url;"
    ]
    raw = subprocess.check_output(cmd).decode('utf-8')
    stats = {}
    for line in raw.strip().split('\n'):
        if not line.strip(): continue
        p = line.split('|')
        b = p[0].strip().rstrip('/')
        stats[b] = {'total': int(p[1]), 'with_key': int(p[2])}
    return stats

def test_site(site, ch_stats):
    base_url = site['base_url'].rstrip('/')
    console_url = resolve_console(base_url, site['dashboard_url'])
    token = site['token']
    platform = site['platform']

    res = {
        'id': site['id'],
        'base_url': base_url,
        'console_url': console_url,
        'platform': platform,
        'has_token': bool(token),
        'turnstile_detected': False,
        'token_valid': False,
        'refresh_token_valid': False,
        'key_management_ok': False,
        'error': '',
        'total_channels': ch_stats.get(base_url, {}).get('total', 0),
        'keys_count': ch_stats.get(base_url, {}).get('with_key', 0),
    }

    # 1. 探测控制台网页是否使用了 Turnstile
    try:
        req = urllib.request.Request(console_url, headers={'User-Agent': 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)'})
        with urllib.request.urlopen(req, timeout=4, context=ctx) as r:
            html = r.read().decode('utf-8', errors='ignore')
            if 'challenges.cloudflare.com' in html or 'cf-turnstile' in html or 'turnstile' in html:
                res['turnstile_detected'] = True
    except Exception as e:
        pass

    # 2. 测试凭证有效性（免盾调用 API）
    if platform == 'sub2api' or token.startswith('eyJ'):
        # 测试 GET /api/v1/groups/available 或 /api/v1/groups/rates
        headers = {
            'User-Agent': 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)',
            'Content-Type': 'application/json'
        }
        if token:
            headers['Authorization'] = f'Bearer {token}'

        test_url = f"{console_url}/api/v1/groups/rates"
        try:
            req = urllib.request.Request(test_url, headers=headers)
            with urllib.request.urlopen(req, timeout=5, context=ctx) as r:
                if r.status in (200, 204):
                    res['token_valid'] = True
        except urllib.error.HTTPError as he:
            if he.code == 404:
                # 尝试 /api/v1/keys
                try:
                    req2 = urllib.request.Request(f"{console_url}/api/v1/keys", headers=headers)
                    with urllib.request.urlopen(req2, timeout=5, context=ctx) as r2:
                        if r2.status in (200, 204):
                            res['token_valid'] = True
                            res['key_management_ok'] = True
                except Exception as e2:
                    res['error'] = f'HTTP {he.code}/{e2}'
            else:
                res['error'] = f'HTTP {he.code}'
        except Exception as e:
            res['error'] = str(e)[:40]

        # 检查 /api/v1/keys 是否可用
        if res['token_valid'] and not res['key_management_ok']:
            try:
                req_k = urllib.request.Request(f"{console_url}/api/v1/keys", headers=headers)
                with urllib.request.urlopen(req_k, timeout=5, context=ctx) as rk:
                    if rk.status in (200, 204):
                        res['key_management_ok'] = True
            except:
                pass

        # 验证 refresh_token 刷新能力
        if site['refresh_token']:
            try:
                body = json.dumps({'refresh_token': site['refresh_token']}).encode('utf-8')
                ref_req = urllib.request.Request(f"{console_url}/api/v1/auth/refresh", data=body, headers={'Content-Type': 'application/json', 'User-Agent': 'Mozilla/5.0'}, method='POST')
                with urllib.request.urlopen(ref_req, timeout=5, context=ctx) as rr:
                    rb = json.loads(rr.read().decode('utf-8'))
                    if rb.get('code') == 0:
                        res['refresh_token_valid'] = True
            except:
                pass

    else:
        # NewAPI / OneAPI
        headers = {
            'User-Agent': 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)',
            'Accept': 'application/json'
        }
        if token:
            headers['Authorization'] = f'Bearer {token}'

        test_url = f"{console_url}/api/user/self"
        try:
            req = urllib.request.Request(test_url, headers=headers)
            with urllib.request.urlopen(req, timeout=5, context=ctx) as r:
                if r.status == 200:
                    res['token_valid'] = True
        except urllib.error.HTTPError as he:
            res['error'] = f'HTTP {he.code}'
        except Exception as e:
            res['error'] = str(e)[:40]

        # 检查 /api/token/ 令牌管理接口
        if res['token_valid']:
            try:
                req_t = urllib.request.Request(f"{console_url}/api/token/?p=0&size=1", headers=headers)
                with urllib.request.urlopen(req_t, timeout=5, context=ctx) as rt:
                    if rt.status == 200:
                        res['key_management_ok'] = True
            except:
                pass

    return res

def main():
    sites = get_db_sites()
    ch_stats = get_channel_stats()
    print(f"=== 开始全覆盖检测生产环境 {len(sites)} 个外部上游站点 ===")

    results = []
    with ThreadPoolExecutor(max_workers=10) as executor:
        futures = {executor.submit(test_site, s, ch_stats): s for s in sites}
        for f in as_completed(futures):
            res = f.result()
            results.append(res)
            shield = "[🛡️Turnstile防护]" if res['turnstile_detected'] else "[无盾/直连]"
            valid = "✅凭证健康" if res['token_valid'] else f"❌失败({res['error']})"
            key_mgr = "🔑Key管理OK" if res['key_management_ok'] else "⚠️Key受限"
            key_stat = f"{res['keys_count']}/{res['total_channels']}配齐"
            print(f"[{res['platform']}] {shield} {res['base_url']} -> {valid} | {key_mgr} | 分组Key: {key_stat}")

    total = len(results)
    turnstile_cnt = sum(1 for r in results if r['turnstile_detected'])
    valid_cnt = sum(1 for r in results if r['token_valid'])
    key_mgr_cnt = sum(1 for r in results if r['key_management_ok'])
    
    total_ch = sum(r['total_channels'] for r in results)
    total_keys = sum(r['keys_count'] for r in results)

    print("\n=================== 全覆盖测试与健康统计报告 ===================")
    print(f"总检测站点数: {total}")
    print(f"检测到 Cloudflare Turnstile 防护的站点数: {turnstile_cnt} ({turnstile_cnt/total*100:.1f}%)")
    print(f"免密/免盾凭证有效率 (Token Valid): {valid_cnt}/{total} ({valid_cnt/total*100:.1f}%)")
    print(f"具备 Key 全自动生成与管理权限站点: {key_mgr_cnt}/{total} ({key_mgr_cnt/total*100:.1f}%)")
    print(f"生产渠道分组 Key 配齐率: {total_keys}/{total_ch} ({total_keys/total_ch*100:.2f}%)")
    print("================================================================")

if __name__ == '__main__':
    main()
