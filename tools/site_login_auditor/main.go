package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
)

type AuditResult struct {
	CleanKey        string  `json:"clean_key"`
	URL             string  `json:"url"`
	Platform        string  `json:"platform"`
	Username        string  `json:"username"`
	HasPassword     bool    `json:"has_password"`
	Status          string  `json:"status"` // OK, RELOGIN_OK, TURNSTILE, AUTH_FAIL, UNREACHABLE, TIMEOUT
	TokenValid      bool    `json:"token_valid"`
	CanRelogin      bool    `json:"can_relogin"`
	CanOperateToken bool    `json:"can_operate_token"`
	Balance         float64 `json:"balance"`
	Message         string  `json:"message"`
}

func main() {
	common.InitEnv()
	logger.SetupLogger()

	if err := model.InitDB(); err != nil {
		fmt.Printf("InitDB error: %v\n", err)
		os.Exit(1)
	}

	profiles := model.LoadAllUpstreamSourceProfiles()
	fmt.Printf("Loaded %d upstream source profiles from DB\n", len(profiles))

	transport := &http.Transport{
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives:   true,
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
	}

	var results []AuditResult
	var mu sync.Mutex
	sem := make(chan struct{}, 25)
	var wg sync.WaitGroup

	for cleanKey, p := range profiles {
		wg.Add(1)
		go func(k string, prof model.SourceCostProfile) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			res := auditSource(client, k, prof)
			mu.Lock()
			results = append(results, res)
			mu.Unlock()
		}(cleanKey, p)
	}

	wg.Wait()

	// 汇总统计
	var okList, reloginList, turnstileList, authFailList, unreachableList []AuditResult
	for _, r := range results {
		switch r.Status {
		case "OK":
			okList = append(okList, r)
		case "RELOGIN_OK":
			reloginList = append(reloginList, r)
		case "TURNSTILE":
			turnstileList = append(turnstileList, r)
		case "AUTH_FAIL":
			authFailList = append(authFailList, r)
		default:
			unreachableList = append(unreachableList, r)
		}
	}

	fmt.Println("\n==================================================================")
	fmt.Printf("【上游站点全量登录与操作能力审计报告 (共 %d 个站点)】\n", len(results))
	fmt.Printf("  ✅ 1. 登录完全有效且可直接操作: %d 个\n", len(okList))
	fmt.Printf("  🔄 2. 账号密码有效，可自动重登并操作: %d 个\n", len(reloginList))
	fmt.Printf("  🛡️ 3. 需人机验证(Turnstile/验证码需浏览器): %d 个\n", len(turnstileList))
	fmt.Printf("  ⚠️ 4. 账号/密码/Token失效需更新: %d 个\n", len(authFailList))
	fmt.Printf("  ❌ 5. 域名失联/超时/站点无法访问: %d 个\n", len(unreachableList))
	fmt.Println("==================================================================")

	// 导出 JSON
	summary := map[string]any{
		"total":        len(results),
		"ok_count":     len(okList),
		"relogin_count": len(reloginList),
		"turnstile_count": len(turnstileList),
		"auth_fail_count": len(authFailList),
		"unreachable_count": len(unreachableList),
		"ok":           okList,
		"relogin":      reloginList,
		"turnstile":    turnstileList,
		"auth_fail":    authFailList,
		"unreachable":  unreachableList,
	}

	data, _ := json.MarshalIndent(summary, "", "  ")
	_ = os.WriteFile("/tmp/upstream_sites_audit.json", data, 0644)
	fmt.Println("Audit report saved to /tmp/upstream_sites_audit.json")
}

func auditSource(client *http.Client, cleanKey string, p model.SourceCostProfile) AuditResult {
	targetURL := p.DashboardURL
	if targetURL == "" {
		targetURL = p.BaseURL
	}
	targetURL = strings.TrimRight(targetURL, "/")
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		targetURL = "https://" + targetURL
	}

	platform := strings.ToLower(p.UpstreamPlatform)
	token := strings.TrimSpace(p.UpstreamAccessToken)
	username := strings.TrimSpace(p.UpstreamUsername)
	password := strings.TrimSpace(p.UpstreamPassword)

	res := AuditResult{
		CleanKey:    cleanKey,
		URL:         targetURL,
		Platform:    platform,
		Username:    username,
		HasPassword: password != "",
		Status:      "UNKNOWN",
	}

	// 内部或自建节点
	if strings.Contains(targetURL, "147.124.216.251") || platform == "scheduler" || platform == "cliproxy" {
		res.Status = "OK"
		res.TokenValid = true
		res.CanOperateToken = true
		res.Message = "自建调度/代理集群节点，正常运行中"
		return res
	}

	tokenValid := false
	canOperate := false

	// 1. 尝试 Token 鉴权 (Sub2API)
	if platform == "sub2api" || platform == "auto" || strings.HasPrefix(token, "eyJ") {
		if token != "" {
			req, _ := http.NewRequest("GET", targetURL+"/api/v1/auth/me", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("User-Agent", "Mozilla/5.0")
			if resp, err := client.Do(req); err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					var r map[string]any
					b, _ := io.ReadAll(resp.Body)
					_ = json.Unmarshal(b, &r)
					tokenValid = true
					res.Platform = "sub2api"
					res.Message = "Sub2API Token鉴权成功"
					// 查令牌列表权限
					treq, _ := http.NewRequest("GET", targetURL+"/api/v1/tokens", nil)
					treq.Header.Set("Authorization", "Bearer "+token)
					if tresp, terr := client.Do(treq); terr == nil {
						tresp.Body.Close()
						if tresp.StatusCode == http.StatusOK {
							canOperate = true
						}
					}
				}
			}
		}
	}

	// 2. 尝试 Token 鉴权 (NewAPI)
	if !tokenValid && (platform == "newapi" || platform == "auto" || platform == "") {
		if token != "" {
			for _, authMode := range []string{"bearer", "cookie_session", "cookie_token"} {
				req, _ := http.NewRequest("GET", targetURL+"/api/user/self", nil)
				req.Header.Set("User-Agent", "Mozilla/5.0")
				switch authMode {
				case "bearer":
					req.Header.Set("Authorization", "Bearer "+token)
				case "cookie_session":
					req.Header.Set("Cookie", "session="+token)
				case "cookie_token":
					req.Header.Set("Cookie", "token="+token)
				}
				if resp, err := client.Do(req); err == nil {
					defer resp.Body.Close()
					if resp.StatusCode == http.StatusOK {
						var r struct {
							Success bool `json:"success"`
							Data    struct {
								Username string  `json:"username"`
								Quota    float64 `json:"quota"`
							} `json:"data"`
						}
						b, _ := io.ReadAll(resp.Body)
						if json.Unmarshal(b, &r) == nil && r.Success {
							tokenValid = true
							res.Platform = "newapi"
							res.Balance = r.Data.Quota / 500000.0
							res.Message = fmt.Sprintf("NewAPI 登录成功(用户:%s, 余额:$%.2f)", r.Data.Username, res.Balance)

							// 检查 Token 列表操作权限
							treq, _ := http.NewRequest("GET", targetURL+"/api/token/?p=0&page_size=5", nil)
							treq.Header = req.Header.Clone()
							if tresp, terr := client.Do(treq); terr == nil {
								tresp.Body.Close()
								if tresp.StatusCode == http.StatusOK {
									canOperate = true
								}
							}
							break
						}
					}
				}
			}
		}
	}

	if tokenValid {
		res.Status = "OK"
		res.TokenValid = true
		res.CanOperateToken = canOperate
		return res
	}

	// 3. 若 Token 未生效，尝试用账号密码重新登录
	if username != "" && password != "" {
		// 尝试 Sub2API 登录
		if platform == "sub2api" || platform == "auto" {
			loginBody, _ := json.Marshal(map[string]string{"email": username, "password": password})
			req, _ := http.NewRequest("POST", targetURL+"/api/v1/auth/login", bytes.NewReader(loginBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", "Mozilla/5.0")
			if resp, err := client.Do(req); err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					var lr map[string]any
					b, _ := io.ReadAll(resp.Body)
					_ = json.Unmarshal(b, &lr)
					if data, ok := lr["data"].(map[string]any); ok && (data["access_token"] != nil || data["token"] != nil) {
						res.Status = "RELOGIN_OK"
						res.CanRelogin = true
						res.CanOperateToken = true
						res.Platform = "sub2api"
						res.Message = "Token已过期但账号密码登录成功，可直接免密重登并操作"
						return res
					}
				}
			}
		}

		// 尝试 NewAPI 登录
		if platform == "newapi" || platform == "auto" || platform == "" {
			loginBody, _ := json.Marshal(map[string]string{"username": username, "password": password})
			req, _ := http.NewRequest("POST", targetURL+"/api/user/login", bytes.NewReader(loginBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", "Mozilla/5.0")
			if resp, err := client.Do(req); err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					var lr struct {
						Success bool   `json:"success"`
						Message string `json:"message"`
					}
					b, _ := io.ReadAll(resp.Body)
					_ = json.Unmarshal(b, &lr)
					if lr.Success {
						res.Status = "RELOGIN_OK"
						res.CanRelogin = true
						res.CanOperateToken = true
						res.Platform = "newapi"
						res.Message = "Token已过期但账号密码登录成功，可直接免密重登并操作"
						return res
					} else {
						res.Message = lr.Message
					}
				}
			}
		}
	}

	// 4. 探测连通性与 Turnstile / 错误原因
	sreq, _ := http.NewRequest("GET", targetURL+"/api/status", nil)
	sreq.Header.Set("User-Agent", "Mozilla/5.0")
	if resp, err := client.Do(sreq); err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var st struct {
				Data struct {
					TurnstileCheck bool `json:"turnstile_check"`
				} `json:"data"`
			}
			b, _ := io.ReadAll(resp.Body)
			_ = json.Unmarshal(b, &st)
			if st.Data.TurnstileCheck {
				res.Status = "TURNSTILE"
				res.Message = "站点在线但启用了 Cloudflare Turnstile 人机验证，需浏览器/SSO插件辅助"
			} else {
				res.Status = "AUTH_FAIL"
				if res.Message == "" {
					res.Message = "Token与密码均未通过鉴权"
				}
			}
		} else {
			res.Status = "UNREACHABLE"
			res.Message = fmt.Sprintf("HTTP 响应码 %d", resp.StatusCode)
		}
	} else {
		errStr := err.Error()
		if strings.Contains(errStr, "timeout") {
			res.Status = "TIMEOUT"
			res.Message = "连接超时"
		} else if strings.Contains(errStr, "no such host") || strings.Contains(errStr, "connection refused") {
			res.Status = "UNREACHABLE"
			res.Message = "域名无法解析或拒绝连接（站点可能已下线）"
		} else {
			res.Status = "UNREACHABLE"
			res.Message = errStr
		}
	}

	return res
}
