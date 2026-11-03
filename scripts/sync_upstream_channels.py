import json
import re
import urllib.request
import urllib.error
import ssl
import subprocess
import difflib
import sys

ctx = ssl.create_default_context()
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE

def run_psql(query):
    cmd = [
        "docker", "exec", "-i", "493790aa913b_postgres",
        "psql", "-U", "root", "-d", "new-api", "-t", "-A", "-c", query
    ]
    p = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    if p.returncode != 0:
        raise Exception(f"SQL error: {p.stderr}")
    return p.stdout.strip()

def get_standard_models():
    res = run_psql("select json_object_keys(value::json) from options where key in ('ModelRatio', 'ModelPrice');")
    models = set(line.strip() for line in res.split('\n') if line.strip())
    extras = [
        "claude-3-5-sonnet", "claude-3-7-sonnet", "claude-3-5-haiku", "claude-3-opus",
        "claude-opus-4-6", "claude-opus-4-6-c", "claude-opus-4-6-thinking", "claude-opus-4-6-thinking-c",
        "claude-sonnet-4-6", "claude-sonnet-4-6-c", "claude-sonnet-4-6-thinking",
        "gemini-2.5-pro", "gemini-2.5-flash", "gemini-2.5-flash-lite", "gemini-2.0-flash",
        "gemini-1.5-pro", "gemini-1.5-flash", "gemini-1.5-flash-8b",
        "gemini-3.1-flash-lite", "gemini-3.1-flash-lite-preview", "gemini-3-pro-preview",
        "gemini-3-flash", "gemini-3-flash-preview",
        "gemini-3.5-flash", "gemini-3.6-flash", "gemini-3.7-flash", "gemini-3.8-flash", "gemini-4-argon",
        "gpt-4o", "gpt-4o-mini", "o1", "o1-mini", "o1-preview", "o3-mini", "deepseek-chat", "deepseek-reasoner"
    ]
    models.update(extras)
    return sorted(list([m for m in models if not m.startswith('a/')]))

def parse_model_version(name):
    lower = name.lower().strip()
    if lower.startswith('a/'):
        lower = lower[2:]
    lower_no_date = re.sub(r'-\d{8}\b', '', lower)
    
    # 优先匹配带小数点的版本 X.Y 或 X-Y (如 3.8, 3.5, 3.1, 4.6, 5.5, 2.5, 1.5)
    m = re.search(r'(?<![a-z0-9])(\d+)[\.-](\d{1,2})\b', lower_no_date)
    if m:
        return f'{m.group(1)}.{m.group(2)}'
    
    # 其次匹配特定前缀后的整数版本 (如 gpt-4, o1, o3, gemini-3)
    m2 = re.search(r'(?:gpt|gemini|o|opus|sonnet|haiku)[-_]?(\d+)', lower_no_date)
    if m2:
        return m2.group(1)
        
    return ''

def tokenize_model(name):
    lower = name.lower().strip()
    if lower.startswith('a/'):
        lower = lower[2:]
    elif '/' in lower:
        lower = lower.split('/')[-1]
    is_c = False
    if lower.endswith('-c'):
        is_c = True
        lower = lower[:-2]
    
    tokens = re.split(r'[-_\.]+', lower)
    tokens = [t for t in tokens if t]
    
    families = {'gemini', 'claude', 'gpt', 'deepseek', 'qwen', 'llama', 'o1', 'o3', 'mistral'}
    family = next((t for t in tokens if t in families), 'unknown')
    
    tier_words = {'opus', 'sonnet', 'haiku', 'flash', 'lite', 'pro', 'ultra', 'mini', 'plus', 'turbo', 'max'}
    tiers = {t for t in tokens if t in tier_words}
    
    version = parse_model_version(name)
    
    return {
        'name': name,
        'clean': '-'.join(tokens),
        'tokens': set(tokens),
        'family': family,
        'tiers': tiers,
        'version': version,
        'is_c': is_c
    }

def is_same_class(req_feat, up_feat):
    if req_feat['family'] != 'unknown' and up_feat['family'] != 'unknown':
        if req_feat['family'] != up_feat['family']:
            return False
            
    if req_feat['tiers'] != up_feat['tiers']:
        return False
        
    # 核心修复：版本号必须严格完全一致！严禁跨版本 (如 3.8 -> 3, 3.5 -> 3, 3.7 -> 3.5)
    v1 = req_feat.get('version', '')
    v2 = up_feat.get('version', '')
    if v1 and v2:
        if v1 != v2:
            return False
    elif (v1 and not v2) or (v2 and not v1):
        # 一方有明确版本号而另一方没有，禁止跨代匹配
        return False
            
    return True

def compute_similarity(req_feat, up_feat):
    if not is_same_class(req_feat, up_feat):
        return 0.0
    t1 = req_feat['tokens']
    t2 = up_feat['tokens']
    ignore = {'preview', 'latest', 'exp', 'chat', 'instruct'}
    t1_clean = {t for t in t1 if t not in ignore and not re.match(r'^\d{8}$', t)}
    t2_clean = {t for t in t2 if t not in ignore and not re.match(r'^\d{8}$', t)}
    
    jaccard = len(t1_clean & t2_clean) / max(len(t1_clean | t2_clean), 1)
    seq = difflib.SequenceMatcher(None, req_feat['clean'], up_feat['clean']).ratio()
    return 0.4 * jaccard + 0.6 * seq

def fetch_upstream_models(base_url, key, channel_type):
    base_url = (base_url or '').strip().rstrip('/')
    if not base_url:
        return None
    url = f"{base_url}/v1/models"
    
    headers = {
        "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) NewAPI-AutoModelSync/2.0",
        "Accept": "application/json"
    }
    first_key = key.split('\n')[0].strip().split(',')[0].strip() if key else ''
    if first_key:
        if channel_type == 14:  # Anthropic Claude
            headers["x-api-key"] = first_key
            headers["anthropic-version"] = "2023-06-01"
        headers["Authorization"] = f"Bearer {first_key}"
        
    req = urllib.request.Request(url, headers=headers, method="GET")
    try:
        with urllib.request.urlopen(req, timeout=5, context=ctx) as resp:
            if resp.status != 200:
                return None
            body = resp.read().decode('utf-8')
            res = json.loads(body)
            data = res.get('data') or res.get('models') or []
            return [item['id'] for item in data if isinstance(item, dict) and 'id' in item]
    except Exception:
        return None
    return None

def is_invalid_cross_version_mapping(k, v):
    """
    检测是否为不合理的跨版本映射 (如 3.8/3.7/3.6/3.5 -> 3 等)
    """
    v_k = parse_model_version(k)
    v_v = parse_model_version(v)
    if v_k and v_v and v_k != v_v:
        return True
    return False

def clean_channel_mapping(mapping_dict, is_per_call):
    clean = {}
    for k, v in mapping_dict.items():
        k_clean = k.strip()
        v_clean = v.strip()
        if not k_clean or not v_clean or k_clean == v_clean or k_clean.startswith('a/'):
            continue
        if not is_per_call and k_clean.endswith('-c'):
            continue
        if is_invalid_cross_version_mapping(k_clean, v_clean):
            continue
        clean[k_clean] = v_clean
        
    # 过滤双向环路 (A -> B 且 B -> A)
    for k in list(clean.keys()):
        v = clean.get(k)
        if v in clean and clean[v] == k:
            del clean[k]
            
    return clean

def main():
    apply_changes = "--apply" in sys.argv
    raw_standard_models = get_standard_models()
    std_feats = [tokenize_model(m) for m in raw_standard_models]
    
    sql = "select coalesce(json_agg(row_to_json(t))::text, '[]') from (select id, name, type, coalesce(base_url, '') as base_url, coalesce(key, '') as key, coalesce(models, '') as models, coalesce(model_mapping, '') as model_mapping, coalesce(\"group\", '') as group_name from channels where status = 1 order by id asc) t;"
    raw_json = run_psql(sql)
    channels = json.loads(raw_json)
    print(f"=== 当前启用渠道总数: {len(channels)} ===")
    
    updated_count = 0
    pulled_count = 0
    
    for ch in channels:
        ch_id = ch['id']
        name = ch['name']
        ch_type = ch['type']
        base_url = ch['base_url']
        key = ch['key']
        cur_models_str = ch['models']
        cur_mapping_str = ch['model_mapping']
        ch_group = ch.get('group_name', '')
        
        group_list = [g.strip() for g in ch_group.split(',') if g.strip()]
        is_per_call = any('按次' in g for g in group_list)
        
        cur_mapping = {}
        if cur_mapping_str and cur_mapping_str.strip() not in ('{}', ''):
            try:
                cur_mapping = json.loads(cur_mapping_str)
            except Exception:
                cur_mapping = {}
                
        up_models = fetch_upstream_models(base_url, key, ch_type)
        if not up_models:
            # 上游无法拉取列表时，净化存量 mapping 和 models
            cleaned_mapping = clean_channel_mapping(cur_mapping, is_per_call)
            cur_list = [m.strip() for m in cur_models_str.split(',') if m.strip()]
            if not is_per_call:
                cur_list = [m for m in cur_list if not m.endswith('-c')]
            if apply_changes:
                models_joined = ",".join(cur_list)
                mapping_json = json.dumps(cleaned_mapping, ensure_ascii=False).replace("'", "''")
                update_sql = f"update channels set models = '{models_joined}', model_mapping = '{mapping_json}' where id = {ch_id};"
                run_psql(update_sql)
                updated_count += 1
            continue
            
        pulled_count += 1
        
        # 特殊保护：mysandbox opus4.6 分组排除 sonnet
        is_opus_only_channel = ('opus4.6' in name.lower() or 'opus4.6' in ch_group.lower()) and 'mysandbox.vip' in base_url.lower()
        if is_opus_only_channel:
            up_models = [u for u in up_models if 'sonnet' not in u.lower()]
            
        up_feats = [tokenize_model(u) for u in up_models]
        raw_matched_models = []
        new_mapping = dict(cur_mapping)
        
        # 1. 优先原名匹配 (1:1 原生匹配，不建映射)
        up_name_set = set(up_models)
        for sf in std_feats:
            if is_opus_only_channel and 'sonnet' in sf['name'].lower():
                continue
            if not is_per_call and sf['name'].endswith('-c'):
                continue
                
            # 原名精确存在
            if sf['name'] in up_name_set:
                raw_matched_models.append(sf['name'])
                # 如果此前存在跨版本荒谬映射，移除之
                if sf['name'] in new_mapping and is_invalid_cross_version_mapping(sf['name'], new_mapping[sf['name']]):
                    del new_mapping[sf['name']]
                continue
                
            # 严格同版本前缀 (如 a/gemini-3.8-flash)
            prefixed = f"a/{sf['name']}"
            if prefixed in up_name_set:
                raw_matched_models.append(sf['name'])
                new_mapping[sf['name']] = prefixed
                continue
                
            # 寻找同版本、同阶梯最佳匹配
            best_score = 0.0
            best_up = None
            for uf in up_feats:
                if sf['clean'] == uf['clean']:
                    best_score = 1.0
                    best_up = uf['name']
                    break
                score = compute_similarity(sf, uf)
                if score > best_score and score >= 0.88:
                    best_score = score
                    best_up = uf['name']
            
            if best_up:
                # 再次核验：版本必须完全相同！严禁跨版本
                if not is_invalid_cross_version_mapping(sf['name'], best_up):
                    raw_matched_models.append(sf['name'])
                    if sf['name'] != best_up:
                        new_mapping[sf['name']] = best_up

        # 去重与规范化
        clean_models = []
        date_pattern = re.compile(r'-\d{8}$')
        for m in raw_matched_models:
            m_no_date = date_pattern.sub('', m.strip().replace('a/', ''))
            if not is_per_call and m_no_date.endswith('-c'):
                continue
            clean_models.append(m_no_date)
        clean_models = sorted(list(set(clean_models)))
        
        # 净化 mapping
        final_mapping = clean_channel_mapping(new_mapping, is_per_call)

        if apply_changes:
            models_joined = ",".join(clean_models)
            mapping_json = json.dumps(final_mapping, ensure_ascii=False).replace("'", "''")
            update_sql = f"update channels set models = '{models_joined}', model_mapping = '{mapping_json}' where id = {ch_id};"
            run_psql(update_sql)
            updated_count += 1

    print(f"统计汇总: 渠道总数 {len(channels)}, 成功拉取对齐 {pulled_count} 个")
    if apply_changes:
        rebuild_sql = """
        BEGIN;
        DELETE FROM abilities;
        INSERT INTO abilities (\"group\", model, channel_id, enabled, priority, weight, tag)
        SELECT 
            trim(g) as \"group\",
            trim(m) as model,
            c.id as channel_id,
            (c.status = 1) as enabled,
            coalesce(c.priority, 0) as priority,
            coalesce(c.weight, 0) as weight,
            c.tag
        FROM channels c
        CROSS JOIN LATERAL unnest(string_to_array(c.\"group\", ',')) as g
        CROSS JOIN LATERAL unnest(string_to_array(c.models, ',')) as m
        WHERE c.status = 1 AND trim(g) != '' AND trim(m) != ''
        ON CONFLICT (\"group\", model, channel_id) DO UPDATE 
        SET enabled = EXCLUDED.enabled, priority = EXCLUDED.priority, weight = EXCLUDED.weight, tag = EXCLUDED.tag;
        COMMIT;
        """
        run_psql(rebuild_sql)
        subprocess.run(["docker", "exec", "-i", "2cf60b59f863_redis", "redis-cli", "-a", "123456", "flushdb"], stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        print(f">>> 成功优化更新 {updated_count} 个渠道的精确模型映射，已重建能力表并刷新 Redis！")

if __name__ == '__main__':
    main()
