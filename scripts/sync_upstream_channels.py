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
        "gemini-3.8-flash", "gemini-3.5-flash", "gemini-4-argon",
        "gpt-4o", "gpt-4o-mini", "o1", "o1-mini", "o1-preview", "o3-mini", "deepseek-chat", "deepseek-reasoner"
    ]
    models.update(extras)
    # 彻底排除任何包含 'a/' 前缀的键
    return sorted(list([m for m in models if not m.startswith('a/')]))

def canonicalize_models(models):
    """
    对外模型净化与去重规则:
    1. 移除 -YYYYMMDD 日期后缀，对外只保留无日期标准名 (如 claude-3-5-sonnet)
    2. 严格保留 gemini-3.1-flash-lite 与 gemini-3.1-flash-lite-preview 双版本
    3. 严禁对外出现 a/ 等私有前缀
    """
    date_pattern = re.compile(r'-\d{8}$')
    
    clean_set = set()
    for m in models:
        m_clean = m.strip()
        if m_clean.startswith('a/'):
            m_clean = m_clean[2:]
        m_no_date = date_pattern.sub('', m_clean)
        clean_set.add(m_no_date)
        
    final_set = set()
    for m in clean_set:
        if m == 'gemini-3.1-flash-lite':
            # 双向保留，确保旧客户端和标准客户端均可调用
            final_set.add('gemini-3.1-flash-lite')
            final_set.add('gemini-3.1-flash-lite-preview')
            continue
        if m.endswith('-preview'):
            final_set.add(m)
        else:
            preview_variant = m + '-preview'
            if preview_variant in clean_set and m not in ('gemini-3.1-flash-lite',):
                continue
            final_set.add(m)
            
    return sorted(list(final_set))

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
    
    versions = []
    for i, t in enumerate(tokens):
        if re.match(r'^\d+$', t):
            if i + 1 < len(tokens) and re.match(r'^\d+$', tokens[i+1]) and len(tokens[i+1]) <= 2:
                versions.append(f'{t}.{tokens[i+1]}')
            else:
                versions.append(t)
    version = versions[0] if versions else ''
    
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
        
    if req_feat['version'] and up_feat['version']:
        v1 = req_feat['version'].split('.')[0]
        v2 = up_feat['version'].split('.')[0]
        if v1 != v2:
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
        
        # 核心业务规则：判断当前渠道是否属于按次分组
        group_list = [g.strip() for g in ch_group.split(',') if g.strip()]
        is_per_call = any('按次' in g for g in group_list)
        
        up_models = fetch_upstream_models(base_url, key, ch_type)
        if not up_models:
            # 如果上游不支持 /v1/models 拉取，但本地已有 models 列表，仍需执行清洗（如非按次渠道移除 -c）
            cur_list = [m.strip() for m in cur_models_str.split(',') if m.strip()]
            if not is_per_call and any(m.endswith('-c') for m in cur_list):
                cleaned_cur = [m for m in cur_list if not m.endswith('-c')]
                if apply_changes:
                    models_joined = ",".join(cleaned_cur)
                    update_sql = f"update channels set models = '{models_joined}' where id = {ch_id};"
                    run_psql(update_sql)
                    updated_count += 1
            continue
            
        pulled_count += 1
        
        # 特殊保护：对于明确是 opus4.6 分组的 mysandbox 渠道，上游实测没有部署 Sonnet 算力，强行排除 sonnet
        is_opus_only_channel = ('opus4.6' in name.lower() or 'opus4.6' in ch_group.lower()) and 'mysandbox.vip' in base_url.lower()
        if is_opus_only_channel:
            up_models = [u for u in up_models if 'sonnet' not in u.lower()]
            
        up_feats = [tokenize_model(u) for u in up_models]
        raw_matched_models = []
        new_mapping = {}
        
        if cur_mapping_str and cur_mapping_str.strip() not in ('{}', ''):
            try:
                new_mapping = json.loads(cur_mapping_str)
            except Exception:
                new_mapping = {}
                
        for sf in std_feats:
            if is_opus_only_channel and 'sonnet' in sf['name'].lower():
                continue
            # 若渠道不属于按次分组，跳过以 -c 结尾的按次模型候选
            if not is_per_call and sf['name'].endswith('-c'):
                continue
                
            best_score = 0.0
            best_up = None
            for uf in up_feats:
                if sf['clean'] == uf['clean']:
                    best_score = 1.0
                    best_up = uf['name']
                    break
                score = compute_similarity(sf, uf)
                if score > best_score and score >= 0.85:
                    best_score = score
                    best_up = uf['name']
            
            if best_up:
                raw_matched_models.append(sf['name'])
                if sf['name'] != best_up:
                    new_mapping[sf['name']] = best_up
                    
        # 核心净化: 剔除日期、剔除 a/ 前缀、preview/base优选
        clean_models = canonicalize_models(raw_matched_models)
        
        # 严格过滤：若分组不含'按次'，坚决剔除任何 -c 模型
        if not is_per_call:
            clean_models = [m for m in clean_models if not m.endswith('-c')]
        
        # 确保 clean_models 里的每一个项在上游都有对应映射
        for cm in clean_models:
            if cm not in new_mapping:
                cm_feat = tokenize_model(cm)
                for uf in up_feats:
                    if cm_feat['clean'] == uf['clean']:
                        if cm != uf['name']:
                            new_mapping[cm] = uf['name']
                        break
                    score = compute_similarity(cm_feat, uf)
                    if score >= 0.85:
                        new_mapping[cm] = uf['name']
                        break
                        
        # 映射死循环与非法键净化
        clean_mapping = {}
        for k, v in new_mapping.items():
            k_clean = k.strip()
            v_clean = v.strip()
            # 严格过滤: 空、自身映射、以及以 a/ 开头的非法别名
            if not k_clean or not v_clean or k_clean == v_clean or k_clean.startswith('a/'):
                continue
            # 非按次渠道不保留 -c 键
            if not is_per_call and k_clean.endswith('-c'):
                continue
            clean_mapping[k_clean] = v_clean
            
        # 过滤直接循环 (A -> B 且 B -> A)
        for k in list(clean_mapping.keys()):
            v = clean_mapping.get(k)
            if v in clean_mapping and clean_mapping[v] == k:
                del clean_mapping[k]

        if apply_changes:
            models_joined = ",".join(clean_models)
            mapping_json = json.dumps(clean_mapping, ensure_ascii=False).replace("'", "''")
            update_sql = f"update channels set models = '{models_joined}', model_mapping = '{mapping_json}' where id = {ch_id};"
            run_psql(update_sql)
            updated_count += 1

    print(f"统计汇总: 渠道总数 {len(channels)}, 成功拉取对齐 {pulled_count} 个")
    if apply_changes:
        # 重建 abilities 并清空 redis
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
        print(f">>> 成功更新 {updated_count} 个渠道的标准模型与请求映射，已重建能力表并刷新 Redis！")

if __name__ == '__main__':
    main()
