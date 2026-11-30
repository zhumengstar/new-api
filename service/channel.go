package service

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

func formatNotifyType(channelId int, status int) string {
	return fmt.Sprintf("%s_%d_%d", dto.NotifyTypeChannelUpdate, channelId, status)
}

// disable & notify
func DisableChannel(channelError types.ChannelError, reason string) {
	common.SysLog(fmt.Sprintf("通道「%s」（#%d）发生错误，准备禁用，原因：%s", channelError.ChannelName, channelError.ChannelId, common.LocalLogPreview(reason)))

	// 检查是否启用自动禁用功能
	if !channelError.AutoBan {
		common.SysLog(fmt.Sprintf("通道「%s」（#%d）未启用自动禁用功能，跳过禁用操作", channelError.ChannelName, channelError.ChannelId))
		return
	}

	success := model.UpdateChannelStatus(channelError.ChannelId, channelError.UsingKey, common.ChannelStatusAutoDisabled, reason)
	if success {
		subject := fmt.Sprintf("通道「%s」（#%d）已被禁用", channelError.ChannelName, channelError.ChannelId)
		content := fmt.Sprintf("通道「%s」（#%d）已被禁用，原因：%s", channelError.ChannelName, channelError.ChannelId, reason)
		NotifyRootUser(formatNotifyType(channelError.ChannelId, common.ChannelStatusAutoDisabled), subject, content)
	}
}

func EnableChannel(channelId int, usingKey string, channelName string) {
	success := model.UpdateChannelStatus(channelId, usingKey, common.ChannelStatusEnabled, "")
	if success {
		subject := fmt.Sprintf("通道「%s」（#%d）已被启用", channelName, channelId)
		content := fmt.Sprintf("通道「%s」（#%d）已被启用", channelName, channelId)
		NotifyRootUser(formatNotifyType(channelId, common.ChannelStatusEnabled), subject, content)
	}
}

func ShouldDisableChannel(err *types.NewAPIError) bool {
	if !common.AutomaticDisableChannelEnabled {
		return false
	}
	if err == nil {
		return false
	}
	if err.IsLocalUserQuotaError() {
		return false
	}
	if types.IsChannelError(err) {
		return true
	}
	if types.IsSkipRetryError(err) {
		return false
	}
	if err.GetErrorCode() == types.ErrorCodeInsufficientUserQuota || types.IsChannelBalanceExhaustedMessage(err.Error()) {
		return true
	}
	if operation_setting.ShouldDisableByStatusCode(err.StatusCode) {
		return true
	}

	lowerMessage := strings.ToLower(err.Error())
	search, _ := AcSearch(lowerMessage, operation_setting.AutomaticDisableKeywords, true)
	return search
}

// IsFastCircuitError identifies failures that should not consume the rolling
// threshold: credentials and explicit quota/auth failures are deterministic.
func IsFastCircuitError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	if err.IsLocalUserQuotaError() {
		return false
	}
	if err.GetErrorCode() == types.ErrorCodeChannelInvalidKey || err.GetErrorCode() == types.ErrorCodeInsufficientUserQuota || err.StatusCode == 401 || err.StatusCode == 402 {
		return true
	}
	if types.IsChannelBalanceExhaustedMessage(err.Error()) {
		return true
	}
	lower := strings.ToLower(err.Error())
	for _, marker := range []string{
		"invalid api key", "invalid token", "authentication failed", "unauthorized",
		"insufficient quota", "insufficient balance", "余额不足", "额度不足",
		"proxy_generation_disabled", "generatecontent is not supported", "streamgeneratecontent is not supported",
		"proxyunarycall", "proxystreamcall",
		"已达到总请求数限制", "总请求数限制", "最多请求",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func ShouldEnableChannel(newAPIError *types.NewAPIError, status int) bool {
	if !common.AutomaticEnableChannelEnabled {
		return false
	}
	if newAPIError != nil {
		return false
	}
	if status != common.ChannelStatusAutoDisabled {
		return false
	}
	return true
}

// IsChannelWithCost 判定渠道是否为带成本的渠道（即外采/付费商业 API，非本地部署的自有零成本自建号池）
func IsChannelWithCost(channel *model.Channel, group string, modelName string) bool {
	if channel == nil {
		return false
	}

	baseURL := strings.ToLower(strings.TrimSpace(channel.GetBaseURL()))
	channelName := strings.ToLower(strings.TrimSpace(channel.Name))

	// 1. 显式渠道成本与价格配置
	if channel.InputPrice > 0 || channel.OutputPrice > 0 || channel.CostTier > 0 {
		return true
	}
	if channel.ChannelRatio != nil && *channel.ChannelRatio > 0 {
		return true
	}

	// 2. 本地自建自有号池特征判定（CLIProxyAPI / GPM 自建号池无外采成本，需重点保护防封号）
	isSelfHosted := strings.Contains(baseURL, "147.124.216.251") ||
		strings.Contains(baseURL, "127.0.0.1") ||
		strings.Contains(baseURL, "localhost") ||
		strings.Contains(baseURL, "::1") ||
		strings.Contains(channelName, "自有") ||
		strings.Contains(channelName, "自己")

	// 3. 关联的来源成本档案 (upstream_sources)
	profiles := model.GetCachedUpstreamSourceProfiles()
	if len(profiles) > 0 && baseURL != "" {
		cleanKey := model.ExtractCanonicalSiteKey(baseURL, "")
		if prof, ok := profiles[cleanKey]; ok {
			// 渠道专属倍率
			if r, exists := prof.ChannelCostRatios[channel.Id]; exists && r > 0 {
				return true
			}
			// 分组专属倍率
			if group != "" {
				if r, exists := prof.GroupCostRatios[group]; exists && r > 0 {
					return true
				}
				chGroupKey := fmt.Sprintf("ch#%d-%s", channel.Id, group)
				if r, exists := prof.GroupCostRatios[chGroupKey]; exists && r > 0 {
					return true
				}
			}
			// 模型专属规则
			for _, rule := range prof.ModelCostRules {
				if (rule.Group == "*" || rule.Group == group) && (rule.CostRatio > 0 || rule.Price > 0 || rule.InputPrice > 0) {
					for _, m := range rule.Models {
						if m == "*" || strings.EqualFold(m, modelName) {
							return true
						}
					}
				}
			}
			// 默认成本倍率
			if prof.DefaultCostRatio > 0 {
				return true
			}
		}
	}

	// 若判定为自有号池且无任何上述显式正向成本配置，则为不带成本
	if isSelfHosted {
		return false
	}

	// 否则，任何非本机自建的外采第三方商业 API（有独立的外部公网商业域名，如 api.terrakinc.com, aiwenxiu.xyz 等），均属于带成本渠道
	if baseURL != "" && strings.HasPrefix(baseURL, "http") {
		return true
	}

	return false
}

