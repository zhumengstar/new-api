import asyncio
import subprocess
import imaplib
import email
import re
import time
import sys
from playwright.async_api import async_playwright

sys.stdout.reconfigure(line_buffering=True)

BASE_URL = "https://91tokenai.top"
USERNAME = "u1378484330"
PASSWORD = "1378484330@qq.com"
EMAIL = "1378484330@qq.com"
IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"
SERVER_CDP = "http://127.0.0.1:19222"

def get_email_code(since_ts, timeout=45):
    print(f"⏳ [QQ IMAP] 正在监听新验证码 (发信时间: {int(since_ts)})...")
    start = time.time()
    while time.time() - start < timeout:
        time.sleep(3)
        try:
            mail = imaplib.IMAP4_SSL(IMAP_SERVER)
            mail.login(IMAP_USER, IMAP_PASS)
            mail.select("INBOX")
            status, messages = mail.search(None, "UNSEEN")
            if not messages[0]:
                status, messages = mail.search(None, "ALL")
            mail_ids = messages[0].split()
            for m_id in reversed(mail_ids[-5:]):
                status, data = mail.fetch(m_id, "(RFC822)")
                for part in data:
                    if isinstance(part, tuple):
                        msg = email.message_from_bytes(part[1])
                        # 检查邮件日期
                        body = ""
                        if msg.is_multipart():
                            for p in msg.walk():
                                if p.get_content_type() in ["text/plain", "text/html"]:
                                    body += str(p.get_payload(decode=True))
                        else:
                            body = str(msg.get_payload(decode=True))
                        match = re.search(r'\b(\d{6})\b', body)
                        if match:
                            code = match.group(1)
                            print(f"🎉 [QQ IMAP] 成功捕获到 6 位验证码: {code}")
                            mail.logout()
                            return code
            mail.logout()
        except Exception as e:
            pass
    return None

def update_147_db(base_url, key):
    sql = f"""
    UPDATE upstream_sources 
    SET 
        upstream_access_token = '{key}',
        upstream_balance = 0.0,
        upstream_platform = 'newapi',
        upstream_groups = '["default"]',
        upstream_updated_at = extract(epoch from now())::bigint
    WHERE base_url = '{base_url}';
    """
    cmd = f'ssh -p 222 -o ControlMaster=no root@147.124.216.251 "docker exec 493790aa913b_postgres psql -U newapi -d new-api -c \\"{sql}\\""'
    subprocess.run(cmd, shell=True, check=True)
    print(f"✅ 147 Database Successfully UPDATED for {base_url}!")

async def run():
    async with async_playwright() as p:
        browser = await p.chromium.connect_over_cdp(SERVER_CDP)
        page = await browser.contexts[0].new_page()
        
        # 注入剪贴板拦截
        await page.add_init_script("""
            window.__copiedKey = '';
            navigator.clipboard.writeText = async (text) => {
                window.__copiedKey = text;
                return Promise.resolve();
            };
        """)
        
        print("1. 访问 91token 注册页...")
        await page.goto(f"{BASE_URL}/sign-up", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        # 使用 Native React Setter 注入各字段，保证触发 React 内部 state
        print("2. 注入表单值并触发 React 状态更新...")
        await page.evaluate("""({username, password, email}) => {
            function setReactValue(selector, value) {
                const el = document.querySelector(selector);
                if (!el) return false;
                const proto = Object.getPrototypeOf(el);
                const set = Object.getOwnPropertyDescriptor(proto, 'value')?.set || Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')?.set;
                if (set) {
                    set.call(el, value);
                } else {
                    el.value = value;
                }
                el.dispatchEvent(new Event('input', { bubbles: true }));
                el.dispatchEvent(new Event('change', { bubbles: true }));
                el.dispatchEvent(new Event('blur', { bubbles: true }));
                return true;
            }
            setReactValue('input[name="username"]', username);
            setReactValue('input[name="password"]', password);
            setReactValue('input[name="confirmPassword"]', password);
            setReactValue('input[name="email"]', email);
            
            // 勾选所有 checkbox
            document.querySelectorAll('input[type="checkbox"]').forEach(cb => {
                cb.checked = true;
                cb.dispatchEvent(new Event('change', { bubbles: true }));
            });
        }""", {"username": USERNAME, "password": PASSWORD, "email": EMAIL})
        
        await asyncio.sleep(1)
        
        # 3. 检查并等待第 1 个 Turnstile
        print("3. 等待 Turnstile 自动完成...")
        for _ in range(15):
            t = await page.evaluate("() => document.querySelector('[name=\"cf-turnstile-response\"]')?.value || ''")
            if t:
                print("✅ Turnstile 已经通过!")
                break
            await asyncio.sleep(1)
            
        # 4. 检查 Send code 按钮状态
        send_btn = await page.query_selector('button:has-text("Send code"), button:has-text("获取验证码"), button:has-text("Send")')
        if send_btn:
            is_dis = await send_btn.is_disabled()
            print(f"Send button is_disabled: {is_dis}")
            if is_dis:
                # 尝试通过 DOM 强制移除 disabled 属性
                print("Force enabling send button via DOM...")
                await page.evaluate("btn => { btn.removeAttribute('disabled'); btn.removeAttribute('data-disabled'); }", send_btn)
                
            print("点击发送验证码...")
            await send_btn.click(force=True)
            start_ts = time.time()
            
            # 5. 抓取 QQ 邮箱验证码
            code = get_email_code(start_ts)
            if code:
                # 填入验证码
                print(f"填入验证码: {code}")
                await page.evaluate("""code => {
                    const el = document.querySelector('input[placeholder*="Verification" i], input[placeholder*="验证码"]');
                    if (el) {
                        const proto = Object.getPrototypeOf(el);
                        const set = Object.getOwnPropertyDescriptor(proto, 'value')?.set || Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')?.set;
                        if (set) set.call(el, code);
                        else el.value = code;
                        el.dispatchEvent(new Event('input', { bubbles: true }));
                        el.dispatchEvent(new Event('change', { bubbles: true }));
                    }
                }""", code)
                
                await asyncio.sleep(1)
                
                # 6. 点击注册按钮
                reg_btn = await page.query_selector('button:has-text("Sign up"), button:has-text("创建账户"), button:has-text("注册")')
                if reg_btn:
                    print("点击注册按钮...")
                    await reg_btn.click(force=True)
                    await asyncio.sleep(4)
                    
        # 7. 跳转 /keys 并登录
        print("7. 访问 /keys 准备创建与提取 API 密钥...")
        await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
        await asyncio.sleep(2)
        
        if "sign-in" in page.url or "login" in page.url:
            print("需登录，执行登录流程...")
            await page.evaluate("""({username, password}) => {
                const setVal = (sel, val) => {
                    const el = document.querySelector(sel);
                    if (!el) return;
                    const set = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')?.set;
                    if (set) set.call(el, val);
                    else el.value = val;
                    el.dispatchEvent(new Event('input', { bubbles: true }));
                    el.dispatchEvent(new Event('change', { bubbles: true }));
                };
                setVal('input[name="username"], input[placeholder*="username" i]', username);
                setVal('input[name="password"], input[placeholder*="password" i]', password);
            }""", {"username": USERNAME, "password": PASSWORD})
            
            await asyncio.sleep(2)
            # 点击登录
            for b in await page.query_selector_all("button"):
                txt = (await b.inner_text()).strip()
                if txt in ["登录", "Sign in", "Log in", "Sign In"] and "Passkey" not in txt:
                    await b.click(force=True)
                    break
            await asyncio.sleep(4)
            await page.goto(f"{BASE_URL}/keys", wait_until="domcontentloaded")
            await asyncio.sleep(2)
            
        print("当前页面 URL:", page.url)
        # 8. 创建 Key
        create_btn = await page.query_selector('button:has-text("创建 API 密钥"), button:has-text("Create API Key"), button:has-text("新建"), button:has-text("Create")')
        if create_btn:
            print("点击创建密钥按钮...")
            await create_btn.click()
            await asyncio.sleep(1.5)
            name_inp = await page.query_selector('input[name="name"], input[placeholder*="name" i], input[placeholder*="名称"]')
            if name_inp:
                await name_inp.fill("GPM-Exclusive-Key")
            save_btn = await page.query_selector('button:has-text("保存更改"), button:has-text("Save changes"), button:has-text("Save"), button:has-text("确定")')
            if save_btn:
                await save_btn.click()
                await asyncio.sleep(3)
                
        # 9. 复制 Key
        rows = await page.query_selector_all("tr")
        key = None
        if len(rows) > 1:
            for b in await rows[1].query_selector_all("button, svg, i"):
                try:
                    await b.click()
                    await asyncio.sleep(0.3)
                    c = await page.evaluate("() => window.__copiedKey")
                    if c and c.startswith("sk-") and len(c) > 25:
                        key = c
                        break
                except:
                    pass
                    
        print(f"🎉🎉 [91token] 最终提取到 Key: {key}")
        if key:
            update_147_db(BASE_URL, key)
            
        await page.close()

if __name__ == "__main__":
    asyncio.run(run())
EOF
