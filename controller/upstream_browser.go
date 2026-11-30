package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gorilla/websocket"
)

const (
	simulatedBrowserDebugPort = 19222
)

var (
	simulatedBrowserMu      sync.Mutex
	simulatedBrowserCmd     *exec.Cmd
	simulatedBrowserCallSeq int64
	cachedBrowserDebugAddr  string
	cachedBrowserAddrMu     sync.RWMutex
)

func browserCDPDo(client *http.Client, req *http.Request) (*http.Response, error) {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	// Chrome 111+ Host Header Security Guard: 容器间以 headless-chrome 域名访问时，
	// 若 Host 头非 IP 或 localhost，Chrome 会返回 HTTP 500 (Host header is specified and is not an IP address or localhost)。
	// 此处显式将 Host 设为 127.0.0.1 或 localhost:端口，彻底规避该拦截。
	if req.URL != nil && req.URL.Port() != "" {
		req.Host = "127.0.0.1:" + req.URL.Port()
	} else {
		req.Host = "127.0.0.1:9222"
	}
	return client.Do(req)
}

func browserCDPGet(client *http.Client, targetURL string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	return browserCDPDo(client, req)
}

func resolveAddrToIP(rawAddr string) string {
	u, err := url.Parse(rawAddr)
	if err != nil || u.Host == "" {
		return rawAddr
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		host = u.Host
		port = ""
	}
	if net.ParseIP(host) != nil {
		return rawAddr
	}
	if ips, err := net.LookupIP(host); err == nil && len(ips) > 0 {
		if port != "" {
			u.Host = net.JoinHostPort(ips[0].String(), port)
		} else {
			u.Host = ips[0].String()
		}
		return u.String()
	}
	return rawAddr
}

func getSimulatedBrowserDebugAddr() string {
	cachedBrowserAddrMu.RLock()
	if cachedBrowserDebugAddr != "" {
		addr := cachedBrowserDebugAddr
		cachedBrowserAddrMu.RUnlock()
		return addr
	}
	cachedBrowserAddrMu.RUnlock()

	cachedBrowserAddrMu.Lock()
	defer cachedBrowserAddrMu.Unlock()
	if cachedBrowserDebugAddr != "" {
		return cachedBrowserDebugAddr
	}

	if custom := strings.TrimRight(strings.TrimSpace(os.Getenv("SIMULATED_BROWSER_ADDR")), "/"); custom != "" {
		cachedBrowserDebugAddr = resolveAddrToIP(custom)
		return cachedBrowserDebugAddr
	}

	// 候选 Chrome 调试地址（首选宿主机 Docker 网桥 172.18.0.1:9222 真实 Chrome 实例，其次容器直连与本机）
	candidates := []string{
		"http://172.18.0.1:9222",
		"http://headless-chrome:9222",
		"http://172.18.0.5:9222",
		"http://172.18.0.1:19222",
		"http://127.0.0.1:9222",
		"http://127.0.0.1:19222",
		"http://172.17.0.1:19222",
		"http://host.docker.internal:19222",
	}
	client := &http.Client{Timeout: 3 * time.Second}
	for _, rawAddr := range candidates {
		addr := resolveAddrToIP(rawAddr)
		if resp, err := browserCDPGet(client, addr+"/json/version"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				common.SysLog(fmt.Sprintf("[SimulatedBrowser] Connected to active Chromium headless endpoint: %s (resolved from %s)", addr, rawAddr))
				cachedBrowserDebugAddr = addr
				return addr
			}
		}
	}
	cachedBrowserDebugAddr = resolveAddrToIP("http://headless-chrome:9222")
	return cachedBrowserDebugAddr
}

type simulatedBrowserGroupItem struct {
	GroupName   string  `json:"group_name"`
	GroupID     int     `json:"group_id"`
	Description string  `json:"description"`
	Ratio       float64 `json:"ratio"`
	Accessible  bool    `json:"accessible"`
}

type simulatedBrowserTokenItem struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Key     string `json:"key"`
	Group   string `json:"group"`
	GroupID int    `json:"group_id"`
	Created bool   `json:"created"`
}

type simulatedBrowserProbeResult struct {
	Success           bool                        `json:"success"`
	Platform          string                      `json:"platform"`
	UserID            string                      `json:"user_id"`
	AccessToken       string                      `json:"access_token"`
	SystemAccessToken string                      `json:"system_access_token"`
	SessionCookie     string                      `json:"session_cookie"`
	Balance           *float64                    `json:"balance"`
	UsedQuota         *float64                    `json:"used_quota"`
	Groups            []simulatedBrowserGroupItem `json:"groups"`
	Tokens            []simulatedBrowserTokenItem `json:"tokens"`
	PricingPayload    string                      `json:"pricing_payload,omitempty"`
	SelfPayload       string                      `json:"self_payload,omitempty"`
	AuthSessionLimit  bool                        `json:"auth_session_limit"`
	Message           string                      `json:"message"`
}

func findChromiumExecutable() string {
	candidates := []string{
		os.Getenv("CHROMIUM_BIN"),
		"/usr/bin/chromium-browser",
		"/usr/bin/chromium",
		"/usr/bin/google-chrome-stable",
		"/usr/bin/google-chrome",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	}
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
		if path, err := exec.LookPath(c); err == nil && path != "" {
			return path
		}
	}
	return ""
}

func ensureSimulatedBrowserRunning() error {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	debugAddr := getSimulatedBrowserDebugAddr()
	if resp, err := browserCDPGet(client, debugAddr+"/json/version"); err == nil {
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return nil
		}
	}

	simulatedBrowserMu.Lock()
	defer simulatedBrowserMu.Unlock()

	debugAddr = getSimulatedBrowserDebugAddr()
	if resp, err := browserCDPGet(client, debugAddr+"/json/version"); err == nil {
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return nil
		}
	}

	bin := findChromiumExecutable()
	if bin == "" {
		// 若本机无本地可执行二进制，再次对候选服务地址探活
		for _, addr := range []string{"http://172.18.0.1:9222", "http://headless-chrome:9222", "http://172.18.0.5:9222", "http://172.18.0.1:19222", "http://127.0.0.1:9222", "http://127.0.0.1:19222"} {
			if resp, err := browserCDPGet(client, addr+"/json/version"); err == nil {
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					cachedBrowserAddrMu.Lock()
					cachedBrowserDebugAddr = addr
					cachedBrowserAddrMu.Unlock()
					return nil
				}
			}
		}
		return fmt.Errorf("未找到可用的内置 Chromium 浏览器服务")
	}

	profileDir := "/data/upstream-browser-profile"
	if err := os.MkdirAll(profileDir, 0755); err != nil {
		profileDir = "/tmp/upstream-browser-profile"
		_ = os.MkdirAll(profileDir, 0755)
	}
	// Clean stale singleton locks if previous container died
	_ = os.Remove(profileDir + "/SingletonLock")
	_ = os.Remove(profileDir + "/SingletonCookie")
	_ = os.Remove(profileDir + "/SingletonSocket")

	commonArgs := []string{
		"--no-sandbox",
		"--disable-setuid-sandbox",
		"--disable-dev-shm-usage",
		"--disable-blink-features=AutomationControlled",
		"--ignore-certificate-errors",
		"--window-size=1440,900",
		"--user-agent=" + upstreamBrowserUA,
		"--user-data-dir=" + profileDir,
		fmt.Sprintf("--remote-debugging-port=%d", simulatedBrowserDebugPort),
		"--remote-allow-origins=*",
		"about:blank",
	}

	var cmd *exec.Cmd
	if xvfbPath, err := exec.LookPath("xvfb-run"); err == nil && xvfbPath != "" {
		xvfbArgs := append([]string{"-a", "--server-args=-screen 0 1440x900x24", bin}, commonArgs...)
		cmd = exec.Command(xvfbPath, xvfbArgs...)
	} else {
		headlessArgs := append([]string{"--headless=new", "--disable-gpu"}, commonArgs...)
		cmd = exec.Command(bin, headlessArgs...)
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动内置模拟浏览器失败: %w", err)
	}
	simulatedBrowserCmd = cmd
	go func(c *exec.Cmd) {
		_ = c.Wait()
	}(cmd)

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		if resp, err := client.Get(debugAddr + "/json/version"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				common.SysLog(fmt.Sprintf("[SimulatedBrowser] Chromium headless started on %s using %s", debugAddr, bin))
				return nil
			}
		}
	}
	return fmt.Errorf("内置模拟浏览器启动超时")
}

type cdpTargetInfo struct {
	ID                   string `json:"id"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

type cdpSession struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (s *cdpSession) call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	id := atomic.AddInt64(&simulatedBrowserCallSeq, 1)
	req := map[string]any{
		"id":     id,
		"method": method,
	}
	if params != nil {
		req["params"] = params
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if deadline, ok := ctx.Deadline(); ok {
		_ = s.conn.SetReadDeadline(deadline)
		_ = s.conn.SetWriteDeadline(deadline)
	} else {
		_ = s.conn.SetReadDeadline(time.Now().Add(20 * time.Second))
		_ = s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	}

	if err := s.conn.WriteJSON(req); err != nil {
		return nil, err
	}

	for {
		_, msgBytes, err := s.conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		var resp struct {
			ID     int64           `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(msgBytes, &resp) != nil {
			continue
		}
		if resp.ID == id {
			if resp.Error != nil {
				return nil, fmt.Errorf("CDP %s error: %s", method, resp.Error.Message)
			}
			return resp.Result, nil
		}
	}
}

func openSimulatedBrowserTab(ctx context.Context) (*cdpSession, string, error) {
	if err := ensureSimulatedBrowserRunning(); err != nil {
		return nil, "", err
	}
	debugAddr := getSimulatedBrowserDebugAddr()
	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(ctx, "PUT", debugAddr+"/json/new?about:blank", nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := browserCDPDo(client, req)
	if err != nil {
		// Fallback to GET for older Chromium builds
		reqGet, _ := http.NewRequestWithContext(ctx, "GET", debugAddr+"/json/new?about:blank", nil)
		resp, err = browserCDPDo(client, reqGet)
		if err != nil {
			return nil, "", err
		}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var target cdpTargetInfo
	if err := json.Unmarshal(body, &target); err != nil || target.WebSocketDebuggerURL == "" {
		return nil, "", fmt.Errorf("创建模拟浏览器标签页失败: %s", string(body))
	}

	wsURL := target.WebSocketDebuggerURL
	// 无论 target 返回的是 127.0.0.1 还是 localhost 还是域名，
	// 统一将 wsURL 的 Host 重写为 debugAddr 解析出的真实 IP Host（规避 Chrome 111+ Host Header 检查拦截）
	if parsedDebug, err := url.Parse(debugAddr); err == nil && parsedDebug.Host != "" {
		if parsedWS, err := url.Parse(wsURL); err == nil {
			targetHost := parsedDebug.Host
			if hostOnly, port, err := net.SplitHostPort(targetHost); err == nil {
				if ips, err := net.LookupIP(hostOnly); err == nil && len(ips) > 0 {
					targetHost = net.JoinHostPort(ips[0].String(), port)
				}
			}
			parsedWS.Host = targetHost
			wsURL = parsedWS.String()
		}
	}

	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	wsHeader := http.Header{}
	wsHeader.Set("Host", "127.0.0.1:9222")
	conn, _, err := dialer.DialContext(ctx, wsURL, wsHeader)
	if err != nil {
		closeSimulatedBrowserTab(target.ID)
		return nil, "", err
	}
	return &cdpSession{conn: conn}, target.ID, nil
}

func closeSimulatedBrowserTab(tabID string) {
	if tabID == "" {
		return
	}
	debugAddr := getSimulatedBrowserDebugAddr()
	client := &http.Client{Timeout: 2 * time.Second}
	if resp, err := browserCDPGet(client, debugAddr+"/json/close/"+tabID); err == nil {
		resp.Body.Close()
	}
}

// probeUpstreamViaSimulatedBrowser 使用内置真实 Chromium 浏览器自动化访问上游站点，绕过 Cloudflare / Turnstile 并执行登录、拉取余额、拉取全部分组倍率及自动创建分组 API Key
func probeUpstreamViaSimulatedBrowser(
	targetConsoleURL string,
	username string,
	password string,
	userID string,
	accessToken string,
	autoCreateKeys bool,
) (*simulatedBrowserProbeResult, error) {
	targetConsoleURL = strings.TrimRight(strings.TrimSpace(targetConsoleURL), "/")
	if targetConsoleURL == "" {
		return nil, fmt.Errorf("empty targetConsoleURL")
	}

	common.SysLog(fmt.Sprintf("[SimulatedBrowser] start probing %s user=%s hasPass=%v", targetConsoleURL, username, password != ""))

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	sess, tabID, err := openSimulatedBrowserTab(ctx)
	if err != nil {
		common.SysLog(fmt.Sprintf("[SimulatedBrowser] openTab failed: %v", err))
		return nil, err
	}
	defer func() {
		_ = sess.conn.Close()
		closeSimulatedBrowserTab(tabID)
	}()

	_, _ = sess.call(ctx, "Page.enable", nil)
	_, _ = sess.call(ctx, "Network.enable", nil)
	_, _ = sess.call(ctx, "Runtime.enable", nil)

	// 注入反自动化检测脚本、Closed Shadow DOM 透视 Hook 与 Turnstile Token 自动捕获 Hook
	stealthJS := `
		Object.defineProperty(navigator, 'webdriver', { get: () => undefined });
		window.chrome = { runtime: {} };
		Object.defineProperty(navigator, 'languages', { get: () => ['zh-CN', 'zh', 'en-US', 'en'] });
		Object.defineProperty(navigator, 'plugins', { get: () => [1, 2, 3, 4, 5] });
		window.__capturedTurnstileToken = '';
		window.__turnstileContainer = null;
		try {
			const origAttachShadow = Element.prototype.attachShadow;
			Element.prototype.attachShadow = function(init) {
				const root = origAttachShadow.call(this, init);
				try { this.__shadowRoot = root; } catch (e) {}
				return root;
			};
		} catch (e) {}
		try {
			const wrapTurnstile = (val) => {
				if (val && typeof val.render === 'function' && !val.__hooked) {
					const origRender = val.render.bind(val);
					val.render = function(container, params) {
						try {
							window.__turnstileContainer = (typeof container === 'string') ? document.querySelector(container) : container;
						} catch (e) {}
						if (params && typeof params === 'object') {
							const origCb = params.callback;
							params.callback = function(token) {
								if (token) window.__capturedTurnstileToken = String(token);
								if (typeof origCb === 'function') return origCb.apply(this, arguments);
							};
						}
						return origRender(container, params);
					};
					val.__hooked = true;
				}
				return val;
			};
			let _tsObj = window.turnstile ? wrapTurnstile(window.turnstile) : undefined;
			Object.defineProperty(window, 'turnstile', {
				configurable: true,
				enumerable: true,
				get() { return _tsObj; },
				set(val) { _tsObj = wrapTurnstile(val); }
			});
		} catch (e) {}
	`
	_, _ = sess.call(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{
		"source": stealthJS,
	})

	// 若已有非 sk- 的 Cookie 或 Session 值，预先注入到浏览器域下
	if accessToken != "" && !strings.HasPrefix(accessToken, "sk-") && !strings.HasPrefix(accessToken, "enc:v1:") {
		if uParsed, err := url.Parse(targetConsoleURL); err == nil && uParsed.Hostname() != "" {
			for _, cookieName := range []string{"session", "new_api_session", "token"} {
				_, _ = sess.call(ctx, "Network.setCookie", map[string]any{
					"name":   cookieName,
					"value":  accessToken,
					"domain": uParsed.Hostname(),
					"path":   "/",
				})
			}
		}
	}

	// 1. 导航至上游登录页/控制台首页，等待 Cloudflare 质询完成
	loginPageURL := targetConsoleURL + "/login"
	_, err = sess.call(ctx, "Page.navigate", map[string]any{
		"url": loginPageURL,
	})
	if err != nil {
		return nil, err
	}

	// 等待页面加载、服务条款自动确认、Cloudflare 5秒盾完成以及 Turnstile 组件渲染/自动点击通过
	for step := 0; step < 18; step++ {
		time.Sleep(500 * time.Millisecond)
		probeStateJS := `
			(() => {
				const title = (document.title || '').toLowerCase();
				const bodyText = (document.body ? document.body.innerText : '').toLowerCase();
				const isCF = title.includes('just a moment') || title.includes('请稍候') || bodyText.includes('checking your browser') || bodyText.includes('确认您是真人');
				// 若弹出服务条款同意框或复选框，自动勾选并点击同意
				try {
					const agreeCb = document.querySelector('input#login-agreement-consent, input[type="checkbox"][id*="agreement"]');
					if (agreeCb && !agreeCb.checked) {
						agreeCb.click();
					}
					const modalPrimaryBtn = document.querySelector('.fixed.inset-0 button.bg-primary-600');
					if (modalPrimaryBtn) {
						modalPrimaryBtn.click();
					}
					const btns = Array.from(document.querySelectorAll('button'));
					for (const b of btns) {
						const txt = (b.innerText || '').trim();
						if (txt === '同意并继续' || txt === '同意' || txt === '我已阅读并同意' || txt === '同意条款' || txt === '接受' || txt === 'Accept' || txt === 'I Agree' || (txt.includes('同意') && !txt.includes('不同意'))) {
							b.click();
						}
					}
				} catch (e) {}
				let tsToken = window.__capturedTurnstileToken || '';
				if (!tsToken) {
					const inp = document.querySelector('input[name="cf-turnstile-response"]');
					if (inp && inp.value) tsToken = inp.value;
				}
				let boxX = 0, boxY = 0, hasTurnstileWidget = false;
				let tsEl = window.__turnstileContainer
					|| document.querySelector('iframe[src*="challenges.cloudflare.com"]')
					|| document.querySelector('.turnstile-container, .turnstile-wrapper, .cf-turnstile, [data-sitekey]');
				if (tsEl) {
					hasTurnstileWidget = true;
					let targetRectEl = tsEl;
					if (tsEl.__shadowRoot) {
						const sIfr = tsEl.__shadowRoot.querySelector('iframe');
						if (sIfr) targetRectEl = sIfr;
					}
					const r = targetRectEl.getBoundingClientRect();
					if (r.width > 0 && r.height > 0) {
						boxX = Math.round(r.left + 28);
						boxY = Math.round(r.top + r.height / 2);
					}
				} else if (document.querySelector('script[src*="challenges.cloudflare.com/turnstile"]')) {
					hasTurnstileWidget = true;
				}
				const hasCachedAuth = !!(localStorage.getItem('auth_token') || localStorage.getItem('refresh_token') || localStorage.getItem('access_token') || localStorage.getItem('new_api_has_session'));
				return {
					ready: !isCF && document.readyState === 'complete',
					has_turnstile: hasTurnstileWidget,
					has_cached_auth: hasCachedAuth,
					ts_token: tsToken,
					box_x: boxX,
					box_y: boxY
				};
			})()
		`
		rawState, evalErr := sess.call(ctx, "Runtime.evaluate", map[string]any{
			"expression":    probeStateJS,
			"returnByValue": true,
		})
		if evalErr != nil {
			continue
		}
		var stateWrap struct {
			Result struct {
				Value struct {
					Ready         bool    `json:"ready"`
					HasTurnstile  bool    `json:"has_turnstile"`
					HasCachedAuth bool    `json:"has_cached_auth"`
					TsToken       string  `json:"ts_token"`
					BoxX          float64 `json:"box_x"`
					BoxY          float64 `json:"box_y"`
				} `json:"value"`
			} `json:"result"`
		}
		if json.Unmarshal(rawState, &stateWrap) == nil {
			st := stateWrap.Result.Value
			if st.Ready {
				if st.TsToken != "" {
					break
				}
				if st.HasCachedAuth && step >= 2 {
					break
				}
				if !st.HasTurnstile && step >= 2 {
					break
				}
				// 若检测到 Turnstile 容器/iframe 且尚未生成 token，模拟真人鼠标点击复选框
				if st.BoxX > 0 && st.BoxY > 0 && (step == 5 || step == 10 || step == 15 || step == 20) {
					_, _ = sess.call(ctx, "Input.dispatchMouseEvent", map[string]any{
						"type": "mouseMoved",
						"x":    st.BoxX,
						"y":    st.BoxY,
					})
					time.Sleep(60 * time.Millisecond)
					_, _ = sess.call(ctx, "Input.dispatchMouseEvent", map[string]any{
						"type":       "mousePressed",
						"x":          st.BoxX,
						"y":          st.BoxY,
						"button":     "left",
						"clickCount": 1,
					})
					time.Sleep(50 * time.Millisecond)
					_, _ = sess.call(ctx, "Input.dispatchMouseEvent", map[string]any{
						"type":       "mouseReleased",
						"x":          st.BoxX,
						"y":          st.BoxY,
						"button":     "left",
						"clickCount": 1,
					})
				}
			}
		}
	}

	// 2. 在浏览器真实上下文中执行自动化登录、会话清理、余额探测、分组拉取与自动创建分组令牌
	payloadBytes, _ := json.Marshal(map[string]any{
		"baseUrl":        targetConsoleURL,
		"username":       username,
		"password":       password,
		"userId":         userID,
		"accessToken":    accessToken,
		"autoCreateKeys": autoCreateKeys,
	})

	automationJS := fmt.Sprintf(`
		(async (cfg) => {
			const result = {
				success: false,
				platform: '',
				user_id: cfg.userId || '',
				access_token: '',
				system_access_token: '',
				session_cookie: '',
				balance: null,
				used_quota: null,
				groups: [],
				tokens: [],
				auth_session_limit: false,
				message: ''
			};

			// 读取浏览器已缓存的 localStorage 凭据
			try {
				const lsUser = JSON.parse(localStorage.getItem('user') || 'null');
				if (lsUser && lsUser.id && !result.user_id) {
					result.user_id = String(lsUser.id);
				}
			} catch (e) {}
			const lsToken = localStorage.getItem('auth_token') || localStorage.getItem('access_token') || localStorage.getItem('token') || '';
			let bearer = lsToken;
			if (!bearer && cfg.accessToken && !cfg.accessToken.startsWith('sk-') && !cfg.accessToken.startsWith('enc:v1:')) {
				bearer = cfg.accessToken;
			}

			const makeHeaders = (tok, uid) => {
				const h = { 'Accept': 'application/json', 'Content-Type': 'application/json', 'X-Requested-With': 'XMLHttpRequest' };
				if (uid) {
					h['New-Api-User'] = String(uid);
					h['New-API-User'] = String(uid);
					h['Veloera-User'] = String(uid);
					h['voapi-user'] = String(uid);
					h['User-id'] = String(uid);
				}
				if (tok) {
					h['Authorization'] = 'Bearer ' + tok;
				}
				return h;
			};

			const safeJson = async (resp) => {
				try { return await resp.json(); } catch (e) { return null; }
			};

			// Step A: 若当前存在 new_api_has_session Cookie，尝试通过 /api/user/auth/refresh 静默续期获取 JWT（无需消耗新 Session 名额！）
			try {
				const refResp = await fetch('/api/user/auth/refresh', {
					method: 'POST',
					credentials: 'include',
					headers: { 'Accept': 'application/json', 'X-Requested-With': 'XMLHttpRequest' }
				});
				if (refResp.ok) {
					const refData = await safeJson(refResp);
					if (refData && refData.success && refData.data) {
						if (refData.data.access_token) {
							bearer = refData.data.access_token;
							result.access_token = bearer;
							try { localStorage.setItem('access_token', bearer); } catch (e) {}
						}
						if (refData.data.user && refData.data.user.id) {
							result.user_id = String(refData.data.user.id);
						}
						if (refData.data.session && refData.data.session.sid) {
							// 顺手清理多余的旧会话，防止 AUTH_SESSION_LIMIT
							for (const revUrl of ['/api/user/sessions/revoke-others', '/api/user/auth/sessions/revoke_others']) {
								await fetch(revUrl, {
									method: 'POST',
									credentials: 'include',
									headers: { ...makeHeaders(bearer, result.user_id), 'X-Auth-Session': refData.data.session.sid }
								}).catch(() => {});
							}
						}
					}
				}
			} catch (e) {}

			// Step A2: 若存在 Sub2API refresh_token，尝试免 Turnstile 静默续期
			try {
				const sub2RefreshTok = localStorage.getItem('refresh_token') || '';
				if (sub2RefreshTok) {
					const sRefResp = await fetch('/api/v1/auth/refresh', {
						method: 'POST',
						credentials: 'include',
						headers: { 'Content-Type': 'application/json', 'Accept': 'application/json' },
						body: JSON.stringify({ refresh_token: sub2RefreshTok })
					});
					if (sRefResp.ok) {
						const sRefData = await safeJson(sRefResp);
						const newSubTok = sRefData?.data?.access_token || sRefData?.access_token || '';
						if (newSubTok) {
							bearer = newSubTok;
							result.access_token = newSubTok;
							try {
								localStorage.setItem('auth_token', newSubTok);
								localStorage.setItem('access_token', newSubTok);
								localStorage.setItem('token', newSubTok);
								if (sRefData?.data?.refresh_token) {
									localStorage.setItem('refresh_token', sRefData.data.refresh_token);
								}
							} catch (e) {}
						}
					}
				}
			} catch (e) {}

			// Step B: 尝试直接用当前浏览器会话 / Bearer 请求 /api/user/self 或 /api/v1/auth/me
			let userGroupRatios = {};
			const tryFetchSelf = async () => {
				try {
					const r = await fetch('/api/user/self', {
						method: 'GET',
						credentials: 'include',
						headers: makeHeaders(bearer, result.user_id)
					});
					const j = await safeJson(r);
					if (r.ok && j && j.success && j.data && typeof j.data.quota === 'number') {
						result.success = true;
						result.platform = 'newapi';
						try { result.self_payload = JSON.stringify(j); } catch (e) {}
						if (j.data.id) result.user_id = String(j.data.id);
						result.balance = Math.round((j.data.quota / 500000) * 10000) / 10000;
						if (typeof j.data.used_quota === 'number') {
							result.used_quota = Math.round((j.data.used_quota / 500000) * 10000) / 10000;
						}
						if (j.data.access_token) {
							result.system_access_token = j.data.access_token;
						}
						if (bearer && !result.access_token) {
							result.access_token = bearer;
						}
						try {
							const parsedSetting = typeof j.data.setting === 'string' ? JSON.parse(j.data.setting || '{}') : (j.data.setting || {});
							if (parsedSetting && parsedSetting.user_group_ratios && typeof parsedSetting.user_group_ratios === 'object') {
								userGroupRatios = parsedSetting.user_group_ratios;
							}
						} catch (e) {}
						return true;
					}
				} catch (e) {}

				try {
					const r2 = await fetch('/api/v1/auth/me', {
						method: 'GET',
						credentials: 'include',
						headers: makeHeaders(bearer, result.user_id)
					});
					const j2 = await safeJson(r2);
					const bal = j2 && (j2.data?.balance ?? j2.data?.user?.balance ?? j2.balance);
					if (r2.ok && typeof bal === 'number') {
						result.success = true;
						result.platform = 'sub2api';
						result.balance = Math.round(bal * 10000) / 10000;
						if (bearer && !result.access_token) {
							result.access_token = bearer;
						}
						return true;
					}
				} catch (e) {}
				return false;
			};

			await tryFetchSelf();

			// Step C: 若尚未登录且提供了账号密码，执行浏览器内登录
			if (!result.success && cfg.username && cfg.password) {
				// C1: 获取页面上的 Turnstile token（优先取 Hook 捕获到的回调 token，其次取隐藏 input）
				let turnstileToken = window.__capturedTurnstileToken || '';
				try {
					if (!turnstileToken) {
						const tsInput = document.querySelector('input[name="cf-turnstile-response"]');
						if (tsInput && tsInput.value) turnstileToken = tsInput.value;
					}
				} catch (e) {}

				try {
					const loginUrl = turnstileToken ? ('/api/user/login?turnstile=' + encodeURIComponent(turnstileToken)) : '/api/user/login';
					const newApiBody = { username: cfg.username, password: cfg.password };
					if (turnstileToken) newApiBody.turnstile = turnstileToken;
					const lr = await fetch(loginUrl, {
						method: 'POST',
						credentials: 'include',
						headers: makeHeaders('', ''),
						body: JSON.stringify(newApiBody)
					});
					const lj = await safeJson(lr);
					if (lr.status === 409 && lj && lj.code === 'AUTH_SESSION_LIMIT') {
						result.auth_session_limit = true;
						result.message = '上游站点活跃会话数已达上限 (AUTH_SESSION_LIMIT)';
					} else if (lr.ok && lj && lj.success && lj.data) {
						result.platform = 'newapi';
						const uObj = lj.data.user || lj.data;
						if (uObj && uObj.id) result.user_id = String(uObj.id);
						if (lj.data.access_token) {
							bearer = lj.data.access_token;
							result.access_token = bearer;
							try { localStorage.setItem('access_token', bearer); } catch (e) {}
						}
						if (typeof uObj?.quota === 'number') {
							result.success = true;
							result.balance = Math.round((uObj.quota / 500000) * 10000) / 10000;
						}
						// 登录成功后立即清理其它旧会话，防止累积触发 AUTH_SESSION_LIMIT！
						const sid = lj.data.session?.sid || '';
						for (const revUrl of ['/api/user/sessions/revoke-others', '/api/user/auth/sessions/revoke_others']) {
							await fetch(revUrl, {
								method: 'POST',
								credentials: 'include',
								headers: sid ? { ...makeHeaders(bearer, result.user_id), 'X-Auth-Session': sid } : makeHeaders(bearer, result.user_id)
							}).catch(() => {});
						}

						await tryFetchSelf();
					}
				} catch (e) {}

				// C2: 尝试 Sub2API 登录（自动携带捕获到的 turnstile_token）
				const trySub2LoginWithToken = async (tsTok) => {
					try {
						const sub2Body = { email: cfg.username, password: cfg.password };
						if (tsTok) {
							sub2Body.turnstile_token = tsTok;
						}
						const sr = await fetch('/api/v1/auth/login', {
							method: 'POST',
							credentials: 'include',
							headers: { 'Content-Type': 'application/json', 'Accept': 'application/json' },
							body: JSON.stringify(sub2Body)
						});
						const sj = await safeJson(sr);
						if (sr.ok && sj && sj.code === 0 && sj.data && sj.data.access_token) {
							result.platform = 'sub2api';
							result.success = true;
							bearer = sj.data.access_token;
							result.access_token = bearer;
							try {
								localStorage.setItem('auth_token', bearer);
								localStorage.setItem('token', bearer);
								localStorage.setItem('access_token', bearer);
								if (sj.data.refresh_token) {
									localStorage.setItem('refresh_token', sj.data.refresh_token);
								}
								if (sj.data.user) {
									localStorage.setItem('auth_user', JSON.stringify(sj.data.user));
								}
							} catch (e) {}
							if (typeof sj.data.user?.balance === 'number') {
								result.balance = Math.round(sj.data.user.balance * 10000) / 10000;
							}
							return true;
						} else if (sj && sj.message) {
							result.message = sj.message + (sj.reason ? (' (' + sj.reason + ')') : '');
						}
					} catch (e) {}
					return false;
				};

				if (!result.success && !result.auth_session_limit) {
					await trySub2LoginWithToken(turnstileToken);
				}

				// C3: 若直接 fetch 登录因前端表单 Turnstile 状态绑定尚未通过，在可视化浏览器 UI 表单中直接模拟真实用户输入与点击提交按钮
				if (!result.success && !result.auth_session_limit) {
					try {
						const setNativeValue = (el, val) => {
							if (!el) return;
							const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')?.set;
							if (setter) {
								setter.call(el, val);
							} else {
								el.value = val;
							}
							el.dispatchEvent(new Event('input', { bubbles: true }));
							el.dispatchEvent(new Event('change', { bubbles: true }));
						};
						const userInp = document.querySelector('input#email, input[name="username"], input[name="email"], input[type="email"], input[type="text"]');
						const passInp = document.querySelector('input#password, input[name="password"], input[type="password"]');
						if (userInp && passInp) {
							setNativeValue(userInp, cfg.username);
							setNativeValue(passInp, cfg.password);
							let clickedSubmit = false;
							for (let w = 0; w < 16; w++) {
								await new Promise(r => setTimeout(r, 500));
								// 若此时捕获到了新的 Turnstile Token，优先用该 Token 登录或触发提交按钮
								const freshTs = window.__capturedTurnstileToken || (document.querySelector('input[name="cf-turnstile-response"]')?.value || '');
								if (freshTs && freshTs !== turnstileToken && !clickedSubmit) {
									turnstileToken = freshTs;
									if (await trySub2LoginWithToken(freshTs)) {
										break;
									}
								}
								const submitBtn = document.querySelector('button[type="submit"]') || Array.from(document.querySelectorAll('button')).find(b => /登录|sign\s*in|log\s*in/i.test(b.innerText || ''));
								if (submitBtn && !submitBtn.disabled && !clickedSubmit) {
									clickedSubmit = true;
									submitBtn.click();
								}
								const lsTok = localStorage.getItem('auth_token') || localStorage.getItem('access_token') || localStorage.getItem('token') || '';
								if (lsTok && !lsTok.startsWith('sk-')) {
									bearer = lsTok;
									result.access_token = lsTok;
								}
								if (await tryFetchSelf()) {
									break;
								}
							}
						}
					} catch (e) {}
				}
			}

			// Step D: 若已登录 NewAPI 且尚未获取永久 System Access Token，尝试读取 /api/user/self 中的 access_token（不主动重置已有 token 以免影响其它渠道，仅在为空时调 /api/user/token）
			if (result.success && result.platform === 'newapi' && !result.system_access_token) {
				try {
					const tr = await fetch('/api/user/token', {
						method: 'GET',
						credentials: 'include',
						headers: makeHeaders(bearer, result.user_id)
					});
					const tj = await safeJson(tr);
					if (tr.ok && tj && tj.success && typeof tj.data === 'string' && tj.data.length > 8) {
						result.system_access_token = tj.data;
					}
				} catch (e) {}
			}

			// Step E: 严格仅在已完成账号级身份登录 (result.success === true) 时拉取账号级分组与倍率，绝不拉取未登录的公开级别分组！
			const groupMap = new Map();
			if (result.success && result.platform === 'sub2api') {
				try {
					const gr = await fetch('/api/v1/groups/available', {
						credentials: 'include',
						headers: makeHeaders(bearer, result.user_id)
					});
					const gj = await safeJson(gr);
					let rateOverrides = {};
					try {
						const rr = await fetch('/api/v1/groups/rates', {
							credentials: 'include',
							headers: makeHeaders(bearer, result.user_id)
						});
						const rj = await safeJson(rr);
						if (rj && rj.data) rateOverrides = rj.data;
					} catch (e) {}
					if (gj && Array.isArray(gj.data)) {
						for (const item of gj.data) {
							const ratio = rateOverrides[String(item.id)] ?? item.rate_multiplier ?? 1;
							groupMap.set(item.name, {
								group_name: item.name,
								group_id: item.id,
								description: item.description || '',
								ratio: Number(ratio),
								accessible: true
							});
						}
					}
				} catch (e) {}
			} else if (result.success) {
				// 1. 优先拉取账号级专属分组接口 /api/user/self/groups
				let hasSelfGroups = false;
				try {
					const sgr = await fetch('/api/user/self/groups', {
						credentials: 'include',
						headers: makeHeaders(bearer, result.user_id)
					});
					const sgj = await safeJson(sgr);
					if (sgr.ok && sgj && sgj.data && typeof sgj.data === 'object') {
						for (const [gName, val] of Object.entries(sgj.data)) {
							const ratio = typeof val === 'number' ? val : (val?.ratio ?? 1);
							const desc = typeof val === 'object' ? (val?.desc || val?.description || '') : '';
							groupMap.set(gName, { group_name: gName, group_id: 0, description: desc, ratio: Number(ratio), accessible: true });
							hasSelfGroups = true;
						}
					}
				} catch (e) {}
				// 2. 请求携带认证态的 /api/pricing（补充模型价格及缺失描述，仅当未拿到 self/groups 时补充列表）
				try {
					const pr = await fetch('/api/pricing', {
						credentials: 'include',
						headers: makeHeaders(bearer, result.user_id)
					});
					const pj = await safeJson(pr);
					if (pj) {
						try { result.pricing_payload = JSON.stringify(pj); } catch (e) {}
					}
					if (pj && pj.group_ratio && typeof pj.group_ratio === 'object') {
						for (const [gName, val] of Object.entries(pj.group_ratio)) {
							const desc = (pj.usable_group && pj.usable_group[gName]) || '';
							if (!groupMap.has(gName)) {
								if (!hasSelfGroups) {
									groupMap.set(gName, { group_name: gName, group_id: 0, description: desc, ratio: Number(val), accessible: true });
								}
							} else if (desc && !groupMap.get(gName).description) {
								groupMap.get(gName).description = desc;
							}
						}
					}
				} catch (e) {}
				// 3. 仅当上述接口均未返回分组时，才回退拉取 /api/user/groups
				if (groupMap.size === 0) {
					try {
						const ugr = await fetch('/api/user/groups', {
							credentials: 'include',
							headers: makeHeaders(bearer, result.user_id)
						});
						const ugj = await safeJson(ugr);
						if (ugj && ugj.data && typeof ugj.data === 'object') {
							for (const [gName, val] of Object.entries(ugj.data)) {
								const ratio = typeof val === 'number' ? val : (val?.ratio ?? 1);
								const desc = typeof val === 'object' ? (val?.desc || val?.description || '') : '';
								if (!groupMap.has(gName)) {
									groupMap.set(gName, { group_name: gName, group_id: 0, description: desc, ratio: Number(ratio), accessible: true });
								}
							}
						}
					} catch (e) {}
				}
				// 4. 应用账号专属 user_group_ratios 覆盖
				if (userGroupRatios && typeof userGroupRatios === 'object') {
					for (const [gName, customR] of Object.entries(userGroupRatios)) {
						if (typeof customR === 'number' && customR >= 0) {
							if (groupMap.has(gName)) {
								groupMap.get(gName).ratio = Number(customR);
							} else {
								groupMap.set(gName, { group_name: gName, group_id: 0, description: '账号专属分组倍率', ratio: Number(customR), accessible: true });
							}
						}
					}
				}
			}
			result.groups = Array.from(groupMap.values());

			// Step F: 若已登录，拉取已有令牌并为缺失分组自动创建令牌
			if (result.success) {
				if (result.platform === 'sub2api') {
					try {
						let items = [];
						for (const pSize of [50, 100, 20]) {
							const kr = await fetch('/api/v1/keys?page=1&page_size=' + pSize, {
								credentials: 'include',
								headers: makeHeaders(bearer, result.user_id)
							});
							const kj = await safeJson(kr);
							if (kj && kj.code === 0 && Array.isArray(kj?.data?.items)) {
								items = kj.data.items;
								const totalPages = kj.data.total_pages || kj.data.pages || Math.ceil((kj.data.total || items.length) / pSize);
								for (let p = 2; p <= totalPages && p <= 5; p++) {
									const kr2 = await fetch('/api/v1/keys?page=' + p + '&page_size=' + pSize, {
										credentials: 'include',
										headers: makeHeaders(bearer, result.user_id)
									});
									const kj2 = await safeJson(kr2);
									if (kj2 && kj2.code === 0 && Array.isArray(kj2?.data?.items)) {
										items = items.concat(kj2.data.items);
									}
								}
								break;
							}
						}
						const existingByGroup = new Set();
						const recordSub2Items = (list, isCreated) => {
							for (const it of list) {
								if (it.status && it.status !== 'active') continue;
								let gName = it.group?.name || '';
								const gId = it.group_id || it.group?.id || 0;
								if (!gName && gId > 0) {
									const foundG = result.groups.find(x => x.group_id === gId);
									if (foundG) gName = foundG.group_name;
								}
								if (!gName && typeof it.name === 'string' && it.name.startsWith('auto-')) {
									const cand = it.name.slice(5);
									if (result.groups.some(x => x.group_name === cand)) gName = cand;
								}
								let rawKey = it.key || '';
								if (rawKey && !rawKey.includes('*')) {
									if (!rawKey.startsWith('sk-') && rawKey.length >= 32) rawKey = 'sk-' + rawKey;
									if (gName && !existingByGroup.has(gName)) {
										existingByGroup.add(gName);
										result.tokens.push({ id: it.id || 0, name: it.name || '', key: rawKey, group: gName, group_id: gId, created: !!isCreated });
									}
								}
							}
						};
						recordSub2Items(items, false);
						if (cfg.autoCreateKeys) {
							const missingGroups = result.groups.filter(g => !existingByGroup.has(g.group_name) && g.group_id > 0);
							let createdAnySub2 = false;
							for (let i = 0; i < missingGroups.length; i += 5) {
								const batch = missingGroups.slice(i, i + 5);
								await Promise.all(batch.map(async (g) => {
									try {
										const cr = await fetch('/api/v1/keys', {
											method: 'POST',
											credentials: 'include',
											headers: makeHeaders(bearer, result.user_id),
											body: JSON.stringify({
												name: 'auto-' + g.group_name,
												group_id: g.group_id,
												deepseek_tool_injection_enabled: true
											})
										});
										const cj = await safeJson(cr);
										if (cj && cj.code === 0) {
											createdAnySub2 = true;
											let createdKey = cj.data?.key || '';
											if (createdKey && !createdKey.includes('*')) {
												if (!createdKey.startsWith('sk-') && createdKey.length >= 32) createdKey = 'sk-' + createdKey;
												existingByGroup.add(g.group_name);
												result.tokens.push({
													id: cj.data?.id || 0,
													name: cj.data?.name || ('auto-' + g.group_name),
													key: createdKey,
													group: g.group_name,
													group_id: g.group_id,
													created: true
												});
											}
										}
									} catch (e) {}
								}));
							}
							if (createdAnySub2 && existingByGroup.size < result.groups.length) {
								for (const pSize of [50, 100, 20]) {
									const kr3 = await fetch('/api/v1/keys?page=1&page_size=' + pSize, {
										credentials: 'include',
										headers: makeHeaders(bearer, result.user_id)
									});
									const kj3 = await safeJson(kr3);
									if (kj3 && kj3.code === 0 && Array.isArray(kj3?.data?.items)) {
										recordSub2Items(kj3.data.items, true);
										break;
									}
								}
							}
						}
					} catch (e) {}
				} else {
					try {
						const tr = await fetch('/api/token/?p=0&size=100', {
							credentials: 'include',
							headers: makeHeaders(bearer, result.user_id)
						});
						const tj = await safeJson(tr);
						let list = Array.isArray(tj?.data) ? tj.data : (tj?.data?.items || tj?.data?.list || []);
						const existingByGroup = new Set();
						const recordTok = async (it, created) => {
							let rawKey = it.key || '';
							if ((!rawKey || rawKey.includes('*')) && it.id) {
								try {
									const kr = await fetch('/api/token/' + it.id + '/key', {
										method: 'POST',
										credentials: 'include',
										headers: makeHeaders(bearer, result.user_id)
									});
									const kj = await safeJson(kr);
									if (kj?.data?.key) rawKey = kj.data.key;
									else if (typeof kj?.data === 'string') rawKey = kj.data;
								} catch (e) {}
							}
							if (rawKey && !rawKey.startsWith('sk-')) rawKey = 'sk-' + rawKey;
							if (rawKey) {
								existingByGroup.add(it.group || '');
								result.tokens.push({ id: it.id || 0, name: it.name || '', key: rawKey, group: it.group || '', group_id: 0, created: !!created });
							}
						};
						for (const it of list) {
							if (it.status === 1 || it.status === undefined) {
								await recordTok(it, false);
							}
						}
						if (cfg.autoCreateKeys && result.groups.length > 0) {
							let createdAny = false;
							for (const g of result.groups) {
								if (!existingByGroup.has(g.group_name)) {
									await fetch('/api/token/', {
										method: 'POST',
										credentials: 'include',
										headers: makeHeaders(bearer, result.user_id),
										body: JSON.stringify({ name: 'auto-' + g.group_name, group: g.group_name, unlimited_quota: true, expired_time: -1, remain_quota: 0, model_limits_enabled: false, model_limits: '', allow_ips: '' })
									}).catch(() => {});
									createdAny = true;
								}
							}
							if (createdAny) {
								const tr2 = await fetch('/api/token/?p=0&size=100', {
									credentials: 'include',
									headers: makeHeaders(bearer, result.user_id)
								});
								const tj2 = await safeJson(tr2);
								const list2 = Array.isArray(tj2?.data) ? tj2.data : (tj2?.data?.items || tj2?.data?.list || []);
								for (const it of list2) {
									if (it.group && !existingByGroup.has(it.group)) {
										await recordTok(it, true);
									}
								}
							}
						}
					} catch (e) {}
				}
			}

			// Step G: 若接口均因限流或状态未能拿到 balance，在页面 DOM 树中智能识别并兜底提取最新余额（支持 NewAPI / AntD / Shadcn 卡片布局与 剩余额度 ¥75.3 等格式）
			if (!result.success || result.balance === null) {
				try {
					const kwRegex = /(?:剩余额度|剩余余额|账户额度|通用额度|可用额度|当前额度|当前余额|账户余额|余额|Balance|Quota)/i;
					const allEls = Array.from(document.querySelectorAll('div, span, p, h1, h2, h3, a, b, strong, section'));
					// G1. 单节点直接匹配包含关键字和数值
					for (const el of allEls) {
						if (el.children.length === 0) {
							const txt = (el.innerText || el.textContent || '').trim();
							if (txt.length < 60 && kwRegex.test(txt)) {
								const m = txt.match(/(?:剩余额度|剩余余额|账户额度|通用额度|可用额度|当前额度|当前余额|账户余额|余额|Balance|Quota)[\s:：]*[\$¥￥]?\s*([0-9]+(?:\.[0-9]+)?)/i);
								if (m && m[1]) {
									const parsedBal = parseFloat(m[1]);
									if (!isNaN(parsedBal)) {
										result.balance = parsedBal;
										result.success = true;
										result.message = '通过浏览器页面文本实时提取余额成功: $' + parsedBal;
										break;
									}
								}
							}
						}
					}
					// G2. 父容器/卡片层级匹配（如上层标题为“剩余额度”，下层大字显示“¥75.3”或“$10.31”）
					if (!result.success || result.balance === null) {
						for (const el of allEls) {
							const txt = (el.innerText || el.textContent || '').trim();
							if (txt.length > 0 && txt.length <= 15 && kwRegex.test(txt)) {
								const container = el.closest('div, section, article') || el.parentElement;
								if (container) {
									const cText = (container.innerText || '').trim();
									const matches = Array.from(cText.matchAll(/(?:[\$¥￥]\s*([0-9]+(?:\.[0-9]+)?)|([0-9]+(?:\.[0-9]+)?)\s*(?:元|CNY|USD))/gi));
									for (const m of matches) {
										const valStr = m[1] || m[2];
										if (valStr) {
											const parsed = parseFloat(valStr);
											if (!isNaN(parsed)) {
												result.balance = parsed;
												result.success = true;
												result.message = '通过浏览器页面卡片实时提取剩余额度成功: ' + (m[0] || ('$' + parsed));
												break;
											}
										}
									}
								}
								if (result.success) break;
							}
						}
					}
				} catch (e) {}
			}

			return JSON.stringify(result);
		})(%s)
	`, string(payloadBytes))

	evalRaw, err := sess.call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    automationJS,
		"awaitPromise":  true,
		"returnByValue": true,
	})
	if err != nil {
		return nil, err
	}

	var evalResp struct {
		Result struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(evalRaw, &evalResp); err != nil || evalResp.Result.Value == "" {
		return nil, fmt.Errorf("解析模拟浏览器执行结果失败")
	}

	var parsed simulatedBrowserProbeResult
	if err := json.Unmarshal([]byte(evalResp.Result.Value), &parsed); err != nil {
		return nil, err
	}

	// 同时提取浏览器当前域名下的 session Cookie 以便后续 HTTP 客户端也可复用
	if cookiesRaw, err := sess.call(ctx, "Network.getCookies", map[string]any{
		"urls": []string{targetConsoleURL},
	}); err == nil {
		var cookiesResp struct {
			Cookies []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"cookies"`
		}
		if json.Unmarshal(cookiesRaw, &cookiesResp) == nil {
			var cookiePairs []string
			for _, ck := range cookiesResp.Cookies {
				if ck.Name != "" && ck.Value != "" {
					cookiePairs = append(cookiePairs, ck.Name+"="+ck.Value)
				}
			}
			if len(cookiePairs) > 0 {
				parsed.SessionCookie = strings.Join(cookiePairs, "; ")
			}
		}
	}

	return &parsed, nil
}
