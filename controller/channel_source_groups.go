package controller

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

type SyncUpstreamGroupsRequest struct {
	BaseURL        string `json:"base_url"`
	AutoCreateKeys *bool  `json:"auto_create_keys"`
}

type AckRatioChangeAlertRequest struct {
	BaseURL      string `json:"base_url"`
	AlertID      string `json:"alert_id"`
	ApplyToLocal bool   `json:"apply_to_local"`
}

type parsedUpstreamToken struct {
	ID     int
	Name   string
	Key    string
	Group  string
	Status int
}

func normalizeSkKey(raw string) string {
	k := strings.TrimSpace(raw)
	if k == "" || strings.Contains(k, "*") {
		return ""
	}
	if !strings.HasPrefix(k, "sk-") && len(k) >= 32 {
		return "sk-" + k
	}
	return k
}

func truncateNewAPITokenName(raw string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = 28
	}
	if len(raw) <= maxBytes {
		return raw
	}
	out := make([]rune, 0, len(raw))
	curBytes := 0
	for _, r := range raw {
		rLen := len(string(r))
		if curBytes+rLen > maxBytes {
			break
		}
		out = append(out, r)
		curBytes += rLen
	}
	return string(out)
}

func getJWTExpirationUnix(token string) int64 {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0
	}
	payload := parts[1]
	if rem := len(payload) % 4; rem != 0 {
		payload += strings.Repeat("=", 4-rem)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(payload, "="))
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(payload)
		if err != nil {
			return 0
		}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(decoded, &claims); err != nil {
		return 0
	}
	return claims.Exp
}

func refreshSub2APIToken(httpClient *http.Client, consoleURL string, refreshToken string) (string, string, error) {
	if strings.TrimSpace(refreshToken) == "" || strings.TrimSpace(consoleURL) == "" {
		return "", "", fmt.Errorf("empty refresh token or console url")
	}
	body, _ := json.Marshal(map[string]string{
		"refresh_token": strings.TrimSpace(refreshToken),
	})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(consoleURL, "/")+"/api/v1/auth/refresh", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", upstreamBrowserUA)

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	if err != nil {
		return "", "", err
	}

	var res struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBytes, &res); err != nil {
		return "", "", fmt.Errorf("parse refresh response failed: %w", err)
	}
	if res.Code != 0 || strings.TrimSpace(res.Data.AccessToken) == "" {
		return "", "", fmt.Errorf("refresh failed (code %d): %s", res.Code, res.Message)
	}

	return strings.TrimSpace(res.Data.AccessToken), strings.TrimSpace(res.Data.RefreshToken), nil
}

func parseNewAPIGroupsPayload(raw []byte) map[string]model.UpstreamRemoteGroupInfo {
	out := make(map[string]model.UpstreamRemoteGroupInfo)
	if len(raw) == 0 {
		return out
	}

	// Format 1: /api/user/self/groups or /api/user/groups -> {"success":true,"data":{"groupA":{"desc":"...","ratio":0.2}}}
	var wrapped struct {
		Success    bool           `json:"success"`
		Data       any            `json:"data"`
		GroupRatio map[string]any `json:"group_ratio"`
		UsableGrp  map[string]any `json:"usable_group"`
		UserGrpR   map[string]any `json:"user_group_ratio"`
	}
	if json.Unmarshal(raw, &wrapped) != nil {
		return out
	}

	parseFloatAny := func(v any) (float64, bool) {
		switch val := v.(type) {
		case float64:
			return val, true
		case int:
			return float64(val), true
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(val), 64); err == nil {
				return f, true
			}
		}
		return 0, false
	}

	// Handle /api/pricing structure
	if len(wrapped.GroupRatio) > 0 {
		for gName, rRaw := range wrapped.GroupRatio {
			gName = strings.TrimSpace(gName)
			if gName == "" {
				continue
			}
			rVal, ok := parseFloatAny(rRaw)
			if !ok {
				rVal = 1.0
			}
			if uRaw, hasU := wrapped.UserGrpR[gName]; hasU {
				if uVal, okU := parseFloatAny(uRaw); okU && uVal > 0 {
					rVal = uVal
				}
			}
			var desc string
			if dRaw, hasD := wrapped.UsableGrp[gName]; hasD {
				if dStr, okD := dRaw.(string); okD {
					desc = strings.TrimSpace(dStr)
				}
			}
			out[gName] = model.UpstreamRemoteGroupInfo{
				GroupName:   gName,
				Description: desc,
				RawRatio:    math.Round(rVal*10000) / 10000,
			}
		}
	}

	if dMap, ok := wrapped.Data.(map[string]any); ok {
		for gName, itemRaw := range dMap {
			gName = strings.TrimSpace(gName)
			if gName == "" {
				continue
			}
			info := out[gName]
			info.GroupName = gName
			switch v := itemRaw.(type) {
			case map[string]any:
				if dStr, ok := v["desc"].(string); ok && strings.TrimSpace(dStr) != "" {
					info.Description = strings.TrimSpace(dStr)
				} else if dStr, ok := v["description"].(string); ok && strings.TrimSpace(dStr) != "" {
					info.Description = strings.TrimSpace(dStr)
				}
				if rVal, ok := parseFloatAny(v["ratio"]); ok && rVal >= 0 {
					info.RawRatio = math.Round(rVal*10000) / 10000
				}
			case string:
				if strings.TrimSpace(v) != "" && info.Description == "" {
					info.Description = strings.TrimSpace(v)
				}
				if info.RawRatio == 0 {
					info.RawRatio = 1.0
				}
			case float64:
				info.RawRatio = math.Round(v*10000) / 10000
			}
			out[gName] = info
		}
	}
	return out
}

func parseNewAPITokensPayload(raw []byte) []parsedUpstreamToken {
	var res struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &res) != nil || len(res.Data) == 0 {
		return nil
	}

	type rawTokenItem struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Key    string `json:"key"`
		Group  string `json:"group"`
		Status int    `json:"status"`
	}

	var items []rawTokenItem
	if err := json.Unmarshal(res.Data, &items); err != nil {
		var pageObj struct {
			Items []rawTokenItem `json:"items"`
			Data  []rawTokenItem `json:"data"`
			List  []rawTokenItem `json:"list"`
		}
		if json.Unmarshal(res.Data, &pageObj) == nil {
			if len(pageObj.Items) > 0 {
				items = pageObj.Items
			} else if len(pageObj.Data) > 0 {
				items = pageObj.Data
			} else if len(pageObj.List) > 0 {
				items = pageObj.List
			}
		}
	}

	out := make([]parsedUpstreamToken, 0, len(items))
	for _, it := range items {
		if it.Status != 0 && it.Status != 1 {
			continue
		}
		out = append(out, parsedUpstreamToken{
			ID:     it.ID,
			Name:   strings.TrimSpace(it.Name),
			Key:    normalizeSkKey(it.Key),
			Group:  strings.TrimSpace(it.Group),
			Status: it.Status,
		})
	}
	return out
}

func fetchNewAPIUnmaskedTokenKey(httpClient *http.Client, targetConsoleURL string, setHeaders func(*http.Request), tokenID int) string {
	if tokenID <= 0 {
		return ""
	}
	for _, spec := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, fmt.Sprintf("/api/token/%d/key", tokenID)},
		{http.MethodGet, fmt.Sprintf("/api/token/%d", tokenID)},
	} {
		req, err := http.NewRequest(spec.method, targetConsoleURL+spec.path, nil)
		if err != nil {
			continue
		}
		setHeaders(req)
		resp, err := httpClient.Do(req)
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		resp.Body.Close()
		var keyRes struct {
			Success bool `json:"success"`
			Data    struct {
				Key string `json:"key"`
			} `json:"data"`
		}
		if json.Unmarshal(b, &keyRes) == nil && keyRes.Success {
			if k := normalizeSkKey(keyRes.Data.Key); k != "" {
				return k
			}
		}
	}
	return ""
}

func syncSingleUpstreamSourceGroupsCore(
	cleanKey string,
	displayURL string,
	profile SourceCostProfile,
	allChannels []*model.Channel,
	autoCreateKeys bool,
) (
	groups []model.UpstreamRemoteGroupInfo,
	newAlerts []model.UpstreamRatioChangeAlert,
	createdKeyCount int,
	updatedProfile SourceCostProfile,
	syncMsg string,
) {
	profile.BaseURL = cleanKey
	targetConsoleURL := resolveDefaultDashboardURL(cleanKey, displayURL, profile.DashboardURL)
	targetSiteKey := model.ExtractCanonicalSiteKey(cleanKey, profile.DashboardURL)
	if targetSiteKey == "" {
		targetSiteKey = cleanKey
	}

	username := strings.TrimSpace(profile.UpstreamUsername)
	password := strings.TrimSpace(profile.UpstreamPassword)
	userID := strings.TrimSpace(profile.UpstreamUserID)
	accessToken := strings.TrimSpace(profile.UpstreamAccessToken)
	refreshToken := strings.TrimSpace(profile.UpstreamRefreshToken)
	if strings.HasPrefix(password, "enc:v1:") {
		password = ""
	}
	if strings.HasPrefix(accessToken, "enc:v1:") {
		accessToken = ""
	}
	if strings.HasPrefix(refreshToken, "enc:v1:") {
		refreshToken = ""
	}

	// 回填渠道中保存的凭据与本地已绑定的 sk- Key
	type siteChannelInfo struct {
		ID           int
		Name         string
		Group        string
		Key          string
		ChannelRatio float64
	}
	var siteChannels []siteChannelInfo
	siteChByID := make(map[int]siteChannelInfo)
	boundChannelsByKey := make(map[string][]int)
	localGroupModels := make(map[string][]string)

	for _, ch := range allChannels {
		if ch == nil {
			continue
		}
		chClean, _ := normalizeSourceURL(ch.GetBaseURL())
		if chClean != cleanKey && model.ExtractCanonicalSiteKey(chClean, "") != targetSiteKey {
			continue
		}
		if username == "" || password == "" || accessToken == "" || strings.HasPrefix(accessToken, "sk-") {
			if tok, u, p, err := ch.GetBalanceCredentialsWithError(); err == nil {
				if username == "" && u != "" && !strings.HasPrefix(u, "enc:v1:") {
					username = strings.TrimSpace(u)
				}
				if password == "" && p != "" && !strings.HasPrefix(p, "enc:v1:") {
					password = strings.TrimSpace(p)
				}
				if (accessToken == "" || strings.HasPrefix(accessToken, "sk-")) && tok != "" && !strings.HasPrefix(tok, "enc:v1:") {
					pfxUID, cleanTok := splitExplicitUserIDToken(tok)
					if userID == "" && pfxUID != "" {
						userID = pfxUID
					}
					if !strings.HasPrefix(cleanTok, "sk-") || accessToken == "" {
						accessToken = cleanTok
					}
				}
			}
		}
		rawKey := strings.TrimSpace(strings.Split(strings.TrimSpace(ch.Key), "\n")[0])
		rawKey = strings.TrimSpace(strings.Split(rawKey, ",")[0])
		if strings.HasPrefix(rawKey, "sk-") {
			boundChannelsByKey[rawKey] = append(boundChannelsByKey[rawKey], ch.Id)
		}
		var chRatio float64
		if ch.ChannelRatio != nil {
			chRatio = *ch.ChannelRatio
		}
		scInfo := siteChannelInfo{
			ID:           ch.Id,
			Name:         strings.TrimSpace(ch.Name),
			Group:        strings.TrimSpace(ch.Group),
			Key:          rawKey,
			ChannelRatio: chRatio,
		}
		siteChannels = append(siteChannels, scInfo)
		siteChByID[ch.Id] = scInfo
	}

	matchBoundChannelsForUpstreamKey := func(candKey string) (string, []int) {
		candKey = strings.TrimSpace(candKey)
		if candKey == "" {
			return "", nil
		}
		cleanCand := normalizeSkKey(candKey)
		if cleanCand != "" {
			if ids, ok := boundChannelsByKey[cleanCand]; ok && len(ids) > 0 {
				return cleanCand, ids
			}
		}
		uk := strings.TrimPrefix(candKey, "sk-")
		if uk == "" {
			return cleanCand, nil
		}
		var matchedIDs []int
		var matchedFullKey string
		for _, sc := range siteChannels {
			trimmedLocal := strings.TrimPrefix(sc.Key, "sk-")
			if len(trimmedLocal) < 8 {
				continue
			}
			matched := uk == trimmedLocal
			if !matched && strings.Contains(uk, "*") {
				parts := strings.Split(uk, "*")
				pref := parts[0]
				suff := parts[len(parts)-1]
				if len(pref) >= 3 && len(suff) >= 3 && strings.HasPrefix(trimmedLocal, pref) && strings.HasSuffix(trimmedLocal, suff) {
					matched = true
				}
			}
			if matched {
				if matchedFullKey == "" {
					matchedFullKey = sc.Key
				}
				matchedIDs = append(matchedIDs, sc.ID)
			}
		}
		if matchedFullKey != "" {
			return matchedFullKey, matchedIDs
		}
		return cleanCand, nil
	}

	appendUniqueChannelIDs := func(existing []int, add []int) []int {
		if len(add) == 0 {
			return existing
		}
		seen := make(map[int]bool, len(existing)+len(add))
		out := make([]int, 0, len(existing)+len(add))
		for _, id := range existing {
			if id > 0 && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		for _, id := range add {
			if id > 0 && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		return out
	}

	bindKeyToDiscoveredGroup := func(gInfo *model.UpstreamRemoteGroupInfo, candKey string, tokID int, tokName string, autoCreated bool) {
		resolvedKey, chIDs := matchBoundChannelsForUpstreamKey(candKey)
		if len(chIDs) > 0 {
			gInfo.BoundChannelIDs = appendUniqueChannelIDs(gInfo.BoundChannelIDs, chIDs)
		}
		if resolvedKey == "" {
			return
		}
		_, existingChIDs := matchBoundChannelsForUpstreamKey(gInfo.APIKey)
		// 优先绑定本地渠道实际在用的 sk- Key，防止同一上游分组存在多个令牌时被未绑定的新令牌覆盖
		if gInfo.APIKey == "" || (len(existingChIDs) == 0 && len(chIDs) > 0) {
			gInfo.APIKey = resolvedKey
			if tokID > 0 {
				gInfo.TokenID = tokID
			}
			if tokName != "" {
				gInfo.TokenName = tokName
			}
			if autoCreated {
				gInfo.AutoCreated = true
			}
		}
	}

	if pfxUID, cleanTok := splitExplicitUserIDToken(accessToken); pfxUID != "" {
		if userID == "" {
			userID = pfxUID
		}
		accessToken = cleanTok
	}

	platform := strings.TrimSpace(profile.UpstreamPlatform)
	if platform == "" {
		platform = "auto"
	}
	effectiveScale := model.ResolveEffectiveDiscountScale(cleanKey, profile.CostDiscountScale, profile.GroupCostRatios)
	profile.CostDiscountScale = effectiveScale

	jar := getOrCreateUpstreamConsoleJar(targetConsoleURL)
	httpClient := &http.Client{
		Timeout: 12 * time.Second,
		Jar:     jar,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	consoleKey := strings.ToLower(strings.TrimRight(strings.TrimSpace(targetConsoleURL), "/"))
	if userID == "" && consoleKey != "" {
		if cachedUID, ok := upstreamConsoleUserIDs.Load(consoleKey); ok {
			userID = cachedUID.(string)
		}
	}

	if targetConsoleURL != "" {
		cMu := getUpstreamConsoleMutex(targetConsoleURL)
		cMu.Lock()
		defer cMu.Unlock()
	}

	var jwtBearer string
	var sub2Token string
	var userGroup string
	var userGroupRatios map[string]float64
	var userModelPrices map[string]float64
	var userModelPriceRules []dto.UserModelPriceRule
	var disabledGroups []string
	var catalogModels []parsedUpstreamCatalogModel
	var accountAuthVerified bool

	if consoleKey != "" {
		if cachedTok, ok := upstreamSub2Tokens.Load(consoleKey); ok {
			sub2Token = cachedTok.(string)
		}
	}

	applyExtractedUserSettings := func(raw []byte) {
		ug, ugr, ump, umpr, dg := extractNewAPIUserSettingFull(raw)
		if ug != "" {
			userGroup = ug
		}
		if len(ugr) > 0 {
			userGroupRatios = ugr
		}
		if len(ump) > 0 {
			userModelPrices = ump
		}
		if len(umpr) > 0 {
			userModelPriceRules = umpr
		}
		if len(dg) > 0 {
			disabledGroups = dg
		}
	}

	// Step 1: 尝试验证现有 Token/Cookie、刷新会话或登录，确保获取到【账号级别】会话凭据与专属倍率设置
	if targetConsoleURL != "" && platform != "sub2api" {
		tryVerifyNewAPISelf := func(tok string) bool {
			req, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/user/self", nil)
			if err != nil {
				return false
			}
			req.Header.Set("User-Agent", upstreamBrowserUA)
			req.Header.Set("Accept", "application/json")
			if userID != "" {
				req.Header.Set("New-Api-User", userID)
				req.Header.Set("New-API-User", userID)
				req.Header.Set("Veloera-User", userID)
				req.Header.Set("Voapi-User", userID)
			}
			if tok != "" && !strings.HasPrefix(tok, "sk-") {
				if strings.Contains(tok, "=") && (strings.Contains(tok, "session=") || strings.Contains(tok, "token=")) {
					req.Header.Set("Cookie", tok)
				} else {
					req.Header.Set("Authorization", "Bearer "+tok)
				}
			}
			resp, err := httpClient.Do(req)
			if err != nil {
				return false
			}
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
			resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return false
			}
			applyExtractedUserSettings(b)
			if ok, parsedUID, qVal, uVal, sysTok := extractNewAPILoginQuotaAndUID(b); ok {
				platform = "newapi"
				accountAuthVerified = true
				if parsedUID != "" {
					userID = parsedUID
					if consoleKey != "" {
						upstreamConsoleUserIDs.Store(consoleKey, userID)
					}
				}
				if sysTok != "" && !strings.HasPrefix(sysTok, "sk-") && (accessToken == "" || strings.HasPrefix(accessToken, "sk-")) {
					accessToken = sysTok
					profile.UpstreamAccessToken = sysTok
				}
				if qVal != nil {
					bal := math.Round((*qVal/500000.0)*10000) / 10000
					profile.UpstreamBalance = &bal
					profile.UpstreamUpdatedAt = time.Now().Unix()
				}
				if uVal != nil {
					used := math.Round((*uVal/500000.0)*10000) / 10000
					profile.UpstreamUsedQuota = &used
				}
				return true
			}
			return false
		}

		// 1A: 优先验证当前已保存的 AccessToken 或持久化 Cookie 是否已经具备有效账号级权限（零新增 Session）
		if accessToken != "" && !strings.HasPrefix(accessToken, "sk-") {
			if tryVerifyNewAPISelf(accessToken) {
				jwtBearer = accessToken
			}
		} else {
			_ = tryVerifyNewAPISelf("")
		}

		// 1B: 若当前 Token 未通过验证或已过期，尝试使用持久化 Cookie 调用 /api/user/auth/refresh 续期（需携带 Origin 头通过 SessionCookieOriginGuard）
		if !accountAuthVerified {
			if refReq, err := http.NewRequest(http.MethodPost, targetConsoleURL+"/api/user/auth/refresh", strings.NewReader("{}")); err == nil {
				refReq.Header.Set("Content-Type", "application/json")
				refReq.Header.Set("User-Agent", upstreamBrowserUA)
				refReq.Header.Set("Origin", targetConsoleURL)
				refReq.Header.Set("Referer", targetConsoleURL+"/")
				if refResp, err := httpClient.Do(refReq); err == nil {
					rb, _ := io.ReadAll(io.LimitReader(refResp.Body, 128*1024))
					refResp.Body.Close()
					applyExtractedUserSettings(rb)
					if ok, parsedUID, qVal, uVal, tok := extractNewAPILoginQuotaAndUID(rb); ok && (tok != "" || qVal != nil) {
						platform = "newapi"
						accountAuthVerified = true
						if tok != "" {
							jwtBearer = tok
							if accessToken == "" || strings.HasPrefix(accessToken, "sk-") || strings.HasPrefix(accessToken, "eyJ") {
								accessToken = tok
								profile.UpstreamAccessToken = tok
							}
						}
						if parsedUID != "" {
							userID = parsedUID
							if consoleKey != "" {
								upstreamConsoleUserIDs.Store(consoleKey, userID)
							}
						}
						if qVal != nil {
							bal := math.Round((*qVal/500000.0)*10000) / 10000
							profile.UpstreamBalance = &bal
							profile.UpstreamUpdatedAt = time.Now().Unix()
						}
						if uVal != nil {
							used := math.Round((*uVal/500000.0)*10000) / 10000
							profile.UpstreamUsedQuota = &used
						}
						_ = tryVerifyNewAPISelf(jwtBearer)
					}
				}
			}
		}

		// 1C: 若仍未认证且配置了账号密码，执行 /api/user/login 并清理旧会话
		if !accountAuthVerified && username != "" && password != "" {
			loginBody, _ := json.Marshal(map[string]string{
				"username": username,
				"password": password,
			})
			if req, err := http.NewRequest(http.MethodPost, targetConsoleURL+"/api/user/login", bytes.NewReader(loginBody)); err == nil {
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("User-Agent", upstreamBrowserUA)
				req.Header.Set("Origin", targetConsoleURL)
				req.Header.Set("Referer", targetConsoleURL+"/")
				if resp, err := httpClient.Do(req); err == nil {
					b, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
					resp.Body.Close()
					applyExtractedUserSettings(b)
					if ok, parsedUID, qVal, uVal, tok := extractNewAPILoginQuotaAndUID(b); ok {
						platform = "newapi"
						accountAuthVerified = true
						if parsedUID != "" {
							userID = parsedUID
							if consoleKey != "" {
								upstreamConsoleUserIDs.Store(consoleKey, userID)
							}
						}
						if tok != "" {
							jwtBearer = tok
							if accessToken == "" || strings.HasPrefix(accessToken, "sk-") || strings.HasPrefix(accessToken, "eyJ") {
								accessToken = tok
								profile.UpstreamAccessToken = tok
							}
						}
						if qVal != nil {
							bal := math.Round((*qVal/500000.0)*10000) / 10000
							profile.UpstreamBalance = &bal
							profile.UpstreamUpdatedAt = time.Now().Unix()
						}
						if uVal != nil {
							used := math.Round((*uVal/500000.0)*10000) / 10000
							profile.UpstreamUsedQuota = &used
						}
						// 清理多余历史会话（兼容 NewAPI v2 真实路由 /api/user/sessions/revoke-others）
						for _, revPath := range []string{"/api/user/sessions/revoke-others", "/api/user/auth/sessions/revoke_others"} {
							if revReq, err := http.NewRequest(http.MethodPost, targetConsoleURL+revPath, strings.NewReader("{}")); err == nil {
								revReq.Header.Set("Content-Type", "application/json")
								revReq.Header.Set("User-Agent", upstreamBrowserUA)
								revReq.Header.Set("Origin", targetConsoleURL)
								revReq.Header.Set("Referer", targetConsoleURL+"/")
								if jwtBearer != "" {
									revReq.Header.Set("Authorization", "Bearer "+jwtBearer)
								}
								if userID != "" {
									revReq.Header.Set("New-Api-User", userID)
									revReq.Header.Set("New-API-User", userID)
								}
								if revResp, err := httpClient.Do(revReq); err == nil {
									revResp.Body.Close()
								}
							}
						}
						_ = tryVerifyNewAPISelf(jwtBearer)
					}
				}
			}
		}
	}

	// 针对 Sub2API：若拥有 refresh_token，且当前 access_token 缺失、临期 (<24h) 或过期，立即静默自动调用 POST /api/v1/auth/refresh 刷新，完全免除 Turnstile 阻断！
	if targetConsoleURL != "" && (platform == "sub2api" || strings.HasPrefix(accessToken, "eyJ") || refreshToken != "") {
		needRefresh := false
		if accessToken == "" || !strings.HasPrefix(accessToken, "eyJ") {
			needRefresh = (refreshToken != "")
		} else {
			exp := getJWTExpirationUnix(accessToken)
			if exp > 0 && time.Now().Unix() > (exp-86400) {
				needRefresh = true
			}
		}
		if needRefresh && refreshToken != "" {
			if newAt, newRt, err := refreshSub2APIToken(httpClient, targetConsoleURL, refreshToken); err == nil && newAt != "" {
				platform = "sub2api"
				accountAuthVerified = true
				sub2Token = newAt
				accessToken = newAt
				profile.UpstreamAccessToken = newAt
				if newRt != "" {
					refreshToken = newRt
					profile.UpstreamRefreshToken = newRt
				}
				if consoleKey != "" {
					upstreamSub2Tokens.Store(consoleKey, newAt)
				}
			}
		}
	}

	if username != "" && password != "" && targetConsoleURL != "" && (platform == "sub2api" || !accountAuthVerified) {
		loginPayload := map[string]interface{}{
			"email":    username,
			"password": password,
		}
		// 若 Sub2API 目标站开启了出海合规协议检查 (AUTH_ACCESS_CONSENT_REQUIRED)，动态抓取公开 revision 并自动签署
		if pubReq, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/v1/settings/public", nil); err == nil {
			pubReq.Header.Set("User-Agent", upstreamBrowserUA)
			if pubResp, err := httpClient.Do(pubReq); err == nil {
				pb, _ := io.ReadAll(io.LimitReader(pubResp.Body, 128*1024))
				pubResp.Body.Close()
				var pubData struct {
					Data struct {
						AuthAccessPolicyEnabled bool   `json:"auth_access_policy_enabled"`
						LoginAgreementRevision  string `json:"login_agreement_revision"`
					} `json:"data"`
				}
				if json.Unmarshal(pb, &pubData) == nil && (pubData.Data.AuthAccessPolicyEnabled || pubData.Data.LoginAgreementRevision != "") {
					loginPayload["consent"] = map[string]interface{}{
						"terms_accepted":         true,
						"outside_mainland_china": true,
						"agreement_revision":     pubData.Data.LoginAgreementRevision,
					}
				}
			}
		}

		loginBody, _ := json.Marshal(loginPayload)
		if req, err := http.NewRequest(http.MethodPost, targetConsoleURL+"/api/v1/auth/login", bytes.NewReader(loginBody)); err == nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", upstreamBrowserUA)
			req.Header.Set("Origin", targetConsoleURL)
			req.Header.Set("Referer", targetConsoleURL+"/")
			if resp, err := httpClient.Do(req); err == nil {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
				resp.Body.Close()
				var subRes struct {
					Code int `json:"code"`
					Data struct {
						AccessToken  string `json:"access_token"`
						RefreshToken string `json:"refresh_token"`
						User        struct {
							Balance float64 `json:"balance"`
						} `json:"user"`
					} `json:"data"`
				}
				if json.Unmarshal(b, &subRes) == nil && subRes.Code == 0 && subRes.Data.AccessToken != "" {
					platform = "sub2api"
					accountAuthVerified = true
					sub2Token = subRes.Data.AccessToken
					if subRes.Data.RefreshToken != "" {
						refreshToken = subRes.Data.RefreshToken
						profile.UpstreamRefreshToken = subRes.Data.RefreshToken
					}
					if consoleKey != "" {
						upstreamSub2Tokens.Store(consoleKey, sub2Token)
					}
					bal := math.Round(subRes.Data.User.Balance*10000) / 10000
					profile.UpstreamBalance = &bal
					profile.UpstreamUpdatedAt = time.Now().Unix()
				}
			}
		}
	}

	nowUnix := time.Now().Unix()
	discoveredGroups := make(map[string]model.UpstreamRemoteGroupInfo)

	// Step 2A: Sub2API 站点仅在已取得账号级 JWT Token 时拉取 /api/v1/groups/available, /api/v1/groups/rates 与 /api/v1/keys（若未认证则交由 Step 2C 启动内置可视化浏览器登录）
	authSub2Tok := sub2Token
	if authSub2Tok == "" && !strings.HasPrefix(accessToken, "sk-") {
		authSub2Tok = accessToken
	}
	if platform == "sub2api" && targetConsoleURL != "" && authSub2Tok != "" {
		authTok := authSub2Tok
		setSub2Headers := func(r *http.Request) {
			r.Header.Set("User-Agent", upstreamBrowserUA)
			r.Header.Set("Content-Type", "application/json")
			if authTok != "" {
				r.Header.Set("Authorization", "Bearer "+authTok)
			}
		}

		userRatesByGroupID := make(map[int]float64)
		if req, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/v1/groups/rates", nil); err == nil {
			setSub2Headers(req)
			if resp, err := httpClient.Do(req); err == nil {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
				resp.Body.Close()
				var ratesRes struct {
					Code int                `json:"code"`
					Data map[string]float64 `json:"data"`
				}
				if json.Unmarshal(b, &ratesRes) == nil && ratesRes.Code == 0 {
					accountAuthVerified = true
					for kStr, rVal := range ratesRes.Data {
						if gid, err := strconv.Atoi(kStr); err == nil && rVal > 0 {
							userRatesByGroupID[gid] = rVal
						}
					}
				}
			}
		}

		if req, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/v1/groups/available", nil); err == nil {
			setSub2Headers(req)
			if resp, err := httpClient.Do(req); err == nil {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
				resp.Body.Close()
				var grpRes struct {
					Code int `json:"code"`
					Data []struct {
						ID             int     `json:"id"`
						Name           string  `json:"name"`
						Description    string  `json:"description"`
						RateMultiplier float64 `json:"rate_multiplier"`
					} `json:"data"`
				}
				if json.Unmarshal(b, &grpRes) == nil && grpRes.Code == 0 && len(grpRes.Data) > 0 {
					accountAuthVerified = true
					for _, g := range grpRes.Data {
						gName := strings.TrimSpace(g.Name)
						if gName == "" {
							continue
						}
						rawR := g.RateMultiplier
						if ur, ok := userRatesByGroupID[g.ID]; ok && ur > 0 {
							rawR = ur
						}
						discoveredGroups[gName] = model.UpstreamRemoteGroupInfo{
							GroupID:         g.ID,
							GroupName:       gName,
							Description:     strings.TrimSpace(g.Description),
							RawRatio:        math.Round(rawR*10000) / 10000,
							EffectiveRatio:  math.Round(rawR*effectiveScale*10000) / 10000,
							AccountVerified: authTok != "",
							SyncedAt:        nowUnix,
						}
					}
				}
			}
		}

		// 拉取 Sub2API 模型广场 (/api/v1/model-plaza) 与账号可用渠道目录 (/api/v1/channels/available)，获取分组下完整模型与单价
		var sub2PlazaRaw, sub2AvailChRaw []byte
		if req, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/v1/model-plaza", nil); err == nil {
			setSub2Headers(req)
			if resp, err := httpClient.Do(req); err == nil {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
				resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					sub2PlazaRaw = b
				}
			}
		}
		if req, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/v1/channels/available", nil); err == nil {
			setSub2Headers(req)
			if resp, err := httpClient.Do(req); err == nil {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
				resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					sub2AvailChRaw = b
				}
			}
		}
		if parsedSub2Cat := parseSub2APICatalogModels(sub2PlazaRaw, sub2AvailChRaw); len(parsedSub2Cat) > 0 {
			catalogModels = parsedSub2Cat
		}

		// 拉取已有 Sub2API Keys（支持分页与多种 page_size 兼容）
		type sub2KeyItem struct {
			ID      int    `json:"id"`
			Name    string `json:"name"`
			Key     string `json:"key"`
			GroupID int    `json:"group_id"`
			Status  string `json:"status"`
			Group   *struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"group"`
		}
		fetchSub2Keys := func() []sub2KeyItem {
			for _, pSize := range []int{50, 100, 20} {
				req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/v1/keys?page=1&page_size=%d", targetConsoleURL, pSize), nil)
				if err != nil {
					continue
				}
				setSub2Headers(req)
				resp, err := httpClient.Do(req)
				if err != nil {
					continue
				}
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
				resp.Body.Close()
				var kRes struct {
					Code int `json:"code"`
					Data struct {
						Items      []sub2KeyItem `json:"items"`
						Total      int           `json:"total"`
						Pages      int           `json:"pages"`
						TotalPages int           `json:"total_pages"`
					} `json:"data"`
				}
				if json.Unmarshal(b, &kRes) == nil && kRes.Code == 0 && kRes.Data.Items != nil {
					allItems := kRes.Data.Items
					totalPages := kRes.Data.TotalPages
					if totalPages <= 0 {
						totalPages = kRes.Data.Pages
					}
					if totalPages <= 0 && kRes.Data.Total > pSize {
						totalPages = (kRes.Data.Total + pSize - 1) / pSize
					}
					for p := 2; p <= totalPages && p <= 5; p++ {
						req2, err2 := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/v1/keys?page=%d&page_size=%d", targetConsoleURL, p, pSize), nil)
						if err2 != nil {
							break
						}
						setSub2Headers(req2)
						if resp2, err2 := httpClient.Do(req2); err2 == nil {
							b2, _ := io.ReadAll(io.LimitReader(resp2.Body, 512*1024))
							resp2.Body.Close()
							var kRes2 struct {
								Code int `json:"code"`
								Data struct {
									Items []sub2KeyItem `json:"items"`
								} `json:"data"`
							}
							if json.Unmarshal(b2, &kRes2) == nil && kRes2.Code == 0 && len(kRes2.Data.Items) > 0 {
								allItems = append(allItems, kRes2.Data.Items...)
							}
						}
					}
					return allItems
				}
			}
			return nil
		}

		existingSub2Keys := fetchSub2Keys()
		for _, kItem := range existingSub2Keys {
			if kItem.Status != "" && kItem.Status != "active" {
				continue
			}
			cleanK := normalizeSkKey(kItem.Key)
			if cleanK == "" {
				continue
			}
			for gName, gInfo := range discoveredGroups {
				if (kItem.GroupID > 0 && kItem.GroupID == gInfo.GroupID) ||
					(kItem.Group != nil && (kItem.Group.ID == gInfo.GroupID || strings.EqualFold(kItem.Group.Name, gName))) ||
					strings.EqualFold(strings.TrimPrefix(kItem.Name, "auto-"), gName) {
					bindKeyToDiscoveredGroup(&gInfo, cleanK, kItem.ID, kItem.Name, false)
					discoveredGroups[gName] = gInfo
				}
			}
		}

		if autoCreateKeys && authTok != "" && len(discoveredGroups) > 0 {
			for gName, gInfo := range discoveredGroups {
				if gInfo.APIKey != "" || gInfo.GroupID <= 0 {
					continue
				}
				createBody, _ := json.Marshal(map[string]any{
					"name":                             "auto-" + gName,
					"group_id":                         gInfo.GroupID,
					"deepseek_tool_injection_enabled": true,
				})
				if req, err := http.NewRequest(http.MethodPost, targetConsoleURL+"/api/v1/keys", bytes.NewReader(createBody)); err == nil {
					setSub2Headers(req)
					if resp, err := httpClient.Do(req); err == nil {
						b, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
						resp.Body.Close()
						var createdRes struct {
							Code int `json:"code"`
							Data struct {
								ID   int    `json:"id"`
								Name string `json:"name"`
								Key  string `json:"key"`
							} `json:"data"`
						}
						if json.Unmarshal(b, &createdRes) == nil && createdRes.Code == 0 {
							if ck := normalizeSkKey(createdRes.Data.Key); ck != "" {
								gInfo.APIKey = ck
								gInfo.TokenID = createdRes.Data.ID
								gInfo.TokenName = createdRes.Data.Name
								gInfo.AutoCreated = true
								discoveredGroups[gName] = gInfo
								createdKeyCount++
							}
						}
					}
				}
			}
		}
	}

	// Step 2B: NewAPI / OneAPI / VoAPI 站点拉取分组、分组倍率与 API Token
	if len(discoveredGroups) == 0 && targetConsoleURL != "" {
		setNewAPIHeaders := func(r *http.Request) {
			r.Header.Set("User-Agent", upstreamBrowserUA)
			r.Header.Set("Content-Type", "application/json")
			if userID != "" {
				r.Header.Set("New-Api-User", userID)
				r.Header.Set("New-API-User", userID)
				r.Header.Set("Veloera-User", userID)
				r.Header.Set("Voapi-User", userID)
			}
			if jwtBearer != "" {
				r.Header.Set("Authorization", "Bearer "+jwtBearer)
			} else if accessToken != "" && !strings.HasPrefix(accessToken, "sk-") {
				if strings.Contains(accessToken, "=") && (strings.Contains(accessToken, "session=") || strings.Contains(accessToken, "token=")) {
					r.Header.Set("Cookie", accessToken)
				} else {
					r.Header.Set("Authorization", "Bearer "+accessToken)
				}
			}
		}

		if !accountAuthVerified && (jwtBearer != "" || (accessToken != "" && !strings.HasPrefix(accessToken, "sk-"))) {
			if selfReq, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/user/self", nil); err == nil {
				setNewAPIHeaders(selfReq)
				if selfResp, err := httpClient.Do(selfReq); err == nil {
					sb, _ := io.ReadAll(io.LimitReader(selfResp.Body, 256*1024))
					selfResp.Body.Close()
					if selfResp.StatusCode >= 200 && selfResp.StatusCode < 300 {
						applyExtractedUserSettings(sb)
						if ok, parsedUID, _, _, _ := extractNewAPILoginQuotaAndUID(sb); ok {
							accountAuthVerified = true
							if parsedUID != "" && userID == "" {
								userID = parsedUID
							}
						}
					}
				}
			}
		}

		// 优先请求严格要求登录态的账号级接口 /api/user/self/groups，再请求携带认证头的 /api/pricing；
		// 严禁在已拿到账号级分组后用公开接口 /api/user/groups 覆盖账号专属倍率！
		selfGroupsFetched := false
		if req, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/user/self/groups", nil); err == nil {
			setNewAPIHeaders(req)
			if resp, err := httpClient.Do(req); err == nil {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
				resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					parsedMap := parseNewAPIGroupsPayload(b)
					if len(parsedMap) > 0 {
						selfGroupsFetched = true
						accountAuthVerified = true
						for gName, gInfo := range parsedMap {
							gInfo.EffectiveRatio = math.Round(gInfo.RawRatio*effectiveScale*10000) / 10000
							gInfo.AccountVerified = true
							gInfo.SyncedAt = nowUnix
							discoveredGroups[gName] = gInfo
						}
					}
				}
			}
		}

		// 仅在已完成账号级身份认证 (accountAuthVerified) 时请求携带认证头的 /api/pricing（TryUserAuth 会返回当前账号专属 group_ratio、usable_group 与 user_group_prices）
		// 若尚未通过认证，严禁拉取未登录的公开级别分组倍率，直接交由 Step 2C 启动内置可视化浏览器登录获取账号级数据！
		if accountAuthVerified {
			if req, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/pricing", nil); err == nil {
				setNewAPIHeaders(req)
				if resp, err := httpClient.Do(req); err == nil {
					b, _ := io.ReadAll(io.LimitReader(resp.Body, 3*1024*1024))
					resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 300 {
						if parsedCat := parseNewAPIPricingCatalog(b); len(parsedCat) > 0 {
							catalogModels = parsedCat
						}
						parsedMap := parseNewAPIGroupsPayload(b)
						for gName, gInfo := range parsedMap {
							existing, exists := discoveredGroups[gName]
							if !exists {
								// 若 /api/user/self/groups 已成功返回该账号可用分组列表，则不再混入无权限的公开分组
								if selfGroupsFetched {
									continue
								}
								gInfo.EffectiveRatio = math.Round(gInfo.RawRatio*effectiveScale*10000) / 10000
								gInfo.AccountVerified = true
								gInfo.SyncedAt = nowUnix
								discoveredGroups[gName] = gInfo
							} else {
								if gInfo.Description != "" && existing.Description == "" {
									existing.Description = gInfo.Description
								}
								// 仅当 /api/user/self/groups 未提供有效倍率时才用 /api/pricing 补充，绝不覆盖账号级专属分组倍率
								if !selfGroupsFetched && gInfo.RawRatio > 0 {
									existing.RawRatio = gInfo.RawRatio
									existing.EffectiveRatio = math.Round(gInfo.RawRatio*effectiveScale*10000) / 10000
								}
								discoveredGroups[gName] = existing
							}
						}
					}
				}
			}
		}

		// 应用账号级 setting.user_group_ratios 专属分组倍率覆盖与 setting.disabled_groups 过滤
		if len(userGroupRatios) > 0 {
			for gName, customR := range userGroupRatios {
				gName = strings.TrimSpace(gName)
				if gName == "" || customR < 0 {
					continue
				}
				if existing, ok := discoveredGroups[gName]; ok {
					existing.RawRatio = math.Round(customR*10000) / 10000
					existing.EffectiveRatio = math.Round(customR*effectiveScale*10000) / 10000
					existing.AccountVerified = true
					discoveredGroups[gName] = existing
				} else {
					discoveredGroups[gName] = model.UpstreamRemoteGroupInfo{
						GroupName:       gName,
						Description:     "账号专属分组倍率",
						RawRatio:        math.Round(customR*10000) / 10000,
						EffectiveRatio:  math.Round(customR*effectiveScale*10000) / 10000,
						AccountVerified: true,
						SyncedAt:        nowUnix,
					}
				}
			}
		}
		if len(disabledGroups) > 0 && len(discoveredGroups) > 1 {
			for _, dg := range disabledGroups {
				delete(discoveredGroups, strings.TrimSpace(dg))
			}
		}
		if userGroup != "" {
			if existing, ok := discoveredGroups[userGroup]; ok {
				existing.AccountVerified = true
				discoveredGroups[userGroup] = existing
			}
		}

		if len(catalogModels) == 0 {
			for _, pubEP := range []string{"/api/pricing", "/api/ratio_config"} {
				if pubReq, err := http.NewRequest(http.MethodGet, targetConsoleURL+pubEP, nil); err == nil {
					pubReq.Header.Set("User-Agent", upstreamBrowserUA)
					if pubResp, err := httpClient.Do(pubReq); err == nil {
						pb, _ := io.ReadAll(io.LimitReader(pubResp.Body, 2*1024*1024))
						pubResp.Body.Close()
						if pubResp.StatusCode >= 200 && pubResp.StatusCode < 300 {
							if parsedCat := parseNewAPIPricingCatalog(pb); len(parsedCat) > 0 {
								catalogModels = parsedCat
								break
							}
						}
					}
				}
			}
		}

		fetchNewAPITokens := func() []parsedUpstreamToken {
			for _, path := range []string{"/api/token/?p=0&size=100", "/api/token/?page=1&size=100", "/api/token/"} {
				req, err := http.NewRequest(http.MethodGet, targetConsoleURL+path, nil)
				if err != nil {
					continue
				}
				setNewAPIHeaders(req)
				resp, err := httpClient.Do(req)
				if err != nil {
					continue
				}
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
				resp.Body.Close()
				if resp.StatusCode < 200 || resp.StatusCode >= 300 {
					continue
				}
				toks := parseNewAPITokensPayload(b)
				if len(toks) > 0 {
					return toks
				}
			}
			return nil
		}

		bindTokensToGroups := func(tokens []parsedUpstreamToken) {
			for _, tok := range tokens {
				tGroup := tok.Group
				if tGroup == "" {
					tGroup = "default"
				}
				// Also match by token name if token.Group was empty (e.g. "auto-<groupName>")
				matchedGroup := ""
				if _, ok := discoveredGroups[tGroup]; ok {
					matchedGroup = tGroup
				} else if strings.HasPrefix(tok.Name, "auto-") {
					cand := strings.TrimPrefix(tok.Name, "auto-")
					if _, ok := discoveredGroups[cand]; ok {
						matchedGroup = cand
					}
				}
				if matchedGroup == "" {
					continue
				}
				gInfo := discoveredGroups[matchedGroup]
				_, existingBoundIDs := matchBoundChannelsForUpstreamKey(gInfo.APIKey)
				_, candBoundIDs := matchBoundChannelsForUpstreamKey(tok.Key)
				if gInfo.APIKey != "" && len(existingBoundIDs) > 0 && len(candBoundIDs) == 0 {
					continue
				}
				fullKey := tok.Key
				if (fullKey == "" || strings.Contains(fullKey, "*")) && tok.ID > 0 && (gInfo.APIKey == "" || len(existingBoundIDs) == 0) {
					if unmasked := fetchNewAPIUnmaskedTokenKey(httpClient, targetConsoleURL, setNewAPIHeaders, tok.ID); unmasked != "" {
						fullKey = unmasked
					}
				}
				if fullKey != "" {
					bindKeyToDiscoveredGroup(&gInfo, fullKey, tok.ID, tok.Name, false)
					discoveredGroups[matchedGroup] = gInfo
				}
			}
		}

		tokens := fetchNewAPITokens()
		bindTokensToGroups(tokens)

		// 自动为尚未生成 API Key 的上游分组创建对应 Token
		if autoCreateKeys && len(discoveredGroups) > 0 {
			groupNames := make([]string, 0, len(discoveredGroups))
			for gName := range discoveredGroups {
				groupNames = append(groupNames, gName)
			}
			sort.Strings(groupNames)

			createdAny := false
			createdGroups := make(map[string]bool)
			for _, gName := range groupNames {
				gInfo := discoveredGroups[gName]
				if gInfo.APIKey != "" {
					continue
				}
				if len(createdGroups) >= 20 {
					break
				}
				payloadBytes, _ := json.Marshal(map[string]any{
					"name":                 truncateNewAPITokenName("auto-"+gName, 28),
					"group":                gName,
					"unlimited_quota":      true,
					"remain_quota":         500000000,
					"expired_time":         -1,
					"model_limits_enabled": false,
					"model_limits":         "",
					"allow_ips":            "",
				})
				req, err := http.NewRequest(http.MethodPost, targetConsoleURL+"/api/token/", bytes.NewReader(payloadBytes))
				if err != nil {
					continue
				}
				setNewAPIHeaders(req)
				resp, err := httpClient.Do(req)
				if err != nil {
					continue
				}
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
				resp.Body.Close()
				var cRes struct {
					Success bool `json:"success"`
				}
				if json.Unmarshal(b, &cRes) == nil && cRes.Success {
					createdAny = true
					createdGroups[gName] = true
					createdKeyCount++
				}
			}

			if createdAny {
				refreshedTokens := fetchNewAPITokens()
				bindTokensToGroups(refreshedTokens)
				for gName := range createdGroups {
					if gInfo, ok := discoveredGroups[gName]; ok && gInfo.APIKey != "" {
						gInfo.AutoCreated = true
						discoveredGroups[gName] = gInfo
					}
				}
			}
		}
	}

	// Step 2C: 若配置了账号凭据但因 Cloudflare 5秒盾 / Turnstile 拦截导致尚未完成【账号级认证】(!accountAuthVerified)，
	// 或未拿到分组 / 仍有分组未配齐 API Key，启动内置可视化浏览器在真实浏览器环境中登录并拉取账号级专属倍率、模型价格与自动生成分组 API Key
	groupsWithKey := 0
	groupsMissingKey := 0
	for _, g := range discoveredGroups {
		if g.APIKey != "" {
			groupsWithKey++
		} else {
			groupsMissingKey++
		}
	}
	hasCredentials := (username != "" && password != "") || (accessToken != "" && !strings.HasPrefix(accessToken, "sk-"))
	if targetConsoleURL != "" && hasCredentials && (!accountAuthVerified || len(discoveredGroups) == 0 || (autoCreateKeys && groupsMissingKey > 0)) {
		wasAccountVerified := accountAuthVerified
		if browserRes, err := probeUpstreamViaSimulatedBrowser(targetConsoleURL, username, password, userID, accessToken, autoCreateKeys); err == nil && browserRes != nil {
			if browserRes.Success {
				accountAuthVerified = true
				if browserRes.Platform != "" {
					platform = browserRes.Platform
				}
			}
			if browserRes.UserID != "" {
				userID = browserRes.UserID
				if consoleKey != "" {
					upstreamConsoleUserIDs.Store(consoleKey, userID)
				}
			}
			newTok := browserRes.SystemAccessToken
			if newTok == "" {
				newTok = browserRes.AccessToken
			}
			if newTok != "" && !strings.HasPrefix(newTok, "sk-") {
				accessToken = newTok
				profile.UpstreamAccessToken = newTok
				if platform == "sub2api" && consoleKey != "" {
					upstreamSub2Tokens.Store(consoleKey, newTok)
				}
				_ = model.SaveUpstreamSourceProfile(cleanKey, profile)
			}
			if browserRes.Balance != nil {
				profile.UpstreamBalance = browserRes.Balance
				profile.UpstreamUpdatedAt = nowUnix
			}
			if browserRes.UsedQuota != nil {
				profile.UpstreamUsedQuota = browserRes.UsedQuota
			}
			if strings.TrimSpace(browserRes.SelfPayload) != "" {
				applyExtractedUserSettings([]byte(browserRes.SelfPayload))
			}
			if strings.TrimSpace(browserRes.PricingPayload) != "" && (len(catalogModels) == 0 || (!wasAccountVerified && browserRes.Success)) {
				if parsedCat := parseNewAPIPricingCatalog([]byte(browserRes.PricingPayload)); len(parsedCat) > 0 {
					catalogModels = parsedCat
				}
			}
			// 若此前仅拿到了未登录公开分组，而模拟浏览器成功登录并拉取了账号级分组，则用账号级分组完全替换公开分组
			if !wasAccountVerified && browserRes.Success && len(browserRes.Groups) > 0 {
				discoveredGroups = make(map[string]model.UpstreamRemoteGroupInfo, len(browserRes.Groups))
			}
			for _, bInfo := range browserRes.Groups {
				gName := strings.TrimSpace(bInfo.GroupName)
				if gName == "" {
					continue
				}
				existing, exists := discoveredGroups[gName]
				if !exists {
					discoveredGroups[gName] = model.UpstreamRemoteGroupInfo{
						GroupID:         bInfo.GroupID,
						GroupName:       gName,
						Description:     strings.TrimSpace(bInfo.Description),
						RawRatio:        math.Round(bInfo.Ratio*10000) / 10000,
						EffectiveRatio:  math.Round(bInfo.Ratio*effectiveScale*10000) / 10000,
						AccountVerified: accountAuthVerified,
						SyncedAt:        nowUnix,
					}
				} else {
					if bInfo.GroupID > 0 {
						existing.GroupID = bInfo.GroupID
					}
					if bInfo.Description != "" && existing.Description == "" {
						existing.Description = strings.TrimSpace(bInfo.Description)
					}
					if bInfo.Ratio > 0 {
						existing.RawRatio = math.Round(bInfo.Ratio*10000) / 10000
						existing.EffectiveRatio = math.Round(bInfo.Ratio*effectiveScale*10000) / 10000
					}
					existing.AccountVerified = accountAuthVerified
					discoveredGroups[gName] = existing
				}
			}
			for _, tk := range browserRes.Tokens {
				cleanK := normalizeSkKey(tk.Key)
				if cleanK == "" {
					continue
				}
				matchedGroup := strings.TrimSpace(tk.Group)
				if matchedGroup == "" && strings.HasPrefix(tk.Name, "auto-") {
					matchedGroup = strings.TrimPrefix(tk.Name, "auto-")
				}
				if matchedGroup == "" && tk.GroupID > 0 {
					for gName, gInfo := range discoveredGroups {
						if gInfo.GroupID == tk.GroupID {
							matchedGroup = gName
							break
						}
					}
				}
				if matchedGroup != "" {
					if gInfo, ok := discoveredGroups[matchedGroup]; ok {
						wasEmpty := gInfo.APIKey == ""
						bindKeyToDiscoveredGroup(&gInfo, cleanK, tk.ID, tk.Name, tk.Created)
						if tk.Created && wasEmpty && gInfo.APIKey != "" {
							createdKeyCount++
						}
						discoveredGroups[matchedGroup] = gInfo
					}
				}
			}

			// 若 Sub2API 通过浏览器刚刚拿到新 JWT Token，补齐模型广场目录并为仍缺 Key 的分组执行保底创建
			if platform == "sub2api" && newTok != "" && !strings.HasPrefix(newTok, "sk-") {
				setSub2NewHeaders := func(r *http.Request) {
					r.Header.Set("User-Agent", upstreamBrowserUA)
					r.Header.Set("Content-Type", "application/json")
					r.Header.Set("Authorization", "Bearer "+newTok)
				}
				if len(catalogModels) == 0 {
					var sub2PlazaRaw, sub2AvailChRaw []byte
					if req, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/v1/model-plaza", nil); err == nil {
						setSub2NewHeaders(req)
						if resp, err := httpClient.Do(req); err == nil {
							b, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
							resp.Body.Close()
							if resp.StatusCode >= 200 && resp.StatusCode < 300 {
								sub2PlazaRaw = b
							}
						}
					}
					if req, err := http.NewRequest(http.MethodGet, targetConsoleURL+"/api/v1/channels/available", nil); err == nil {
						setSub2NewHeaders(req)
						if resp, err := httpClient.Do(req); err == nil {
							b, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
							resp.Body.Close()
							if resp.StatusCode >= 200 && resp.StatusCode < 300 {
								sub2AvailChRaw = b
							}
						}
					}
					if parsedSub2Cat := parseSub2APICatalogModels(sub2PlazaRaw, sub2AvailChRaw); len(parsedSub2Cat) > 0 {
						catalogModels = parsedSub2Cat
					}
				}
				if autoCreateKeys {
					for gName, gInfo := range discoveredGroups {
						if gInfo.APIKey != "" || gInfo.GroupID <= 0 {
							continue
						}
						createBody, _ := json.Marshal(map[string]any{
							"name":                             "auto-" + gName,
							"group_id":                         gInfo.GroupID,
							"deepseek_tool_injection_enabled": true,
						})
						if req, err := http.NewRequest(http.MethodPost, targetConsoleURL+"/api/v1/keys", bytes.NewReader(createBody)); err == nil {
							setSub2NewHeaders(req)
							if resp, err := httpClient.Do(req); err == nil {
								b, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
								resp.Body.Close()
								var createdRes struct {
									Code int `json:"code"`
									Data struct {
										ID   int    `json:"id"`
										Name string `json:"name"`
										Key  string `json:"key"`
									} `json:"data"`
								}
								if json.Unmarshal(b, &createdRes) == nil && createdRes.Code == 0 {
									if ck := normalizeSkKey(createdRes.Data.Key); ck != "" {
										gInfo.APIKey = ck
										gInfo.TokenID = createdRes.Data.ID
										gInfo.TokenName = createdRes.Data.Name
										gInfo.AutoCreated = true
										discoveredGroups[gName] = gInfo
										createdKeyCount++
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// Step 3: 若因 Cloudflare 盾无法实时拉取控制台分组列表，回退继承历史真实上游分组快照或从真实上游倍率表还原（严禁把本地用户渠道分组冒充为上游分组！）
	if len(discoveredGroups) == 0 {
		for _, oldG := range profile.UpstreamGroups {
			cleanGName := strings.TrimSpace(oldG.GroupName)
			if cleanGName == "" || oldG.Description == "本地已绑定渠道分组" || isKnownLocalUserGroupName(cleanGName) {
				continue
			}
			discoveredGroups[cleanGName] = oldG
		}
		if len(discoveredGroups) == 0 && len(profile.GroupCostRatios) > 0 {
			for gName, rVal := range profile.GroupCostRatios {
				gName = strings.TrimSpace(gName)
				if gName == "" || strings.HasPrefix(gName, "ch#") || isKnownLocalUserGroupName(gName) {
					continue
				}
				costR := rVal
				if costR <= 0 && profile.DefaultCostRatio > 0 {
					costR = profile.DefaultCostRatio
				}
				rawR := costR
				if effectiveScale > 0 && effectiveScale < 1 && costR > 0 {
					rawR = math.Round((costR/effectiveScale)*10000) / 10000
				}
				discoveredGroups[gName] = model.UpstreamRemoteGroupInfo{
					GroupName:      gName,
					RawRatio:       rawR,
					EffectiveRatio: costR,
					SyncedAt:       nowUnix,
				}
			}
		}
		if len(discoveredGroups) == 0 && len(siteChannels) > 0 {
			costR := profile.DefaultCostRatio
			var defKey string
			for _, sc := range siteChannels {
				if costR <= 0 && sc.ChannelRatio > 0 {
					costR = sc.ChannelRatio
				}
				if defKey == "" && strings.HasPrefix(sc.Key, "sk-") {
					defKey = sc.Key
				}
			}
			if costR <= 0 {
				costR = 1.0
			}
			rawR := costR
			if effectiveScale > 0 && effectiveScale < 1 && costR > 0 {
				rawR = math.Round((costR/effectiveScale)*10000) / 10000
			}
			discoveredGroups["default"] = model.UpstreamRemoteGroupInfo{
				GroupName:      "default",
				Description:    "上游默认分组",
				RawRatio:       rawR,
				EffectiveRatio: costR,
				APIKey:         defKey,
				SyncedAt:       nowUnix,
			}
		}
	}

	// Step 4: 对比历史快照，检测分组倍率变化并生成提醒，并补齐历史/本地对应渠道 Key 后拉取各分组模型与详细定价
	prevByGroup := make(map[string]model.UpstreamRemoteGroupInfo, len(profile.UpstreamGroups))
	for _, oldG := range profile.UpstreamGroups {
		if oldG.Description == "本地已绑定渠道分组" || isKnownLocalUserGroupName(oldG.GroupName) {
			continue
		}
		prevByGroup[oldG.GroupName] = oldG
	}

	for gName, gInfo := range discoveredGroups {
		gInfo.EffectiveRatio = math.Round(gInfo.RawRatio*effectiveScale*10000) / 10000
		if prev, ok := prevByGroup[gName]; ok {
			if gInfo.GroupID <= 0 && prev.GroupID > 0 {
				gInfo.GroupID = prev.GroupID
			}
			if gInfo.Description == "" && prev.Description != "" && prev.Description != "本地已绑定渠道分组" {
				gInfo.Description = prev.Description
			}
			if prev.APIKey != "" {
				bindKeyToDiscoveredGroup(&gInfo, prev.APIKey, prev.TokenID, prev.TokenName, false)
			}
		}
		if gInfo.APIKey == "" && len(siteChannels) > 0 {
			lowerG := strings.ToLower(strings.TrimSpace(gName))
			// 优先通过渠道名称中的显式分组标识匹配（例如 "xxx-按次(opus4.6)"）
			for _, sc := range siteChannels {
				if !strings.HasPrefix(sc.Key, "sk-") {
					continue
				}
				lowerChName := strings.ToLower(sc.Name)
				if strings.Contains(lowerChName, "("+lowerG+")") || strings.Contains(lowerChName, "（"+lowerG+"）") || strings.Contains(lowerChName, "["+lowerG+"]") {
					bindKeyToDiscoveredGroup(&gInfo, sc.Key, 0, "", false)
					break
				}
			}
			// 其次通过渠道倍率与上游分组倍率严格一致匹配（例如渠道 429 ratio=0.05 匹配 GPT福利组 0.05x）
			if gInfo.APIKey == "" && gInfo.RawRatio > 0 {
				var ratioMatchedKey string
				matchCount := 0
				for _, sc := range siteChannels {
					if !strings.HasPrefix(sc.Key, "sk-") || sc.ChannelRatio <= 0 {
						continue
					}
					if math.Abs(sc.ChannelRatio-gInfo.RawRatio) < 1e-4 || math.Abs(sc.ChannelRatio-gInfo.EffectiveRatio) < 1e-4 {
						if ratioMatchedKey == "" {
							ratioMatchedKey = sc.Key
						}
						if ratioMatchedKey == sc.Key {
							matchCount++
						}
					}
				}
				if ratioMatchedKey != "" && matchCount > 0 {
					bindKeyToDiscoveredGroup(&gInfo, ratioMatchedKey, 0, "", false)
				}
			}
		}
		if accountAuthVerified || strings.HasPrefix(gInfo.APIKey, "sk-") {
			gInfo.AccountVerified = true
		}
		discoveredGroups[gName] = gInfo
	}

	apiOrigins := []string{strings.TrimRight(displayURL, "/")}
	if targetConsoleURL != "" && targetConsoleURL != apiOrigins[0] {
		apiOrigins = append(apiOrigins, strings.TrimRight(targetConsoleURL, "/"))
	}

	// Step 4B: 对尚未绑定到任何上游分组的本地渠道 sk- Key，直接探测 /api/log/token?key=sk-... 精确识别其所属上游分组与真实 group_ratio
	boundChSet := make(map[int]bool)
	for _, gInfo := range discoveredGroups {
		for _, cid := range gInfo.BoundChannelIDs {
			boundChSet[cid] = true
		}
		if gInfo.APIKey != "" {
			if cids, ok := boundChannelsByKey[gInfo.APIKey]; ok {
				for _, cid := range cids {
					boundChSet[cid] = true
				}
			}
		}
	}
	probedLocalKeys := make(map[string]bool)
	for _, sc := range siteChannels {
		if boundChSet[sc.ID] || !strings.HasPrefix(sc.Key, "sk-") || probedLocalKeys[sc.Key] {
			continue
		}
		probedLocalKeys[sc.Key] = true
		for _, origin := range apiOrigins {
			logURL := fmt.Sprintf("%s/api/log/token?key=%s", origin, url.QueryEscape(sc.Key))
			reqLog, err := http.NewRequest(http.MethodGet, logURL, nil)
			if err != nil {
				continue
			}
			reqLog.Header.Set("Authorization", "Bearer "+sc.Key)
			reqLog.Header.Set("User-Agent", upstreamBrowserUA)
			resp, err := httpClient.Do(reqLog)
			if err != nil {
				continue
			}
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
			resp.Body.Close()
			var tokenLogRes struct {
				Success bool `json:"success"`
				Data    []struct {
					Type      int    `json:"type"`
					TokenID   int    `json:"token_id"`
					TokenName string `json:"token_name"`
					Group     string `json:"group"`
					Other     string `json:"other"`
				} `json:"data"`
			}
			if json.Unmarshal(b, &tokenLogRes) != nil || len(tokenLogRes.Data) == 0 {
				continue
			}
			matchedFromLog := false
			for _, row := range tokenLogRes.Data {
				if row.Type != 2 && row.Type != 0 {
					continue
				}
				var otherMap map[string]any
				_ = json.Unmarshal([]byte(row.Other), &otherMap)
				gr, _ := otherMap["group_ratio"].(float64)
				ugr, hasUgr := otherMap["user_group_ratio"].(float64)
				effR := gr
				if hasUgr && ugr > 0 {
					if effR > 0 {
						effR = effR * ugr
					} else {
						effR = ugr
					}
				}
				upGrp := strings.TrimSpace(row.Group)
				if upGrp == "" && effR > 0 {
					for gName, gInfo := range discoveredGroups {
						if math.Abs(gInfo.RawRatio-effR) < 1e-4 {
							upGrp = gName
							break
						}
					}
				}
				if upGrp != "" {
					gInfo, exists := discoveredGroups[upGrp]
					if !exists {
						rawR := effR
						if rawR <= 0 {
							rawR = 1.0
						}
						gInfo = model.UpstreamRemoteGroupInfo{
							GroupName:       upGrp,
							RawRatio:        math.Round(rawR*10000) / 10000,
							EffectiveRatio:  math.Round(rawR*effectiveScale*10000) / 10000,
							AccountVerified: true,
							SyncedAt:        nowUnix,
						}
					} else if effR > 0 && gInfo.RawRatio <= 0 {
						gInfo.RawRatio = math.Round(effR*10000) / 10000
						gInfo.EffectiveRatio = math.Round(effR*effectiveScale*10000) / 10000
					}
					bindKeyToDiscoveredGroup(&gInfo, sc.Key, row.TokenID, row.TokenName, false)
					gInfo.AccountVerified = true
					discoveredGroups[upGrp] = gInfo
					matchedFromLog = true
					break
				}
			}
			if matchedFromLog {
				break
			}
		}
	}

	v1ModelsByGroup := fetchUpstreamGroupV1ModelsMap(apiOrigins, discoveredGroups)
	populateUpstreamGroupsModelsAndPricing(
		discoveredGroups,
		catalogModels,
		v1ModelsByGroup,
		userModelPrices,
		userModelPriceRules,
		profile,
		localGroupModels,
		effectiveScale,
	)

	existingAlerts := make([]model.UpstreamRatioChangeAlert, 0, len(profile.RatioChangeAlerts))
	for _, a := range profile.RatioChangeAlerts {
		if !a.Acknowledged {
			existingAlerts = append(existingAlerts, a)
		}
	}

	finalGroups := make([]model.UpstreamRemoteGroupInfo, 0, len(discoveredGroups))
	for gName, gInfo := range discoveredGroups {
		gInfo.EffectiveRatio = math.Round(gInfo.RawRatio*effectiveScale*10000) / 10000
		if prev, ok := prevByGroup[gName]; ok {
			if len(gInfo.Models) == 0 && len(prev.Models) > 0 {
				gInfo.Models = prev.Models
				gInfo.ModelCount = len(prev.Models)
			}
			if prev.RawRatio > 0 && gInfo.RawRatio > 0 && math.Abs(prev.RawRatio-gInfo.RawRatio) > 1e-4 {
				oldR := prev.RawRatio
				gInfo.PreviousRatio = &oldR
				gInfo.RatioChangedAt = nowUnix
				alert := model.UpstreamRatioChangeAlert{
					ID:                fmt.Sprintf("%s::%s::%d", cleanKey, gName, nowUnix),
					BaseURL:           displayURL,
					GroupName:         gName,
					OldRawRatio:       prev.RawRatio,
					NewRawRatio:       gInfo.RawRatio,
					OldEffRatio:       prev.EffectiveRatio,
					NewEffRatio:       gInfo.EffectiveRatio,
					OldRatio:          prev.RawRatio,
					NewRatio:          gInfo.RawRatio,
					OldEffectiveRatio: prev.EffectiveRatio,
					NewEffectiveRatio: gInfo.EffectiveRatio,
					DetectedAt:        nowUnix,
					Acknowledged:      false,
				}
				newAlerts = append(newAlerts, alert)
				// Replace any older unacknowledged alert for the same group
				filtered := make([]model.UpstreamRatioChangeAlert, 0, len(existingAlerts)+1)
				for _, ea := range existingAlerts {
					if ea.GroupName != gName {
						filtered = append(filtered, ea)
					}
				}
				existingAlerts = append(filtered, alert)
			} else if prev.PreviousRatio != nil {
				gInfo.PreviousRatio = prev.PreviousRatio
				gInfo.RatioChangedAt = prev.RatioChangedAt
			}
		}
		if gInfo.APIKey != "" {
			if chIDs, ok := boundChannelsByKey[gInfo.APIKey]; ok {
				gInfo.BoundChannelIDs = appendUniqueChannelIDs(gInfo.BoundChannelIDs, chIDs)
			}
		}
		finalGroups = append(finalGroups, gInfo)
	}

	sort.Slice(finalGroups, func(i, j int) bool {
		if (finalGroups[i].APIKey != "") != (finalGroups[j].APIKey != "") {
			return finalGroups[i].APIKey != ""
		}
		if finalGroups[i].RawRatio != finalGroups[j].RawRatio {
			return finalGroups[i].RawRatio < finalGroups[j].RawRatio
		}
		return finalGroups[i].GroupName < finalGroups[j].GroupName
	})

	profile.UpstreamGroups = finalGroups
	profile.RatioChangeAlerts = existingAlerts
	// 同步将最新获取的上游各分组有效倍率更新至 GroupCostRatios，防止残留历史旧倍率导致成本核算偏差
	if profile.GroupCostRatios == nil {
		profile.GroupCostRatios = make(map[string]float64)
	}
	for _, g := range finalGroups {
		if g.EffectiveRatio > 0 {
			profile.GroupCostRatios[g.GroupName] = g.EffectiveRatio
		}
	}
	// 清理已不存在的本地渠道历史残留 ch#<id>- 脏键
	for k := range profile.GroupCostRatios {
		if strings.HasPrefix(k, "ch#") {
			rest := strings.TrimPrefix(k, "ch#")
			if dashIdx := strings.IndexByte(rest, '-'); dashIdx > 0 {
				if cid, err := strconv.Atoi(rest[:dashIdx]); err == nil {
					if _, exists := siteChByID[cid]; !exists {
						delete(profile.GroupCostRatios, k)
					}
				}
			}
		}
	}
	// 将已绑定渠道对应的本地分组、ch# 键、渠道 channel_ratio 与模型规则联动修正为最新上游分组倍率與有效单价
	channelRatioUpdated := false
	boundEffRatios := make(map[float64]bool)
	for _, g := range finalGroups {
		if g.EffectiveRatio > 0 && len(g.BoundChannelIDs) > 0 {
			boundEffRatios[g.EffectiveRatio] = true
			boundLocalGroups := make(map[string]bool)
			for _, chID := range g.BoundChannelIDs {
				for k := range profile.GroupCostRatios {
					if strings.HasPrefix(k, fmt.Sprintf("ch#%d-", chID)) {
						profile.GroupCostRatios[k] = g.EffectiveRatio
					}
				}
				if sc, ok := siteChByID[chID]; ok {
					for _, lg := range strings.Split(sc.Group, ",") {
						lg = strings.TrimSpace(lg)
						if lg != "" {
							profile.GroupCostRatios[lg] = g.EffectiveRatio
							boundLocalGroups[lg] = true
						}
					}
				}
				if profile.ChannelCostRatios == nil || profile.ChannelCostRatios[chID] <= 0 {
					_ = model.DB.Model(&model.Channel{}).Where("id = ?", chID).Update("channel_ratio", g.EffectiveRatio).Error
					channelRatioUpdated = true
				}
			}
			// 同步修正绑定分组下的 ModelCostRules（防止因历史不同分组倍率如 0.15x 残留导致 per_token / ratio 识别偏差）
			if len(profile.ModelCostRules) > 0 && len(g.Models) > 0 {
				modelPricingByLower := make(map[string]model.UpstreamRemoteModelPricing, len(g.Models))
				for _, m := range g.Models {
					modelPricingByLower[strings.ToLower(strings.TrimSpace(m.ModelName))] = m
				}
				for ri := range profile.ModelCostRules {
					rule := &profile.ModelCostRules[ri]
					rg := strings.TrimSpace(rule.Group)
					if rg != "" && rg != "*" && rg != g.GroupName && !boundLocalGroups[rg] {
						continue
					}
					switch rule.Mode {
					case "ratio":
						rule.CostRatio = g.EffectiveRatio
					case "per_token":
						if len(rule.Models) > 0 {
							var firstIn, firstOut float64
							allMatched := true
							for mi, mName := range rule.Models {
								mp, ok := modelPricingByLower[strings.ToLower(strings.TrimSpace(mName))]
								if !ok || mp.QuotaType != 0 || mp.EffectiveInputPrice == nil || *mp.EffectiveInputPrice <= 0 {
									allMatched = false
									break
								}
								inVal := *mp.EffectiveInputPrice
								outVal := 0.0
								if mp.EffectiveOutputPrice != nil {
									outVal = *mp.EffectiveOutputPrice
								}
								if mi == 0 {
									firstIn = inVal
									firstOut = outVal
								} else if math.Abs(firstIn-inVal) > 1e-5 || math.Abs(firstOut-outVal) > 1e-5 {
									allMatched = false
									break
								}
							}
							if allMatched && firstIn > 0 {
								rule.InputPrice = firstIn
								rule.OutputPrice = firstOut
								rule.CostRatio = g.EffectiveRatio
							}
						}
					}
				}
			}
		}
	}
	if len(boundEffRatios) == 1 {
		for r := range boundEffRatios {
			profile.DefaultCostRatio = r
		}
	}
	if channelRatioUpdated {
		model.InitChannelCache()
	}
	if platform == "newapi" || platform == "sub2api" {
		profile.UpstreamPlatform = platform
	}
	if userID != "" {
		profile.UpstreamUserID = userID
	}

	withKeyCount := 0
	for _, g := range finalGroups {
		if g.APIKey != "" {
			withKeyCount++
		}
	}
	syncMsg = fmt.Sprintf("同步成功：共获取 %d 个分组（%d 个已配齐 API Key，本次新生成 %d 个 Key）", len(finalGroups), withKeyCount, createdKeyCount)
	if len(newAlerts) > 0 {
		syncMsg += fmt.Sprintf("，⚠️ 检测到 %d 个分组倍率发生变化！", len(newAlerts))
	}

	return finalGroups, newAlerts, createdKeyCount, profile, syncMsg
}

// SyncUpstreamSourceGroupsAndKeys 实时拉取指定域名下的所有上游分组、分组倍率，并自动生成缺失的分组 API Key (POST /api/channel/sources/sync_groups)
func SyncUpstreamSourceGroupsAndKeys(c *gin.Context) {
	var req SyncUpstreamGroupsRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.BaseURL) == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	autoCreate := true
	if req.AutoCreateKeys != nil {
		autoCreate = *req.AutoCreateKeys
	}

	cleanKey, displayURL := normalizeSourceURL(req.BaseURL)
	savedProfiles := loadUpstreamSourceCostProfiles()
	targetSiteKey := model.ExtractCanonicalSiteKey(cleanKey, savedProfiles[cleanKey].DashboardURL)
	if targetSiteKey == "" {
		targetSiteKey = cleanKey
	}

	profile := savedProfiles[cleanKey]
	for sibKey, sib := range savedProfiles {
		if sibKey == cleanKey {
			continue
		}
		if model.ExtractCanonicalSiteKey(sibKey, sib.DashboardURL) == targetSiteKey {
			if profile.DashboardURL == "" && sib.DashboardURL != "" {
				profile.DashboardURL = sib.DashboardURL
			}
			if profile.UpstreamUsername == "" && sib.UpstreamUsername != "" {
				profile.UpstreamUsername = sib.UpstreamUsername
			}
			if profile.UpstreamPassword == "" && sib.UpstreamPassword != "" {
				profile.UpstreamPassword = sib.UpstreamPassword
			}
			if profile.UpstreamUserID == "" && sib.UpstreamUserID != "" {
				profile.UpstreamUserID = sib.UpstreamUserID
			}
			if (profile.UpstreamAccessToken == "" || strings.HasPrefix(profile.UpstreamAccessToken, "sk-")) && sib.UpstreamAccessToken != "" && !strings.HasPrefix(sib.UpstreamAccessToken, "sk-") {
				profile.UpstreamAccessToken = sib.UpstreamAccessToken
			}
			if profile.UpstreamRefreshToken == "" && sib.UpstreamRefreshToken != "" {
				profile.UpstreamRefreshToken = sib.UpstreamRefreshToken
			}
			if profile.UpstreamPlatform == "" && sib.UpstreamPlatform != "" {
				profile.UpstreamPlatform = sib.UpstreamPlatform
			}
			if (profile.CostDiscountScale <= 0 || profile.CostDiscountScale == 1.0) && sib.CostDiscountScale > 0 && sib.CostDiscountScale != 1.0 {
				profile.CostDiscountScale = sib.CostDiscountScale
			}
			if len(profile.UpstreamGroups) == 0 && len(sib.UpstreamGroups) > 0 {
				profile.UpstreamGroups = sib.UpstreamGroups
			}
			if len(profile.RatioChangeAlerts) == 0 && len(sib.RatioChangeAlerts) > 0 {
				profile.RatioChangeAlerts = sib.RatioChangeAlerts
			}
		}
	}

	allChs, _ := model.GetAllChannels(0, 0, true, false)
	groups, newAlerts, createdCount, updatedProf, syncMsg := syncSingleUpstreamSourceGroupsCore(
		cleanKey,
		displayURL,
		profile,
		allChs,
		autoCreate,
	)

	updateUpstreamSourceCostProfilesAtomic(func(fresh map[string]SourceCostProfile) []string {
		dirty := []string{cleanKey}
		latest := fresh[cleanKey]
		latest.BaseURL = cleanKey
		if updatedProf.DashboardURL != "" {
			latest.DashboardURL = updatedProf.DashboardURL
		}
		if updatedProf.UpstreamUsername != "" {
			latest.UpstreamUsername = updatedProf.UpstreamUsername
		}
		if updatedProf.UpstreamPassword != "" {
			latest.UpstreamPassword = updatedProf.UpstreamPassword
		}
		if updatedProf.UpstreamUserID != "" {
			latest.UpstreamUserID = updatedProf.UpstreamUserID
		}
		if updatedProf.UpstreamAccessToken != "" {
			latest.UpstreamAccessToken = updatedProf.UpstreamAccessToken
		}
		if updatedProf.UpstreamRefreshToken != "" {
			latest.UpstreamRefreshToken = updatedProf.UpstreamRefreshToken
		}
		if updatedProf.UpstreamPlatform != "" {
			latest.UpstreamPlatform = updatedProf.UpstreamPlatform
		}
		if updatedProf.CostDiscountScale > 0 {
			latest.CostDiscountScale = updatedProf.CostDiscountScale
		}
		if updatedProf.UpstreamBalance != nil {
			latest.UpstreamBalance = updatedProf.UpstreamBalance
			latest.UpstreamUpdatedAt = updatedProf.UpstreamUpdatedAt
		}
		if updatedProf.UpstreamUsedQuota != nil {
			latest.UpstreamUsedQuota = updatedProf.UpstreamUsedQuota
		}
		latest.UpstreamGroups = updatedProf.UpstreamGroups
		latest.RatioChangeAlerts = updatedProf.RatioChangeAlerts
		if updatedProf.DefaultCostRatio > 0 {
			latest.DefaultCostRatio = updatedProf.DefaultCostRatio
		}
		if len(updatedProf.GroupCostRatios) > 0 {
			latest.GroupCostRatios = updatedProf.GroupCostRatios
		}
		if len(updatedProf.ModelCostRules) > 0 {
			latest.ModelCostRules = updatedProf.ModelCostRules
		}
		fresh[cleanKey] = latest

		for sibKey, sib := range fresh {
			if sibKey == cleanKey {
				continue
			}
			if model.ExtractCanonicalSiteKey(sibKey, sib.DashboardURL) == targetSiteKey {
				sib.UpstreamGroups = updatedProf.UpstreamGroups
				sib.RatioChangeAlerts = updatedProf.RatioChangeAlerts
				if updatedProf.DefaultCostRatio > 0 {
					sib.DefaultCostRatio = updatedProf.DefaultCostRatio
				}
				if len(updatedProf.GroupCostRatios) > 0 {
					sib.GroupCostRatios = updatedProf.GroupCostRatios
				}
				if len(updatedProf.ModelCostRules) > 0 {
					sib.ModelCostRules = updatedProf.ModelCostRules
				}
				if updatedProf.UpstreamPlatform != "" {
					sib.UpstreamPlatform = updatedProf.UpstreamPlatform
				}
				if updatedProf.UpstreamAccessToken != "" && !strings.HasPrefix(updatedProf.UpstreamAccessToken, "sk-") {
					sib.UpstreamAccessToken = updatedProf.UpstreamAccessToken
				}
				if updatedProf.UpstreamRefreshToken != "" {
					sib.UpstreamRefreshToken = updatedProf.UpstreamRefreshToken
				}
				if updatedProf.UpstreamBalance != nil {
					sib.UpstreamBalance = updatedProf.UpstreamBalance
					sib.UpstreamUpdatedAt = updatedProf.UpstreamUpdatedAt
				}
				fresh[sibKey] = sib
				dirty = append(dirty, sibKey)
			}
		}
		return dirty
	})

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": syncMsg,
		"data": gin.H{
			"base_url":            cleanKey,
			"display_base_url":    displayURL,
			"cost_discount_scale": updatedProf.CostDiscountScale,
			"upstream_groups":     groups,
			"groups":              groups,
			"ratio_change_alerts": updatedProf.RatioChangeAlerts,
			"alerts":              updatedProf.RatioChangeAlerts,
			"new_alerts":          newAlerts,
			"created_key_count":   createdCount,
			"created_keys_count":  createdCount,
			"synced_at":           time.Now().Unix(),
		},
	})
}

var upstreamGroupBatchSyncMu sync.Mutex

// SyncAllUpstreamSourceGroupsAndRatios 批量拉取所有外部上游站点的分组列表与分组倍率，自动生成缺失分组 Key 并检测分组倍率变化
func SyncAllUpstreamSourceGroupsAndRatios(autoCreateKeys bool) (total int, synced int, newAlertsCount int, createdKeysTotal int) {
	if !upstreamGroupBatchSyncMu.TryLock() {
		return 0, 0, 0, 0
	}
	defer upstreamGroupBatchSyncMu.Unlock()

	allChs, err := model.GetAllChannels(0, 0, true, false)
	if err != nil {
		return 0, 0, 0, 0
	}

	savedProfiles := loadUpstreamSourceCostProfiles()
	type groupSyncTarget struct {
		siteKey         string
		cleanKey        string
		displayURL      string
		memberCleanKeys []string
		hasEnabled      bool
	}
	targetsMap := make(map[string]*groupSyncTarget)
	for _, ch := range allChs {
		if ch == nil {
			continue
		}
		cleanKey, displayURL := normalizeSourceURL(ch.GetBaseURL())
		if isInternalOrOfficialSourceURL(cleanKey, savedProfiles[cleanKey].UpstreamPlatform) {
			continue
		}
		siteKey := model.ExtractCanonicalSiteKey(cleanKey, savedProfiles[cleanKey].DashboardURL)
		if siteKey == "" {
			siteKey = cleanKey
		}
		t, ok := targetsMap[siteKey]
		if !ok {
			t = &groupSyncTarget{
				siteKey:         siteKey,
				cleanKey:        cleanKey,
				displayURL:      displayURL,
				memberCleanKeys: []string{cleanKey},
			}
			targetsMap[siteKey] = t
		} else {
			hasKey := false
			for _, mk := range t.memberCleanKeys {
				if mk == cleanKey {
					hasKey = true
					break
				}
			}
			if !hasKey {
				t.memberCleanKeys = append(t.memberCleanKeys, cleanKey)
			}
			if !t.hasEnabled && ch.Status == 1 {
				t.cleanKey = cleanKey
				t.displayURL = displayURL
			}
		}
		if ch.Status == 1 {
			t.hasEnabled = true
		}
	}

	// 同时纳入已保存在 upstream_sources 表中的所有外部上游站点
	for cleanKey, prof := range savedProfiles {
		cleanKey = strings.TrimRight(strings.ToLower(strings.TrimSpace(cleanKey)), "/")
		if cleanKey == "" || cleanKey == "default" || isInternalOrOfficialSourceURL(cleanKey, prof.UpstreamPlatform) {
			continue
		}
		siteKey := model.ExtractCanonicalSiteKey(cleanKey, prof.DashboardURL)
		if siteKey == "" {
			siteKey = cleanKey
		}
		t, ok := targetsMap[siteKey]
		if !ok {
			targetsMap[siteKey] = &groupSyncTarget{
				siteKey:         siteKey,
				cleanKey:        cleanKey,
				displayURL:      cleanKey,
				memberCleanKeys: []string{cleanKey},
			}
		} else {
			hasKey := false
			for _, mk := range t.memberCleanKeys {
				if mk == cleanKey {
					hasKey = true
					break
				}
			}
			if !hasKey {
				t.memberCleanKeys = append(t.memberCleanKeys, cleanKey)
			}
		}
	}

	targets := make([]*groupSyncTarget, 0, len(targetsMap))
	for _, t := range targetsMap {
		targets = append(targets, t)
	}
	total = len(targets)
	if total == 0 {
		return 0, 0, 0, 0
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	var resMu sync.Mutex

	for _, tgt := range targets {
		wg.Add(1)
		go func(t *groupSyncTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			resMu.Lock()
			prof := savedProfiles[t.cleanKey]
			for _, mk := range t.memberCleanKeys {
				if sib, ok := savedProfiles[mk]; ok {
					if prof.DashboardURL == "" && sib.DashboardURL != "" {
						prof.DashboardURL = sib.DashboardURL
					}
					if prof.UpstreamUsername == "" && sib.UpstreamUsername != "" {
						prof.UpstreamUsername = sib.UpstreamUsername
					}
					if prof.UpstreamPassword == "" && sib.UpstreamPassword != "" {
						prof.UpstreamPassword = sib.UpstreamPassword
					}
					if prof.UpstreamUserID == "" && sib.UpstreamUserID != "" {
						prof.UpstreamUserID = sib.UpstreamUserID
					}
					if (prof.UpstreamAccessToken == "" || strings.HasPrefix(prof.UpstreamAccessToken, "sk-")) && sib.UpstreamAccessToken != "" && !strings.HasPrefix(sib.UpstreamAccessToken, "sk-") {
						prof.UpstreamAccessToken = sib.UpstreamAccessToken
					}
					if prof.UpstreamRefreshToken == "" && sib.UpstreamRefreshToken != "" {
						prof.UpstreamRefreshToken = sib.UpstreamRefreshToken
					}
					if prof.UpstreamPlatform == "" && sib.UpstreamPlatform != "" {
						prof.UpstreamPlatform = sib.UpstreamPlatform
					}
					if (prof.CostDiscountScale <= 0 || prof.CostDiscountScale == 1.0) && sib.CostDiscountScale > 0 && sib.CostDiscountScale != 1.0 {
						prof.CostDiscountScale = sib.CostDiscountScale
					}
					if len(prof.UpstreamGroups) == 0 && len(sib.UpstreamGroups) > 0 {
						prof.UpstreamGroups = sib.UpstreamGroups
					}
					if len(prof.RatioChangeAlerts) == 0 && len(sib.RatioChangeAlerts) > 0 {
						prof.RatioChangeAlerts = sib.RatioChangeAlerts
					}
				}
			}
			resMu.Unlock()

			groups, newAlerts, createdCnt, updatedProf, _ := syncSingleUpstreamSourceGroupsCore(
				t.cleanKey,
				t.displayURL,
				prof,
				allChs,
				autoCreateKeys,
			)

			if len(groups) > 0 {
				updateUpstreamSourceCostProfilesAtomic(func(fresh map[string]SourceCostProfile) []string {
					dirty := make([]string, 0, len(t.memberCleanKeys))
					for _, mk := range t.memberCleanKeys {
						sib := fresh[mk]
						sib.BaseURL = mk
						sib.UpstreamGroups = updatedProf.UpstreamGroups
						sib.RatioChangeAlerts = updatedProf.RatioChangeAlerts
						if updatedProf.DefaultCostRatio > 0 {
							sib.DefaultCostRatio = updatedProf.DefaultCostRatio
						}
						if len(updatedProf.GroupCostRatios) > 0 {
							sib.GroupCostRatios = updatedProf.GroupCostRatios
						}
						if len(updatedProf.ModelCostRules) > 0 {
							sib.ModelCostRules = updatedProf.ModelCostRules
						}
						if updatedProf.UpstreamPlatform != "" {
							sib.UpstreamPlatform = updatedProf.UpstreamPlatform
						}
						if updatedProf.UpstreamUserID != "" && sib.UpstreamUserID == "" {
							sib.UpstreamUserID = updatedProf.UpstreamUserID
						}
						if updatedProf.UpstreamAccessToken != "" && !strings.HasPrefix(updatedProf.UpstreamAccessToken, "sk-") {
							sib.UpstreamAccessToken = updatedProf.UpstreamAccessToken
						}
						if updatedProf.UpstreamRefreshToken != "" {
							sib.UpstreamRefreshToken = updatedProf.UpstreamRefreshToken
						}
						if updatedProf.UpstreamBalance != nil {
							sib.UpstreamBalance = updatedProf.UpstreamBalance
							sib.UpstreamUpdatedAt = updatedProf.UpstreamUpdatedAt
						}
						if updatedProf.UpstreamUsedQuota != nil {
							sib.UpstreamUsedQuota = updatedProf.UpstreamUsedQuota
						}
						fresh[mk] = sib
						dirty = append(dirty, mk)
					}
					return dirty
				})
				resMu.Lock()
				synced++
				newAlertsCount += len(newAlerts)
				createdKeysTotal += createdCnt
				resMu.Unlock()
			}
		}(tgt)
	}
	wg.Wait()

	return total, synced, newAlertsCount, createdKeysTotal
}

// SyncAllUpstreamSourceGroupsHandler 手动触发全量站点分组倍率拉取与变化检测 (POST /api/channel/sources/sync_all_groups)
func SyncAllUpstreamSourceGroupsHandler(c *gin.Context) {
	autoCreate, _ := strconv.ParseBool(c.DefaultQuery("auto_create_keys", "true"))
	total, synced, newAlerts, createdKeys := SyncAllUpstreamSourceGroupsAndRatios(autoCreate)
	msg := fmt.Sprintf("已完成 %d/%d 个站点分组拉取（新生成 %d 个 Key）", synced, total, createdKeys)
	if newAlerts > 0 {
		msg += fmt.Sprintf("，⚠️ 检测到 %d 处分组倍率变化！", newAlerts)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": msg,
		"data": gin.H{
			"total":        total,
			"synced":       synced,
			"new_alerts":   newAlerts,
			"created_keys": createdKeys,
		},
	})
}

// AckUpstreamRatioChangeAlerts 确认/消除上游分组倍率变动提醒，可选一键同步新倍率至本地分组成本倍率 (POST /api/channel/sources/ack_ratio_alerts)
func AckUpstreamRatioChangeAlerts(c *gin.Context) {
	var req AckRatioChangeAlertRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	cleanKey, _ := normalizeSourceURL(req.BaseURL)
	ackedCount := 0
	updateUpstreamSourceCostProfilesAtomic(func(savedProfiles map[string]SourceCostProfile) []string {
		targetSiteKey := ""
		if cleanKey != "" && cleanKey != "*" {
			targetSiteKey = model.ExtractCanonicalSiteKey(cleanKey, savedProfiles[cleanKey].DashboardURL)
			if targetSiteKey == "" {
				targetSiteKey = cleanKey
			}
		}
		dirty := make([]string, 0, 4)
		for k, prof := range savedProfiles {
			if targetSiteKey != "" && k != cleanKey && model.ExtractCanonicalSiteKey(k, prof.DashboardURL) != targetSiteKey {
				continue
			}
			if len(prof.RatioChangeAlerts) == 0 {
				continue
			}
			remaining := make([]model.UpstreamRatioChangeAlert, 0, len(prof.RatioChangeAlerts))
			for _, alert := range prof.RatioChangeAlerts {
				match := req.AlertID == "" || req.AlertID == "*" || alert.ID == req.AlertID
				if match {
					ackedCount++
					if req.ApplyToLocal && alert.NewEffRatio > 0 {
						if prof.GroupCostRatios == nil {
							prof.GroupCostRatios = make(map[string]float64)
						}
						prof.GroupCostRatios[alert.GroupName] = alert.NewEffRatio
					}
				} else {
					remaining = append(remaining, alert)
				}
			}
			prof.RatioChangeAlerts = remaining
			if req.AlertID == "" || req.AlertID == "*" {
				for i := range prof.UpstreamGroups {
					prof.UpstreamGroups[i].PreviousRatio = nil
				}
			}
			savedProfiles[k] = prof
			dirty = append(dirty, k)
		}
		return dirty
	})

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "已处理分组倍率变动提醒",
		"data": gin.H{
			"acknowledged_count": ackedCount,
		},
	})
}

func isKnownLocalUserGroupName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "gptpro-企业级", "gemini组", "cc反重力按次", "cc反重力按量", "seedance":
		return true
	}
	return false
}

func filterPollutedUpstreamGroups(groups []model.UpstreamRemoteGroupInfo) []model.UpstreamRemoteGroupInfo {
	if len(groups) == 0 {
		return nil
	}
	out := make([]model.UpstreamRemoteGroupInfo, 0, len(groups))
	for _, g := range groups {
		if g.Description == "本地已绑定渠道分组" || isKnownLocalUserGroupName(g.GroupName) {
			continue
		}
		out = append(out, g)
	}
	return out
}

type QuickHandshakeRequest struct {
	BaseURL      string `json:"base_url"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	UserID       string `json:"user_id"`
}

// QuickHandshakeUpstreamSource 接收前端或书签脚本发来的会话凭据，安全持久化后立即触发分组与 Key 全自动配齐
func QuickHandshakeUpstreamSource(c *gin.Context) {
	var req QuickHandshakeRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.BaseURL) == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	cleanKey, displayURL := normalizeSourceURL(req.BaseURL)
	if cleanKey == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	tok := strings.TrimSpace(req.AccessToken)
	rt := strings.TrimSpace(req.RefreshToken)
	uid := strings.TrimSpace(req.UserID)

	updateUpstreamSourceCostProfilesAtomic(func(fresh map[string]SourceCostProfile) []string {
		prof := fresh[cleanKey]
		prof.BaseURL = cleanKey
		if tok != "" {
			prof.UpstreamAccessToken = tok
		}
		if rt != "" {
			prof.UpstreamRefreshToken = rt
		}
		if uid != "" {
			prof.UpstreamUserID = uid
		}
		fresh[cleanKey] = prof
		return []string{cleanKey}
	})

	savedProfiles := loadUpstreamSourceCostProfiles()
	prof := savedProfiles[cleanKey]
	allChs, _ := model.GetAllChannels(0, 0, true, false)
	groups, alerts, createdKeys, updatedProf, msg := syncSingleUpstreamSourceGroupsCore(
		cleanKey,
		displayURL,
		prof,
		allChs,
		true,
	)

	// 更新同步后的属性
	updateUpstreamSourceCostProfilesAtomic(func(fresh map[string]SourceCostProfile) []string {
		latest := fresh[cleanKey]
		latest.UpstreamGroups = updatedProf.UpstreamGroups
		latest.RatioChangeAlerts = updatedProf.RatioChangeAlerts
		if updatedProf.DefaultCostRatio > 0 {
			latest.DefaultCostRatio = updatedProf.DefaultCostRatio
		}
		if len(updatedProf.GroupCostRatios) > 0 {
			latest.GroupCostRatios = updatedProf.GroupCostRatios
		}
		if len(updatedProf.ModelCostRules) > 0 {
			latest.ModelCostRules = updatedProf.ModelCostRules
		}
		if updatedProf.UpstreamPlatform != "" {
			latest.UpstreamPlatform = updatedProf.UpstreamPlatform
		}
		if updatedProf.UpstreamBalance != nil {
			latest.UpstreamBalance = updatedProf.UpstreamBalance
			latest.UpstreamUpdatedAt = updatedProf.UpstreamUpdatedAt
		}
		if updatedProf.UpstreamUsedQuota != nil {
			latest.UpstreamUsedQuota = updatedProf.UpstreamUsedQuota
		}
		fresh[cleanKey] = latest
		return []string{cleanKey}
	})

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "握手并同步完成: " + msg,
		"data": gin.H{
			"base_url":          cleanKey,
			"groups_count":      len(groups),
			"created_keys":      createdKeys,
			"alerts_count":      len(alerts),
			"balance":           updatedProf.UpstreamBalance,
			"upstream_platform": updatedProf.UpstreamPlatform,
			"user_id":           updatedProf.UpstreamUserID,
		},
	})
}

