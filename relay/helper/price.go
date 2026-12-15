package helper

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func init() {
	model.EstimateTieredUserRevenueUSDHook = func(modelName string, rawIn int, cacheRatio float64, outTokens int, groupRatio float64) (float64, bool) {
		billingModel := resolveBillingModelName(modelName)
		if billing_setting.GetBillingMode(billingModel) != billing_setting.BillingModeTieredExpr {
			return 0, false
		}
		exprStr, ok := billing_setting.GetBillingExpr(billingModel)
		if !ok || exprStr == "" {
			return 0, false
		}
		exprHash := billingexpr.ExprHashString(exprStr)
		cachedIn := int(float64(rawIn) * cacheRatio)
		uncachedIn := rawIn - cachedIn
		if uncachedIn < 0 {
			uncachedIn = 0
		}
		rawCost, _, err := billingexpr.RunExprByHash(exprStr, exprHash, billingexpr.TokenParams{
			P:   float64(uncachedIn),
			C:   float64(outTokens),
			CR:  float64(cachedIn),
			Len: float64(rawIn),
		})
		if err != nil || rawCost < 0 {
			return 0, false
		}
		return (rawCost / 1_000_000.0) * groupRatio, true
	}
}

func modelPriceNotConfiguredError(modelName string, userId int) error {
	if model.IsAdmin(userId) {
		return fmt.Errorf(
			"模型 %s 的价格未配置。请前往「系统设置 → 运营设置」开启自用模式，或在「系统设置 → 分组与模型定价设置」中为该模型配置价格；"+
				"Model %s price not configured. Go to System Settings → Operation Settings to enable self-use mode, or configure the model price in System Settings → Group & Model Pricing.",
			modelName, modelName,
		)
	}
	return fmt.Errorf(
		"模型 %s 的价格尚未由管理员配置，暂时无法使用，请联系站点管理员开启该模型；"+
			"Model %s has not been priced by the administrator yet. Please contact the site administrator to enable this model.",
		modelName, modelName,
	)
}

// https://docs.claude.com/en/docs/build-with-claude/prompt-caching#1-hour-cache-duration
const claudeCacheCreation1hMultiplier = 6 / 3.75

// defaultTieredPreConsumeMaxTokens is the fallback completion-token estimate
// used for tiered expression pre-consume when the client omits max_tokens, so
// the pre-consumed quota still reflects a plausible output cost in paid groups.
const defaultTieredPreConsumeMaxTokens = 8192

func GetUserPerCallModelPrice(info *relaycommon.RelayInfo) (float64, bool) {
	if info == nil {
		return 0, false
	}
	billingModelName := info.GetBillingModelName()
	userSetting := info.UserSetting
	if len(userSetting.UserModelPriceRules) == 0 && len(userSetting.UserModelPrices) == 0 && info.UserId > 0 {
		userSetting, _ = model.GetUserSetting(info.UserId, false)
	}
	upstreamModel := info.GetUpstreamModelName()
	for _, rule := range userSetting.UserModelPriceRules {
		if strings.TrimSpace(rule.Group) != info.UsingGroup || rule.Price < 0 {
			continue
		}
		for _, modelName := range rule.Models {
			trimmed := strings.TrimSpace(modelName)
			if trimmed == "" {
				continue
			}
			if trimmed == info.OriginModelName || trimmed == billingModelName || (upstreamModel != "" && trimmed == upstreamModel) {
				return rule.Price, true
			}
			// 兼容带 -c 后缀的按次模型标识（如 gemini-4-argon 与 gemini-4-argon-c 双向兼容匹配）
			trimmedBase := strings.TrimSuffix(trimmed, "-c")
			originBase := strings.TrimSuffix(info.OriginModelName, "-c")
			billingBase := strings.TrimSuffix(billingModelName, "-c")
			if trimmedBase == originBase || trimmedBase == billingBase {
				return rule.Price, true
			}
			if upstreamModel != "" && trimmedBase == strings.TrimSuffix(upstreamModel, "-c") {
				return rule.Price, true
			}
		}
	}

	// Compatibility with prices saved before group-aware rules were introduced.
	if userSetting.UserModelPrices != nil {
		if price, ok := userSetting.UserModelPrices[info.OriginModelName]; ok && price >= 0 {
			return price, true
		}
		if price, ok := userSetting.UserModelPrices[billingModelName]; ok && price >= 0 {
			return price, true
		}
		if upstreamModel != "" {
			if price, ok := userSetting.UserModelPrices[upstreamModel]; ok && price >= 0 {
				return price, true
			}
		}
		originBase := strings.TrimSuffix(info.OriginModelName, "-c")
		if price, ok := userSetting.UserModelPrices[originBase+"-c"]; ok && price >= 0 {
			return price, true
		}
		if price, ok := userSetting.UserModelPrices[originBase]; ok && price >= 0 {
			return price, true
		}
	}
	return 0, false
}

func getUserPerCallModelPrice(info *relaycommon.RelayInfo) (float64, bool) {
	return GetUserPerCallModelPrice(info)
}

// HandleGroupRatio checks for "auto_group" in the context and updates the group ratio and relayInfo.UsingGroup if present
func HandleGroupRatio(ctx *gin.Context, relayInfo *relaycommon.RelayInfo) hosttypes.GroupRatioInfo {
	groupRatioInfo := hosttypes.GroupRatioInfo{
		GroupRatio:        1.0, // default ratio
		GroupSpecialRatio: -1,
	}

	// check auto group
	if ctx != nil {
		autoGroup, exists := ctx.Get("auto_group")
		if exists {
			logger.LogDebug(ctx, "final group: %s", autoGroup)
			relayInfo.UsingGroup = autoGroup.(string)
		}
	}

	// If user has a per-call fixed model price under the effective group,
	// the group ratio must be strictly 1.0 (fixed dollar amount per call, no double scaling).
	if _, ok := GetUserPerCallModelPrice(relayInfo); ok {
		groupRatioInfo.GroupRatio = 1.0
		groupRatioInfo.GroupSpecialRatio = 1.0
		groupRatioInfo.HasSpecialRatio = true
		return groupRatioInfo
	}

	// check user group special ratio
	userSetting := dto.UserSetting{}
	if relayInfo != nil && relayInfo.UserId > 0 {
		userSetting, _ = model.GetUserSetting(relayInfo.UserId, false)
	}
	userGroupRatio := service.GetUserGroupRatioWithSetting(userSetting, relayInfo.UserGroup, relayInfo.UsingGroup)
	_, hasUserOverride := userSetting.UserGroupRatios[relayInfo.UsingGroup]
	if hasUserOverride || userGroupRatio != ratio_setting.GetGroupRatio(relayInfo.UsingGroup) {
		// user group special ratio
		groupRatioInfo.GroupSpecialRatio = userGroupRatio
		groupRatioInfo.GroupRatio = userGroupRatio
		groupRatioInfo.HasSpecialRatio = true
	} else {
		// normal group ratio
		groupRatioInfo.GroupRatio = ratio_setting.GetGroupRatio(relayInfo.UsingGroup)
	}

	return groupRatioInfo
}

const (
	GroupCCAntigravityPerCall          = "cc反重力按次"
	GroupCCAntigravityPerToken         = "cc反重力按量"
	DefaultMaxInputTokensFallback      = 200000
	AbsoluteMaxInputTokensCap          = 1000000 // 物理绝对硬顶，防恶意溢出
)

func isCCAntigravityPerCallName(g string) bool {
	g = strings.ToLower(strings.TrimSpace(g))
	if g == GroupCCAntigravityPerCall || strings.Contains(g, "反重力按次") {
		return true
	}
	if strings.Contains(g, "按次") && (strings.Contains(g, "cc") || strings.Contains(g, "反重力") || strings.Contains(g, "opus") || strings.Contains(g, "claude") || strings.Contains(g, "anti")) {
		return true
	}
	return false
}

func IsCCAntigravityPerCallGroup(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	if isCCAntigravityPerCallName(info.UsingGroup) {
		return true
	}
	if strings.TrimSpace(info.UsingGroup) == "" {
		if isCCAntigravityPerCallName(info.TokenGroup) || isCCAntigravityPerCallName(info.UserGroup) {
			return true
		}
	}
	return false
}

// ValidateGroupInputTokenLimit 根据按次收入与按量采购成本，动态评估并调控请求。
// 若评估单次采购成本已超出按次实收金额（可能亏本），则坚决拦截请求以保障平台利益。
// 支持灵活传参：
//   - ValidateGroupInputTokenLimit(info, promptTokens)
//   - ValidateGroupInputTokenLimit(info, promptTokens, modelPrice, usePrice, groupRatio)
func ValidateGroupInputTokenLimit(info *relaycommon.RelayInfo, promptTokens int, optionalArgs ...interface{}) error {
	if !IsCCAntigravityPerCallGroup(info) {
		return nil
	}
	tokens := promptTokens
	if info != nil && info.GetEstimatePromptTokens() > tokens {
		tokens = info.GetEstimatePromptTokens()
	}

	// 1. 物理安全硬顶防 DoS
	if tokens > AbsoluteMaxInputTokensCap {
		return fmt.Errorf("分组 %s 限制单次请求输入不超过 %d Tokens（当前输入约 %d Tokens），超长文本请压缩上下文",
			GroupCCAntigravityPerCall, AbsoluteMaxInputTokensCap, tokens)
	}

	var modelPrice float64
	var usePrice bool
	var groupRatio float64 = 1.0

	if len(optionalArgs) >= 3 {
		if mp, ok := optionalArgs[0].(float64); ok {
			modelPrice = mp
		}
		if up, ok := optionalArgs[1].(bool); ok {
			usePrice = up
		}
		if gr, ok := optionalArgs[2].(float64); ok {
			groupRatio = gr
		}
	} else {
		// 从 info 中获取已有计价数据或重新查询
		if info != nil && info.PriceData.UsePrice {
			modelPrice = info.PriceData.ModelPrice
			usePrice = true
			groupRatio = info.PriceData.GroupRatioInfo.GroupRatio
		} else if info != nil {
			billingModelName := info.GetBillingModelName()
			modelPrice, usePrice = ratio_setting.GetModelPrice(billingModelName, false)
			if userPrice, ok := getUserPerCallModelPrice(info); ok {
				modelPrice = userPrice
				usePrice = true
				groupRatio = 1.0
			} else {
				groupRatio = service.GetUserGroupRatioWithSetting(info.UserSetting, info.UserGroup, info.UsingGroup)
			}
		}
	}

	// 2. 若未配置固定按次价格（非按次），回退至默认安全上限
	if !usePrice || modelPrice <= 0 {
		if tokens > DefaultMaxInputTokensFallback {
			return fmt.Errorf("分组 %s 限制单次请求输入不超过 %d Tokens（当前输入约 %d Tokens），请压缩上下文或切换至按量分组",
				GroupCCAntigravityPerCall, DefaultMaxInputTokensFallback, tokens)
		}
		return nil
	}

	// 3. 用户按次实付收益 (USD 与 Quota)
	effectiveRatio := groupRatio
	if effectiveRatio <= 0 {
		effectiveRatio = 1.0
	}
	userPaidUSD := modelPrice * effectiveRatio
	userPaidQuota := userPaidUSD * float64(common.QuotaPerUnit)

	// 4. 获取按量采购成本核算基准
	billingModelName := ""
	if info != nil {
		billingModelName = info.GetBillingModelName()
	}
	cleanModelName := billingModelName
	if strings.HasSuffix(cleanModelName, "-c") {
		cleanModelName = strings.TrimSuffix(cleanModelName, "-c")
	}

	modelRatio, success, _ := ratio_setting.GetModelRatio(cleanModelName)
	if !success || modelRatio <= 0 {
		modelRatio, success, _ = ratio_setting.GetModelRatio(billingModelName)
	}
	if !success || modelRatio <= 0 {
		modelRatio = 2.5 // 保底倍率基准
	}

	// 采购成本倍率：自动扫描上游档案中该分组或关联渠道的最优折算倍率，确保入口准入不误杀可盈利请求
	costGroupRatio := 0.0
	profiles := model.GetCachedUpstreamSourceProfiles()
	for _, p := range profiles {
		if r, ok := p.GroupCostRatios[GroupCCAntigravityPerCall]; ok && r > 0 {
			if costGroupRatio == 0 || r < costGroupRatio {
				costGroupRatio = r
			}
		}
		for _, g := range p.UpstreamGroups {
			if g.EffectiveRatio > 0 && strings.Contains(g.GroupName, "反重力") {
				if costGroupRatio == 0 || g.EffectiveRatio < costGroupRatio {
					costGroupRatio = g.EffectiveRatio
				}
			}
		}
	}
	if costGroupRatio <= 0 {
		costGroupRatio = ratio_setting.GetGroupRatio(GroupCCAntigravityPerToken)
	}
	if costGroupRatio <= 0 {
		costGroupRatio = 0.15 // 以最优上游折算倍率 0.15 作为入口放行基准
	}
	effectiveCostRatio := modelRatio * costGroupRatio

	// 预估输出成本（预留 1000 Tokens 输出）
	completionRatio := ratio_setting.GetCompletionRatio(cleanModelName)
	if completionRatio <= 0 {
		completionRatio = ratio_setting.GetCompletionRatio(billingModelName)
	}
	if completionRatio <= 0 {
		completionRatio = 5.0
	}
	estimatedOutputTokens := 1000.0
	outputCostQuota := estimatedOutputTokens * effectiveCostRatio * completionRatio

	// 5. 计算当前请求的预计采购总成本
	inputCostQuota := float64(tokens) * effectiveCostRatio
	estimatedTotalCostQuota := inputCostQuota + outputCostQuota

	// 6. 核心亏本判定：预估成本是否超出实收（对外返回统一标准提示，绝不向用户透露任何采购成本或利润差额）
	if estimatedTotalCostQuota > userPaidQuota {
		maxAllowedTokens := int((userPaidQuota - outputCostQuota) / effectiveCostRatio)
		if maxAllowedTokens < 10000 {
			maxAllowedTokens = 10000
		}
		return fmt.Errorf("分组 %s 限制单次请求输入不超过约 %d Tokens（当前输入约 %d Tokens），超长文本请压缩上下文或切换至【按量分组】",
			GroupCCAntigravityPerCall, maxAllowedTokens, tokens)
	}

	return nil
}

// ChannelCostResult 包含渠道成本核算的详细诊断指标
type ChannelCostResult struct {
	ChannelID        int
	ChannelName      string
	BaseURL          string
	IsPerCall        bool
	CostRatio        float64
	InputPrice1M     float64
	OutputPrice1M    float64
	UserPaidUSD      float64
	EstimatedCostUSD float64
	MaxAllowedTokens int
	IsDeficit        bool
	CostSource       string
}

// EvaluateChannelCost 识别渠道上游 BaseURL、该上游在当前分组下的折算成本倍率与专属模型规则
func EvaluateChannelCost(info *relaycommon.RelayInfo, channel *model.Channel, promptTokens int, optionalArgs ...interface{}) ChannelCostResult {
	result := ChannelCostResult{
		MaxAllowedTokens: AbsoluteMaxInputTokensCap,
	}
	if channel != nil {
		result.ChannelID = channel.Id
		result.ChannelName = channel.Name
		result.BaseURL = channel.GetBaseURL()
	}

	tokens := promptTokens
	if info != nil && info.GetEstimatePromptTokens() > tokens {
		tokens = info.GetEstimatePromptTokens()
	}

	// 1. 获取实收收入
	var modelPrice float64
	var usePrice bool
	var groupRatio float64 = 1.0

	if len(optionalArgs) >= 3 {
		if mp, ok := optionalArgs[0].(float64); ok {
			modelPrice = mp
		}
		if up, ok := optionalArgs[1].(bool); ok {
			usePrice = up
		}
		if gr, ok := optionalArgs[2].(float64); ok {
			groupRatio = gr
		}
	} else if info != nil {
		if info.PriceData.UsePrice {
			modelPrice = info.PriceData.ModelPrice
			usePrice = true
			groupRatio = info.PriceData.GroupRatioInfo.GroupRatio
		} else {
			billingModelName := info.GetBillingModelName()
			modelPrice, usePrice = ratio_setting.GetModelPrice(billingModelName, false)
			if userPrice, ok := getUserPerCallModelPrice(info); ok {
				modelPrice = userPrice
				usePrice = true
				groupRatio = 1.0
			} else {
				groupRatio = service.GetUserGroupRatioWithSetting(info.UserSetting, info.UserGroup, info.UsingGroup)
			}
		}
	}
	if groupRatio <= 0 {
		groupRatio = 1.0
	}
	result.UserPaidUSD = modelPrice * groupRatio

	if !usePrice || modelPrice <= 0 {
		return result
	}

	// 2. 定位上游来源配置
	cleanBaseURL := strings.TrimRight(strings.ToLower(strings.TrimSpace(result.BaseURL)), "/")
	profiles := model.GetCachedUpstreamSourceProfiles()
	profile, hasProfile := profiles[cleanBaseURL]
	if !hasProfile && cleanBaseURL != "" {
		siteKey := model.ExtractCanonicalSiteKey(cleanBaseURL, "")
		for k, p := range profiles {
			if model.ExtractCanonicalSiteKey(k, "") == siteKey {
				profile = p
				hasProfile = true
				break
			}
		}
	}

	billingModelName := ""
	if info != nil {
		billingModelName = info.GetBillingModelName()
	}
	cleanModelName := billingModelName
	if strings.HasSuffix(cleanModelName, "-c") {
		cleanModelName = strings.TrimSuffix(cleanModelName, "-c")
	}

	// 3. 优先检查 model_cost_rules 专属模型规则
	if hasProfile && len(profile.ModelCostRules) > 0 {
		groupName := ""
		if info != nil {
			groupName = info.UsingGroup
		}
		for _, r := range profile.ModelCostRules {
			matchGroup := r.Group == "*" || r.Group == groupName
			if !matchGroup && channel != nil && channel.Group != "" {
				for _, cg := range strings.Split(channel.Group, ",") {
					if strings.TrimSpace(cg) == r.Group {
						matchGroup = true
						break
					}
				}
			}
			if !matchGroup {
				continue
			}
			matchModel := false
			for _, m := range r.Models {
				if m == "*" || m == cleanModelName || m == billingModelName {
					matchModel = true
					break
				}
			}
			if !matchModel {
				continue
			}

			if r.Mode == "per_call" && r.Price > 0 {
				result.IsPerCall = true
				result.EstimatedCostUSD = r.Price
				result.CostSource = "model_cost_rule_per_call"
				result.IsDeficit = (result.EstimatedCostUSD > result.UserPaidUSD)
				if result.IsDeficit {
					result.MaxAllowedTokens = 0
				}
				return result
			}
			if r.Mode == "per_token" && r.InputPrice > 0 {
				result.InputPrice1M = r.InputPrice
				result.OutputPrice1M = r.OutputPrice
				if result.OutputPrice1M <= 0 {
					result.OutputPrice1M = r.InputPrice * 5.0
				}
				result.CostSource = "model_cost_rule_per_token"
				inputCost := (float64(tokens) / 1_000_000.0) * result.InputPrice1M
				outputCost := (1000.0 / 1_000_000.0) * result.OutputPrice1M
				result.EstimatedCostUSD = inputCost + outputCost
				result.IsDeficit = (result.EstimatedCostUSD > result.UserPaidUSD)
				rem := result.UserPaidUSD - outputCost
				if rem > 0 {
					result.MaxAllowedTokens = int((rem / result.InputPrice1M) * 1_000_000.0)
				} else {
					result.MaxAllowedTokens = 10000
				}
				return result
			}
			if r.Mode == "ratio" && r.CostRatio > 0 {
				result.CostRatio = r.CostRatio
				result.CostSource = "model_cost_rule_ratio"
				break
			}
		}
	}

	// 4. 若渠道在 channels 表配置了 input_price
	if result.CostSource == "" && channel != nil && channel.InputPrice > 0 {
		result.InputPrice1M = channel.InputPrice
		result.OutputPrice1M = channel.OutputPrice
		if result.OutputPrice1M <= 0 {
			result.OutputPrice1M = channel.InputPrice * 5.0
		}
		result.CostSource = "channel_input_price"
		inputCost := (float64(tokens) / 1_000_000.0) * result.InputPrice1M
		outputCost := (1000.0 / 1_000_000.0) * result.OutputPrice1M
		result.EstimatedCostUSD = inputCost + outputCost
		result.IsDeficit = (result.EstimatedCostUSD > result.UserPaidUSD)
		rem := result.UserPaidUSD - outputCost
		if rem > 0 {
			result.MaxAllowedTokens = int((rem / result.InputPrice1M) * 1_000_000.0)
		} else {
			result.MaxAllowedTokens = 10000
		}
		return result
	}

	// 5. 获取渠道折算成本倍率
	if result.CostRatio <= 0 {
		if channel != nil && channel.ChannelRatio != nil && *channel.ChannelRatio > 0 {
			result.CostRatio = *channel.ChannelRatio
			result.CostSource = "channel_ratio"
		} else if hasProfile && channel != nil && profile.ChannelCostRatios != nil && profile.ChannelCostRatios[channel.Id] > 0 {
			result.CostRatio = profile.ChannelCostRatios[channel.Id]
			result.CostSource = "profile_channel_cost_ratio"
		} else if hasProfile && profile.GroupCostRatios != nil {
			groupName := ""
			if info != nil {
				groupName = info.UsingGroup
			}
			if r, ok := profile.GroupCostRatios[groupName]; ok && r > 0 {
				result.CostRatio = r
				result.CostSource = "profile_group_cost_ratio"
			}
		}
		if result.CostRatio <= 0 && hasProfile && profile.DefaultCostRatio > 0 {
			result.CostRatio = profile.DefaultCostRatio
			result.CostSource = "profile_default_cost_ratio"
		}
		if result.CostRatio <= 0 {
			result.CostRatio = ratio_setting.GetGroupRatio(GroupCCAntigravityPerToken)
			if result.CostRatio <= 0 {
				result.CostRatio = 0.33
			}
			result.CostSource = "fallback_group_ratio"
		}
	}

	// 6. 按倍率核算按量采购成本
	modelRatio, success, _ := ratio_setting.GetModelRatio(cleanModelName)
	if !success || modelRatio <= 0 {
		modelRatio, success, _ = ratio_setting.GetModelRatio(billingModelName)
	}
	if !success || modelRatio <= 0 {
		modelRatio = 2.5
	}
	completionRatio := ratio_setting.GetCompletionRatio(cleanModelName)
	if completionRatio <= 0 {
		completionRatio = ratio_setting.GetCompletionRatio(billingModelName)
	}
	if completionRatio <= 0 {
		completionRatio = 5.0
	}

	effectiveCostRatio := modelRatio * result.CostRatio
	estimatedOutputTokens := 1000.0
	outputCostQuota := estimatedOutputTokens * effectiveCostRatio * completionRatio
	inputCostQuota := float64(tokens) * effectiveCostRatio
	estimatedTotalCostQuota := inputCostQuota + outputCostQuota
	result.EstimatedCostUSD = estimatedTotalCostQuota / float64(common.QuotaPerUnit)
	userPaidQuota := result.UserPaidUSD * float64(common.QuotaPerUnit)

	result.IsDeficit = (estimatedTotalCostQuota > userPaidQuota)
	if result.IsDeficit {
		maxTokens := int((userPaidQuota - outputCostQuota) / effectiveCostRatio)
		if maxTokens < 10000 {
			maxTokens = 10000
		}
		result.MaxAllowedTokens = maxTokens
	}
	return result
}

// ValidateChannelCostLimit 校验针对特定渠道的请求是否亏本
func ValidateChannelCostLimit(info *relaycommon.RelayInfo, channel *model.Channel, promptTokens int, optionalArgs ...interface{}) error {
	// 全平台通用防亏本硬护栏（覆盖所有分组、所有按次用户与无阈值按次通道，无任何特例）
	if info != nil && channel != nil {
		originModel := info.GetOriginModelName()
		rawEstIn := promptTokens
		if info.GetEstimatePromptTokens() > rawEstIn {
			rawEstIn = info.GetEstimatePromptTokens()
		}
		// 统一接入 4 层数学预估引擎：
		// 1) 卡尔曼滤波校准本地分词器偏差，获取输入置信下界；
		// 2) EWMA 均值 + 波动率上界缓存折扣，防缓存骤升穿仓；
		// 3) LogNormal 经验贝叶斯收缩 + Pinball 条件分位数（P25），实现千人千面、结构感知的输出保底。
		calibratedIn := model.CalibrateEstimatedInputTokens(originModel, rawEstIn)
		effectiveIn := model.EffectiveInputTokensForConservativeCacheRouting(info.UserId, originModel, calibratedIn)
		feat := model.RequestOutputFeatures{
			HasTools:       true,
			HasThinking:    info.ReasoningEffort != "" || strings.Contains(strings.ToLower(originModel), "thinking") || strings.Contains(strings.ToLower(originModel), "-high"),
			IsStream:       info.IsStream,
			EstimatedInput: calibratedIn,
		}
		estOut := model.PredictConservativeOutputTokens(info.UserId, originModel, feat)
		// 1. 按次付费用户：选定渠道预估成本 >= 用户售价时直接拦截切换下一渠道，绝不亏本
		if userPrice, isPerCall := model.ResolveUserModelPerCallPrice(info.UserId, info.UsingGroup, originModel); isPerCall && userPrice > 0 {
			estCost := model.EstimateChannelRequestCostUSD(channel, info.UsingGroup, originModel, effectiveIn, estOut)
			if estCost >= userPrice*0.98 {
				return fmt.Errorf("通道 #%d 预估成本 ($%.4f) 接近或高于您的单次售价 ($%.4f)，已拦截防亏本", channel.Id, estCost, userPrice)
			}
		} else if rule := model.ResolveChannelModelCostRule(channel, info.UsingGroup, originModel); rule != nil && rule.Mode == "per_call" && rule.Price > 0 {
			// 2. 按次定价模型（如小香蕉/大香蕉/生图固定按次模型 ModelPrice > 0）：按固定单次售价 * 分组倍率核验，绝不用输入 Token 误判
			gRatio := ratio_setting.GetGroupRatio(info.UsingGroup)
			if gRatio <= 0 {
				gRatio = 1.0
			}
			if u, err := model.GetUserCache(info.UserId); err == nil && u != nil {
				gRatio = service.GetUserGroupRatioWithSetting(u.GetSetting(), u.Group, info.UsingGroup)
			}
			billingModel := info.GetBillingModelName()
			if billingModel == "" {
				billingModel = originModel
			}
			discountScale := model.ResolveChannelCostDiscountScale(channel)
			effectiveRulePrice := rule.Price * discountScale
			if modelPrice, useFixedPrice := ratio_setting.GetModelPrice(billingModel, false); useFixedPrice && modelPrice > 0 {
				fixedRev := modelPrice * gRatio
				if info.ImageQuotaBeforeGroup > 0 {
					fixedRev = (info.ImageQuotaBeforeGroup / common.QuotaPerUnit) * gRatio
				}
				if fixedRev < effectiveRulePrice*0.98 {
					return fmt.Errorf("当前按次模型预估售价 ($%.4f) 低于通道按次成本 ($%.4f)，已拦截防亏本", fixedRev, effectiveRulePrice)
				}
			} else {
				// 3. 按量付费用户命中按次通道时：
				//    - 极小请求（如测试探活 < 500 tokens）严禁打入按次成本 >= $0.005 的渠道
				//    - 优先按 tiered_expr 真实表达式 + 保守缓存上界折算收入，其次按 ratio 估算
				//    - 卡尔曼+P25 已吸收分词器与短输出方差，保底要求 3% 正毛利安全垫
				if rawEstIn < 500 && effectiveRulePrice >= 0.005 {
					return fmt.Errorf("极小输入请求 (%d tokens) 禁止调度到按次渠道 ($%.4f)，已拦截防亏本", rawEstIn, effectiveRulePrice)
				}
				estUserRev := 0.0
				tieredResolved := false
				if billing_setting.GetBillingMode(billingModel) == billing_setting.BillingModeTieredExpr {
					if exprStr, ok := billing_setting.GetBillingExpr(billingModel); ok && exprStr != "" {
						exprHash := billingexpr.ExprHashString(exprStr)
						cacheRatio := model.GetUserModelConservativeCacheRatio(info.UserId, originModel)
						cachedIn := int(float64(calibratedIn) * cacheRatio)
						uncachedIn := calibratedIn - cachedIn
						if uncachedIn < 0 {
							uncachedIn = 0
						}
						if rawCost, _, err := billingexpr.RunExprByHash(exprStr, exprHash, billingexpr.TokenParams{
							P:   float64(uncachedIn),
							C:   float64(estOut),
							CR:  float64(cachedIn),
							Len: float64(calibratedIn),
						}); err == nil && rawCost >= 0 {
							estUserRev = (rawCost / 1_000_000.0) * gRatio
							tieredResolved = true
						}
					}
				}
				if !tieredResolved {
					mRatio, _, _ := ratio_setting.GetModelRatio(originModel)
					if mRatio <= 0 {
						mRatio = 1.0
					}
					compRatio := ratio_setting.GetCompletionRatio(originModel)
					if compRatio <= 0 {
						compRatio = 5.0
					}
					estUserRev = ((float64(effectiveIn)*mRatio*2.0 + float64(estOut)*mRatio*compRatio*2.0) / 1_000_000.0) * gRatio
				}
				_, dynMargin, _ := model.GetDynamicPolicyParams(originModel)
				if estUserRev < effectiveRulePrice*dynMargin {
					model.ObserveCostGuardBlock(originModel)
					return fmt.Errorf("当前请求预估费用 ($%.4f) 低于通道按次动态保底阈值 ($%.4f)，已拦截防亏本", estUserRev, effectiveRulePrice*dynMargin)
				}
			}
		}
	}
	if !IsCCAntigravityPerCallGroup(info) {
		return nil
	}
	tokens := promptTokens
	if info != nil && info.GetEstimatePromptTokens() > tokens {
		tokens = info.GetEstimatePromptTokens()
	}

	// 1. 物理安全硬顶防 DoS
	if tokens > AbsoluteMaxInputTokensCap {
		return fmt.Errorf("分组 %s 限制单次请求输入不超过 %d Tokens（当前输入约 %d Tokens），超长文本请压缩上下文",
			GroupCCAntigravityPerCall, AbsoluteMaxInputTokensCap, tokens)
	}

	// 若未指定具体渠道，走通用分组评估
	if channel == nil {
		return ValidateGroupInputTokenLimit(info, promptTokens, optionalArgs...)
	}

	res := EvaluateChannelCost(info, channel, tokens, optionalArgs...)
	if res.IsDeficit {
		return fmt.Errorf("分组 %s 限制单次请求输入不超过约 %d Tokens（当前输入约 %d Tokens），超长文本请压缩上下文或切换至【按量分组】",
			GroupCCAntigravityPerCall, res.MaxAllowedTokens, tokens)
	}
	return nil
}

func isDefaultImageModel(modelName string, info *relaycommon.RelayInfo) bool {
	if service.IsImageGenerationRequest(info) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(modelName))
	if lower == "" {
		return false
	}
	for _, kw := range []string{"image", "banana", "dall", "flux", "imagen", "midjourney", "mj-", "ideogram", "recraft", "seedream", "kolors", "cogview", "wanx"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func ModelPriceHelper(c *gin.Context, info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta) (hosttypes.PriceData, error) {
	if info != nil {
		if matched := resolveBillingModelName(info.GetOriginModelName()); matched != "" && matched != info.OriginModelName {
			info.BillingModelName = matched
		}
	}
	billingModelName := info.GetBillingModelName()
	modelPrice, usePrice := ratio_setting.GetModelPrice(billingModelName, false)

	groupRatioInfo := HandleGroupRatio(c, info)

	if userModelPrice, ok := getUserPerCallModelPrice(info); ok {
		modelPrice = userModelPrice
		usePrice = true
		groupRatioInfo.GroupRatio = 1
		groupRatioInfo.GroupSpecialRatio = 1
		groupRatioInfo.HasSpecialRatio = true
	} else if billing_setting.GetBillingMode(billingModelName) == billing_setting.BillingModeTieredExpr {
		return modelPriceHelperTiered(c, info, billingModelName, promptTokens, meta, groupRatioInfo)
	} else if !usePrice && isDefaultImageModel(billingModelName, info) {
		if _, hasRatio, _ := ratio_setting.GetModelRatio(billingModelName); !hasRatio {
			modelPrice = 0.1
			usePrice = true
		}
	}

	// 动态成本评估与亏本拦截：在已确定实付按次单价与倍率后，核算预期采购成本
	if err := ValidateGroupInputTokenLimit(info, promptTokens, modelPrice, usePrice, groupRatioInfo.GroupRatio); err != nil {
		return hosttypes.PriceData{}, err
	}

	var preConsumedQuota int
	var modelRatio float64
	var completionRatio float64
	var cacheRatio float64
	var imageRatio float64
	var cacheCreationRatio float64
	var cacheCreationRatio5m float64
	var cacheCreationRatio1h float64
	var audioRatio float64
	var audioCompletionRatio float64
	var freeModel bool
	if !usePrice {
		preConsumedTokens := common.Max(promptTokens, common.PreConsumedQuota)
		if meta.MaxTokens != 0 {
			preConsumedTokens += meta.MaxTokens
		}
		var success bool
		var matchName string
		modelRatio, success, matchName = ratio_setting.GetModelRatio(billingModelName)
		if !success {
			acceptUnsetRatio := false
			if info.UserSetting.AcceptUnsetRatioModel {
				acceptUnsetRatio = true
			}
			if !acceptUnsetRatio {
				return hosttypes.PriceData{}, modelPriceNotConfiguredError(matchName, info.UserId)
			}
		}
		completionRatio = ratio_setting.GetCompletionRatio(billingModelName)
		cacheRatio, _ = ratio_setting.GetCacheRatio(billingModelName)
		cacheCreationRatio, _ = ratio_setting.GetCreateCacheRatio(billingModelName)
		cacheCreationRatio5m = cacheCreationRatio
		// 固定1h和5min缓存写入价格的比例
		cacheCreationRatio1h = cacheCreationRatio * claudeCacheCreation1hMultiplier
		imageRatio, _ = ratio_setting.GetImageRatio(billingModelName)
		audioRatio = ratio_setting.GetAudioRatio(billingModelName)
		audioCompletionRatio = ratio_setting.GetAudioCompletionRatio(billingModelName)
		ratio := modelRatio * groupRatioInfo.GroupRatio
		quota, err := common.QuotaFromFloatStrict(float64(preConsumedTokens) * ratio)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		preConsumedQuota = quota
		if _, image := info.Request.(*dto.ImageRequest); image {
			info.ImageQuotaBeforeGroup = float64(preConsumedTokens) * modelRatio
		}
	} else {
		if meta.ImagePriceRatio != 0 {
			modelPrice = modelPrice * meta.ImagePriceRatio
		}
		if _, image := info.Request.(*dto.ImageRequest); image {
			info.ImageQuotaBeforeGroup = modelPrice * common.QuotaPerUnit
		}
	}

	// check if free model pre-consume is disabled
	if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
		// if model price or ratio is 0, do not pre-consume quota
		if groupRatioInfo.GroupRatio == 0 {
			preConsumedQuota = 0
			freeModel = true
		} else if usePrice {
			if modelPrice == 0 {
				preConsumedQuota = 0
				freeModel = true
			}
		} else {
			if modelRatio == 0 {
				preConsumedQuota = 0
				freeModel = true
			}
		}
	}

	priceData := hosttypes.PriceData{
		FreeModel:            freeModel,
		ModelPrice:           modelPrice,
		ModelRatio:           modelRatio,
		CompletionRatio:      completionRatio,
		GroupRatioInfo:       groupRatioInfo,
		UsePrice:             usePrice,
		CacheRatio:           cacheRatio,
		ImageRatio:           imageRatio,
		AudioRatio:           audioRatio,
		AudioCompletionRatio: audioCompletionRatio,
		CacheCreationRatio:   cacheCreationRatio,
		CacheCreation5mRatio: cacheCreationRatio5m,
		CacheCreation1hRatio: cacheCreationRatio1h,
		QuotaToPreConsume:    preConsumedQuota,
	}
	if usePrice {
		for name, ratio := range meta.BillingRatios {
			priceData.AddOtherRatio(name, ratio)
		}
	}
	if request, image := info.Request.(*dto.ImageRequest); image {
		channelType := common.GetContextKeyInt(c, constant.ContextKeyChannelType)
		count, err := request.ImageCount(channelType == constant.ChannelTypeAli)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		if usePrice || channelType == constant.ChannelTypeAli {
			priceData.AddOtherRatio("n", float64(count))
		}
		if channelType == constant.ChannelTypeAli && request.BillingParameters != nil && request.BillingParameters.PromptExtend != nil && *request.BillingParameters.PromptExtend {
			// Resolve only routing identity; do not initialize ChannelMeta on the
			// real request, which also distinguishes the first channel attempt.
			mapped := &relaycommon.RelayInfo{OriginModelName: info.OriginModelName, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: info.OriginModelName}}
			if err := ModelMappedHelper(c, mapped, nil); err != nil {
				return hosttypes.PriceData{}, err
			}
			if strings.Contains(mapped.UpstreamModelName, "z-image") {
				priceData.AddOtherRatio("prompt_extend", common.ZImagePromptExtendMultiplier)
			}
		}
		if !usePrice {
			quota, err := common.QuotaFromFloatStrict(priceData.ApplyOtherRatiosToFloat(info.ImageQuotaBeforeGroup * groupRatioInfo.GroupRatio))
			if err != nil {
				return hosttypes.PriceData{}, err
			}
			priceData.QuotaToPreConsume = quota
		}
	}
	if usePrice {
		quotaToPreConsume := priceData.ApplyOtherRatiosToFloat(modelPrice * common.QuotaPerUnit * groupRatioInfo.GroupRatio)
		quota, err := common.QuotaFromFloatStrict(quotaToPreConsume)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		priceData.QuotaToPreConsume = quota
	}

	if common.DebugEnabled {
		logger.LogDebug(c, "model_price_helper result: %s", priceData.ToSetting())
	}
	info.PriceData = priceData
	return priceData, nil
}

// ModelPriceHelperPerCall 按次/按量计费的 PriceHelper (MJ、Task)
func ModelPriceHelperPerCall(c *gin.Context, info *relaycommon.RelayInfo) (hosttypes.PriceData, error) {
	groupRatioInfo := HandleGroupRatio(c, info)

	modelPrice, success := ratio_setting.GetModelPrice(info.OriginModelName, true)
	usePrice := success
	var modelRatio float64

	if userModelPrice, ok := getUserPerCallModelPrice(info); ok {
		modelPrice = userModelPrice
		usePrice = true
		groupRatioInfo.GroupRatio = 1
		groupRatioInfo.GroupSpecialRatio = 1
		groupRatioInfo.HasSpecialRatio = true
	} else if !success {
		defaultPrice, ok := ratio_setting.GetDefaultModelPriceMap()[info.OriginModelName]
		if ok {
			modelPrice = defaultPrice
			usePrice = true
		} else {
			var ratioSuccess bool
			var matchName string
			modelRatio, ratioSuccess, matchName = ratio_setting.GetModelRatio(info.OriginModelName)
			acceptUnsetRatio := false
			if info.UserSetting.AcceptUnsetRatioModel {
				acceptUnsetRatio = true
			}
			if !ratioSuccess && !acceptUnsetRatio {
				return hosttypes.PriceData{}, modelPriceNotConfiguredError(matchName, info.UserId)
			}
		}
	}

	var quota int
	freeModel := false

	if usePrice {
		var err error
		quota, err = common.QuotaFromFloatStrict(modelPrice * common.QuotaPerUnit * groupRatioInfo.GroupRatio)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
			if groupRatioInfo.GroupRatio == 0 || modelPrice == 0 {
				quota = 0
				freeModel = true
			}
		}
	} else {
		// 按量计费：以模型倍率的一半作为预扣额度
		var err error
		quota, err = common.QuotaFromFloatStrict(modelRatio / 2 * common.QuotaPerUnit * groupRatioInfo.GroupRatio)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		modelPrice = -1
		if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
			if groupRatioInfo.GroupRatio == 0 || modelRatio == 0 {
				quota = 0
				freeModel = true
			}
		}
	}

	priceData := hosttypes.PriceData{
		FreeModel:      freeModel,
		ModelPrice:     modelPrice,
		ModelRatio:     modelRatio,
		UsePrice:       usePrice,
		Quota:          quota,
		GroupRatioInfo: groupRatioInfo,
	}
	return priceData, nil
}

func HasModelBillingConfig(modelName string) bool {
	if _, ok := ratio_setting.GetModelPrice(modelName, false); ok {
		return true
	}
	if _, ok, _ := ratio_setting.GetModelRatio(modelName); ok {
		return true
	}
	if billing_setting.GetBillingMode(modelName) != billing_setting.BillingModeTieredExpr {
		return false
	}
	expr, ok := billing_setting.GetBillingExpr(modelName)
	return ok && strings.TrimSpace(expr) != ""
}

// HasPriceOrRatioEntry reports whether name has a configured price, ratio, or
// tiered billing-mode entry after a single wildcard normalization. Self-use
// fallback does not count as a configured ratio.
func HasPriceOrRatioEntry(name string) bool {
	formatted := ratio_setting.FormatMatchingModelName(name)
	if _, ok := ratio_setting.GetModelPrice(formatted, false); ok {
		return true
	}
	if ratio_setting.HasConfiguredModelRatio(formatted) {
		return true
	}
	return billing_setting.GetBillingMode(formatted) == billing_setting.BillingModeTieredExpr
}

func resolveBillingModelName(origin string) string {
	var candidates []string
	if !reasoning.ParseModelModifiers(origin).HasModifiers() {
		candidates = append(candidates, origin)
	}
	candidates = append(candidates, hostreasoning.CanonicalBillingModelNames(origin)...)
	base := hostreasoning.BaseModelName(origin)
	candidates = append(candidates, base)

	seen := make(map[string]struct{}, len(candidates))
	matched := ""
	for _, name := range candidates {
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		if HasPriceOrRatioEntry(name) {
			matched = name
			break
		}
	}
	if matched == "" {
		matched = base
	}
	return matched
}

func modelPriceHelperTiered(c *gin.Context, info *relaycommon.RelayInfo, billingModelName string, promptTokens int, meta *types.TokenCountMeta, groupRatioInfo hosttypes.GroupRatioInfo) (hosttypes.PriceData, error) {
	exprStr, ok := billing_setting.GetBillingExpr(billingModelName)
	if !ok {
		return hosttypes.PriceData{}, fmt.Errorf("model %s is configured as tiered_expr but has no billing expression", billingModelName)
	}
	exprHash := billingexpr.ExprHashString(exprStr)
	if info.RelayFormat == types.RelayFormatOpenAIRealtime && billingexpr.UsesFixedPricingByHash(exprStr, exprHash) {
		return hosttypes.PriceData{}, fmt.Errorf("fixed pricing is not supported for Realtime requests")
	}

	estimatedCompletionTokens := meta.MaxTokens
	if estimatedCompletionTokens == 0 && groupRatioInfo.GroupRatio != 0 {
		estimatedCompletionTokens = defaultTieredPreConsumeMaxTokens
	}

	requestInput, err := ResolveIncomingBillingExprRequestInput(c, info)
	if err != nil {
		return hosttypes.PriceData{}, err
	}
	if billingexpr.UsedVarsByHash(exprStr, exprHash)["image_count"] {
		requestInput, err = ResolveImageBillingRequestInput(c, info, requestInput)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
	}

	rawCost, trace, err := billingexpr.RunExprByHashWithRequest(exprStr, exprHash, billingexpr.TokenParams{
		P:   float64(promptTokens),
		C:   float64(estimatedCompletionTokens),
		Len: float64(promptTokens),
	}, requestInput)
	if err != nil {
		return hosttypes.PriceData{}, fmt.Errorf("model %s tiered expr run failed: %w", billingModelName, err)
	}

	// Expression coefficients are $/1M tokens prices; convert to quota the same way per-call billing does.
	quotaBeforeGroup := rawCost / 1_000_000 * common.QuotaPerUnit
	preConsumedQuota, err := billingexpr.QuotaRoundStrict(quotaBeforeGroup * groupRatioInfo.GroupRatio)
	if err != nil {
		return hosttypes.PriceData{}, err
	}

	freeModel := false
	if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
		if groupRatioInfo.GroupRatio == 0 {
			preConsumedQuota = 0
			freeModel = true
		}
	}

	snapshot := &billingexpr.BillingSnapshot{
		EstimatedImageCount:       trace.ImageCount,
		BillingMode:               billing_setting.BillingModeTieredExpr,
		ModelName:                 billingModelName,
		ExprString:                exprStr,
		ExprHash:                  exprHash,
		GroupRatio:                groupRatioInfo.GroupRatio,
		EstimatedPromptTokens:     promptTokens,
		EstimatedCompletionTokens: estimatedCompletionTokens,
		EstimatedQuotaBeforeGroup: quotaBeforeGroup,
		EstimatedQuotaAfterGroup:  preConsumedQuota,
		EstimatedTier:             trace.MatchedTier,
		EstimatedBillingUnit:      trace.BillingUnit,
		EstimatedFixedPrice:       trace.FixedPrice,
		QuotaPerUnit:              common.QuotaPerUnit,
		ExprVersion:               billingexpr.ExprVersion(exprStr),
	}
	info.TieredBillingSnapshot = snapshot
	info.BillingRequestInput = &requestInput

	priceData := hosttypes.PriceData{
		FreeModel:         freeModel,
		GroupRatioInfo:    groupRatioInfo,
		QuotaToPreConsume: preConsumedQuota,
	}

	logger.LogDebug(c, "model_price_helper_tiered result: model=%s preConsume=%d quotaBeforeGroup=%.2f groupRatio=%.2f tier=%s", billingModelName, preConsumedQuota, quotaBeforeGroup, groupRatioInfo.GroupRatio, trace.MatchedTier)

	info.PriceData = priceData
	return priceData, nil
}
