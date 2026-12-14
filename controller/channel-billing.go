package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/advancedcustom"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// https://github.com/songquanpeng/one-api/issues/79

type OpenAISubscriptionResponse struct {
	Object             string  `json:"object"`
	HasPaymentMethod   bool    `json:"has_payment_method"`
	SoftLimitUSD       float64 `json:"soft_limit_usd"`
	HardLimitUSD       float64 `json:"hard_limit_usd"`
	SystemHardLimitUSD float64 `json:"system_hard_limit_usd"`
	AccessUntil        int64   `json:"access_until"`
}

const maxAdvancedCustomBalanceResponseBytes = 256 << 10

type channelBalanceResult struct {
	Balance     float64
	RawResponse string
}

type OpenAIUsageResponse struct {
	Object string `json:"object"`
	//DailyCosts []OpenAIUsageDailyCost `json:"daily_costs"`
	TotalUsage float64 `json:"total_usage"` // unit: 0.01 dollar
}

// GetAuthHeader get auth header
func GetAuthHeader(token string) http.Header {
	h := http.Header{}
	h.Add("Authorization", fmt.Sprintf("Bearer %s", token))
	return h
}

// GetClaudeAuthHeader get claude auth header
func GetClaudeAuthHeader(token string) http.Header {
	h := http.Header{}
	h.Add("x-api-key", token)
	h.Add("anthropic-version", "2023-06-01")
	return h
}

func GetResponseBody(method, url string, channel *model.Channel, headers http.Header) ([]byte, error) {
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return nil, err
	}
	for k := range headers {
		req.Header.Add(k, headers.Get(k))
	}
	client, err := service.GetHttpClientWithProxy(channel.GetSetting().Proxy)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status code: %d", res.StatusCode)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	err = res.Body.Close()
	if err != nil {
		return nil, err
	}
	return body, nil
}

func fetchAdvancedCustomBalance(channel *model.Channel) (channelBalanceResult, error) {
	key := strings.TrimSpace(channel.Key)
	info := &relaycommon.RelayInfo{
		RelayFormat:    types.RelayFormatOpenAI,
		RelayMode:      relayconstant.RelayModeUnknown,
		RequestURLPath: dto.AdvancedCustomBalancePath,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:          constant.ChannelTypeAdvancedCustom,
			ChannelBaseUrl:       channel.GetBaseURL(),
			ApiKey:               key,
			ChannelOtherSettings: channel.GetOtherSettings(),
		},
	}
	requestURL, headers, err := (&advancedcustom.Adaptor{}).BuildBalanceRequest(info)
	if err != nil {
		return channelBalanceResult{}, sanitizeFetchModelsError(err, key)
	}
	if err := applyFetchModelsHeaderOverrides(channel, key, headers); err != nil {
		return channelBalanceResult{}, sanitizeFetchModelsError(err, key)
	}

	request, err := http.NewRequest(http.MethodGet, requestURL, nil)
	if err != nil {
		return channelBalanceResult{}, sanitizeFetchModelsError(err, key)
	}
	for name, values := range headers {
		for _, value := range values {
			request.Header.Add(name, value)
		}
		if strings.EqualFold(name, "Host") {
			request.Host = headers.Get(name)
		}
	}
	client, err := service.GetHttpClientWithProxy(channel.GetSetting().Proxy)
	if err != nil {
		return channelBalanceResult{}, sanitizeFetchModelsError(err, key)
	}
	response, err := client.Do(request)
	if err != nil {
		return channelBalanceResult{}, sanitizeAdvancedCustomRequestError(err, key, requestURL)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return channelBalanceResult{}, fmt.Errorf("status code: %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAdvancedCustomBalanceResponseBytes+1))
	if err != nil {
		return channelBalanceResult{}, sanitizeAdvancedCustomRequestError(err, key, requestURL)
	}
	if len(body) > maxAdvancedCustomBalanceResponseBytes {
		return channelBalanceResult{}, fmt.Errorf("balance response exceeds %d bytes", maxAdvancedCustomBalanceResponseBytes)
	}

	var validated json.RawMessage
	if err := common.Unmarshal(body, &validated); err != nil {
		return channelBalanceResult{}, fmt.Errorf("invalid balance JSON response: %w", err)
	}
	if common.GetJsonType(validated) == "object" {
		var creditSummary struct {
			Object         string          `json:"object"`
			TotalAvailable json.RawMessage `json:"total_available"`
		}
		if err := common.Unmarshal(body, &creditSummary); err != nil {
			return channelBalanceResult{}, fmt.Errorf("invalid balance JSON response: %w", err)
		}
		if creditSummary.Object == "credit_summary" &&
			common.GetJsonType(creditSummary.TotalAvailable) == "number" {
			var balance float64
			if err := common.Unmarshal(creditSummary.TotalAvailable, &balance); err == nil &&
				balance >= 0 &&
				!math.IsNaN(balance) &&
				!math.IsInf(balance, 0) {
				channel.UpdateBalance(balance)
				return channelBalanceResult{Balance: balance}, nil
			}
		}
	}

	formatted, err := common.IndentJson(body)
	if err != nil {
		return channelBalanceResult{}, fmt.Errorf("invalid balance JSON response: %w", err)
	}
	return channelBalanceResult{RawResponse: string(formatted)}, nil
}

func supportsSiteBalance(channel *model.Channel) bool {
	if channel == nil {
		return false
	}
	if channel.Type == constant.ChannelTypeAdvancedCustom || channel.Type == constant.ChannelTypeNewAPI || channel.Type == constant.ChannelTypeSub2API {
		return true
	}
	if channel.SiteType != nil && (strings.EqualFold(*channel.SiteType, "newapi") || strings.EqualFold(*channel.SiteType, "sub2api")) {
		return true
	}
	cleanKey, _ := normalizeSourceURL(channel.GetBaseURL())
	if cleanKey != "" {
		savedProfiles := loadUpstreamSourceCostProfiles()
		if p, ok := savedProfiles[cleanKey]; ok && p.UpstreamUsername != "" && p.UpstreamPassword != "" {
			return true
		}
	}
	return false
}

func updateChannelSiteBalance(channel *model.Channel) (channelBalanceResult, error) {
	if channel.Type == constant.ChannelTypeAdvancedCustom {
		return fetchAdvancedCustomBalance(channel)
	}
	if !supportsSiteBalance(channel) {
		return channelBalanceResult{}, errors.New("站点类型尚未识别或不支持站点账户余额查询")
	}
	balance, err := updatePlatformChannelBalance(channel)
	return channelBalanceResult{Balance: balance}, err
}

func UpdateChannelBalance(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": "已移除上游自动获取余额，请使用行内编辑或手动设置余额（消费日志将自动实时扣减）",
	})
}

type channelBalanceSettingsRequest struct {
	AccessToken *string `json:"access_token"`
	Username    *string `json:"username"`
	Password    *string `json:"password"`
	Mode        *string `json:"mode"`
}

// GetChannelBalanceSettings returns the balance configuration used to populate
// the admin balance dialog. This endpoint is protected by the sensitive-channel
// permission; credentials are decrypted only for this explicit admin view.
func GetChannelBalanceSettings(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	channel, err := model.GetChannelById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	channel.NormalizeBalanceSettings()
	token, username, password, credentialErr := channel.GetBalanceCredentialsWithError()
	if credentialErr != nil {
		// Never fabricate a password when the encryption key changed or is
		// missing. Returning a guessed credential can overwrite the only valid
		// secret when the operator saves the dialog.
		common.ApiError(c, fmt.Errorf("无法读取余额凭据，请检查 CRYPTO_SECRET 并重新录入: %w", credentialErr))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"username":                username,
		"password":                password,
		"access_token":            token,
		"access_token_configured": token != "",
		"login_configured":        username != "" && password != "",
		"mode":                    channel.BalanceMode,
	}})
}

// UpdateChannelBalanceSettings stores login/token material separately from the
// regular channel form. Secrets are encrypted at rest by model.Channel.
func UpdateChannelBalanceSettings(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	channel, err := model.GetChannelById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	request := channelBalanceSettingsRequest{}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	if request.Mode != nil && *request.Mode != "auto" && *request.Mode != "manual" {
		common.ApiError(c, errors.New("invalid balance mode"))
		return
	}
	token, username, password, credentialErr := channel.GetBalanceCredentialsWithError()
	if credentialErr != nil {
		// Permit an explicit full secret replacement so an operator can recover
		// after rotating CRYPTO_SECRET. Partial updates must fail closed because
		// they cannot safely preserve the unreadable value.
		if request.AccessToken == nil || request.Password == nil {
			common.ApiError(c, fmt.Errorf("无法读取已保存的余额凭据，请检查 CRYPTO_SECRET 后重新录入完整凭据: %w", credentialErr))
			return
		}
		token, password = "", ""
	}
	if request.AccessToken != nil {
		token = strings.TrimSpace(*request.AccessToken)
	}
	if request.Username != nil {
		username = strings.TrimSpace(*request.Username)
	}
	if request.Password != nil {
		password = *request.Password
	}
	if err := channel.SetBalanceCredentials(token, username, password); err != nil {
		common.ApiError(c, err)
		return
	}
	updates := map[string]any{"balance_access_token": channel.BalanceAccessToken, "balance_username": channel.BalanceUsername, "balance_password": channel.BalancePassword}
	if request.Mode != nil {
		updates["balance_mode"] = *request.Mode
	}
	if request.Mode != nil {
		channel.BalanceMode = *request.Mode
	}
	channel.NormalizeBalanceSettings()
	if err := model.DB.Model(&model.Channel{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"access_token_configured": channel.BalanceAccessToken != "", "login_configured": username != "" && password != "", "mode": channel.BalanceMode}})
}

type manualChannelBalanceRequest struct {
	Balance float64 `json:"balance"`
	Mode    string  `json:"mode"`
	Clear   bool    `json:"clear"`
}

func SetChannelBalance(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	request := manualChannelBalanceRequest{}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	if !request.Clear && (math.IsNaN(request.Balance) || math.IsInf(request.Balance, 0) || request.Balance < 0 || request.Balance > 1e12) {
		common.ApiError(c, errors.New("balance must be between 0 and 1000000000000"))
		return
	}
	mode := request.Mode
	if mode == "" {
		mode = "manual"
	}
	if mode != "manual" && mode != "auto" {
		common.ApiError(c, errors.New("invalid balance mode"))
		return
	}
	targetIDs := model.CollectSameAddressChannelIDs(id)
	if len(targetIDs) == 0 {
		targetIDs = []int{id}
	}
	updates := map[string]any{"balance": request.Balance, "balance_updated_time": common.GetTimestamp(), "balance_mode": mode}
	if request.Clear {
		updates["balance"] = 0
		updates["balance_updated_time"] = 0
	}
	if err := model.DB.Model(&model.Channel{}).Where("id IN ?", targetIDs).Updates(updates).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	respBalance := request.Balance
	if request.Clear {
		respBalance = 0
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "balance": respBalance, "clear": request.Clear, "mode": mode, "updated_channel_ids": targetIDs})
}

type channelBalanceSummary struct {
	Total              int `json:"total"`
	Updated            int `json:"updated"`
	Failed             int `json:"failed"`
	SkippedDisabled    int `json:"skipped_disabled"`
	SkippedManual      int `json:"skipped_manual"`
	SkippedMultiKey    int `json:"skipped_multi_key"`
	SkippedUnsupported int `json:"skipped_unsupported"`
}

func updateAllChannelsBalance(ctx context.Context, includeDisabled bool, report func(processed, total int)) (channelBalanceSummary, error) {
	return channelBalanceSummary{}, nil
}

func UpdateAllChannelsBalance(c *gin.Context) {
	task, created, err := service.EnqueueSystemTask(model.SystemTaskTypeChannelBalance, channelBalanceTaskPayload{IncludeDisabled: true})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !created {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"message": "已有渠道余额更新任务正在运行或等待中",
			"data":    gin.H{"task_id": task.TaskID, "status": task.Status, "type": task.Type},
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    gin.H{"task_id": task.TaskID, "status": task.Status},
	})
}
