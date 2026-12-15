package service

import (
	"encoding/base64"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// ToolSurchargeItem is one billable tool-call line for consume logs.
type ToolSurchargeItem struct {
	Name  string  `json:"name"`
	Count int     `json:"count"`
	Price float64 `json:"price"`
}

func appendToolSurchargeLogInfo(other *model.LogOther, items []ToolSurchargeItem) {
	if len(items) == 0 {
		return
	}
	other.SetPublic("tool_surcharges", items)
}

type textQuotaSummary struct {
	PromptTokens           int
	CompletionTokens       int
	TotalTokens            int
	CacheTokens            int
	CacheCreationTokens    int
	CacheCreationTokens5m  int
	CacheCreationTokens1h  int
	ImageTokens            int
	AudioTokens            int
	ModelName              string
	TokenName              string
	UseTimeSeconds         int64
	CompletionRatio        float64
	CacheRatio             float64
	ImageRatio             float64
	ModelRatio             float64
	GroupRatio             float64
	ModelPrice             float64
	CacheCreationRatio     float64
	CacheCreationRatio5m   float64
	CacheCreationRatio1h   float64
	Quota                  int
	IsClaudeUsageSemantic  bool
	UsageSemantic          string
	AudioInputPrice        float64
	ToolSurchargeItems     []ToolSurchargeItem
	ToolCallSurchargeQuota decimal.Decimal
	FixedPriceBilling      bool
}

// hasBillableUsage reports whether this request should incur any charge.
// A request can carry zero tokens yet still be billable via a tool-call
// surcharge (e.g. /v1/alpha/search returns no usage but bills one web_search
// call), so token count alone is not sufficient to decide.
func (s *textQuotaSummary) hasBillableUsage() bool {
	return s.FixedPriceBilling || s.TotalTokens > 0 || !s.ToolCallSurchargeQuota.IsZero()
}

func cacheWriteTokensTotal(summary textQuotaSummary) int {
	if summary.CacheCreationTokens5m > 0 || summary.CacheCreationTokens1h > 0 {
		splitCacheWriteTokens := summary.CacheCreationTokens5m + summary.CacheCreationTokens1h
		if summary.CacheCreationTokens > splitCacheWriteTokens {
			return summary.CacheCreationTokens
		}
		return splitCacheWriteTokens
	}
	return summary.CacheCreationTokens
}

func isLegacyClaudeDerivedOpenAIUsage(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) bool {
	if relayInfo == nil || usage == nil {
		return false
	}
	if relayInfo.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		return false
	}
	if usage.UsageSource != "" || usage.UsageSemantic != "" {
		return false
	}
	return usage.ClaudeCacheCreation5mTokens > 0 || usage.ClaudeCacheCreation1hTokens > 0
}

func collectToolSurchargeItem(items []ToolSurchargeItem, name string, count int, modelName string) []ToolSurchargeItem {
	if count <= 0 {
		return items
	}
	price := operation_setting.GetToolPriceForModel(name, modelName)
	if price <= 0 || math.IsNaN(price) || math.IsInf(price, 0) {
		return items
	}
	return append(items, ToolSurchargeItem{
		Name:  name,
		Count: count,
		Price: price,
	})
}

func mergeToolSurchargeItems(items []ToolSurchargeItem) []ToolSurchargeItem {
	if len(items) == 0 {
		return nil
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Name == items[j].Name {
			return items[i].Price < items[j].Price
		}
		return items[i].Name < items[j].Name
	})

	merged := items[:0]
	for _, item := range items {
		lastIndex := len(merged) - 1
		if lastIndex >= 0 &&
			merged[lastIndex].Name == item.Name &&
			merged[lastIndex].Price == item.Price {
			if item.Count > math.MaxInt-merged[lastIndex].Count {
				common.SysError("tool surcharge call count overflow for " + item.Name)
				merged[lastIndex].Count = math.MaxInt
			} else {
				merged[lastIndex].Count += item.Count
			}
			continue
		}
		merged = append(merged, item)
	}
	return merged
}

func calculateTextToolCallSurcharge(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, summary *textQuotaSummary) decimal.Decimal {
	dGroupRatio := decimal.NewFromFloat(summary.GroupRatio)
	dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)

	var items []ToolSurchargeItem

	if relayInfo.ResponsesUsageInfo != nil {
		for name, tool := range relayInfo.ResponsesUsageInfo.BuiltInTools {
			if tool == nil {
				continue
			}
			items = collectToolSurchargeItem(items, name, tool.CallCount, summary.ModelName)
		}
	}
	if relayInfo.RelayMode != relayconstant.RelayModeResponses &&
		strings.HasSuffix(summary.ModelName, "search-preview") {
		items = collectToolSurchargeItem(items, dto.BuildInToolWebSearchPreview, 1, summary.ModelName)
	}

	items = collectToolSurchargeItem(
		items,
		dto.BuildInToolWebSearch,
		ctx.GetInt("claude_web_search_requests"),
		summary.ModelName,
	)

	if ctx.GetBool("gemini_google_search_call") {
		items = collectToolSurchargeItem(items, dto.BuildInToolGoogleSearch, 1, summary.ModelName)
	}

	summary.ToolSurchargeItems = mergeToolSurchargeItems(items)
	var surcharge decimal.Decimal
	for _, item := range summary.ToolSurchargeItems {
		surcharge = surcharge.Add(decimal.NewFromFloat(item.Price).
			Mul(decimal.NewFromInt(int64(item.Count))).
			Div(decimal.NewFromInt(1000)).
			Mul(dGroupRatio).
			Mul(dQuotaPerUnit))
	}

	return surcharge
}

// noteQuotaClamp records the first quota saturation event onto relayInfo so it
// can later be attached to the consume/task log for admin auditing. First
// non-nil clamp wins (a single request may hit multiple conversions).
func noteQuotaClamp(relayInfo *relaycommon.RelayInfo, clamp *common.QuotaClamp) {
	if clamp == nil || relayInfo == nil {
		return
	}
	if relayInfo.QuotaClamp == nil {
		relayInfo.QuotaClamp = clamp
	}
}

func composeTieredTextQuota(relayInfo *relaycommon.RelayInfo, summary textQuotaSummary, tieredQuota int, tieredResult *billingexpr.TieredResult) int {
	if summary.ToolCallSurchargeQuota.IsZero() {
		return tieredQuota
	}

	if tieredResult != nil {
		if snap := relayInfo.TieredBillingSnapshot; snap != nil {
			quota, clamp := common.QuotaFromDecimalChecked(decimal.NewFromFloat(tieredResult.ActualQuotaBeforeGroup).
				Mul(decimal.NewFromFloat(snap.GroupRatio)).
				Add(summary.ToolCallSurchargeQuota))
			noteQuotaClamp(relayInfo, clamp)
			return quota
		}
	}

	// Saturate the final sum, not just the surcharge: tieredQuota can be near
	// MaxQuota and adding the surcharge could push the total past the
	// single-request quota policy bound.
	total, clamp := common.QuotaFromDecimalChecked(
		decimal.NewFromInt(int64(tieredQuota)).Add(summary.ToolCallSurchargeQuota),
	)
	noteQuotaClamp(relayInfo, clamp)
	return total
}

func isAntiGravityGroupName(group string) bool {
	if group == "" {
		return false
	}
	g := strings.ToLower(strings.TrimSpace(group))
	if g == "cc反重力按量" || strings.Contains(g, "反重力按量") {
		return true
	}
	// 兼容用户自定义修改的任何 CC/Claude/Opus 按量或无缓存分组（如 "cc opus4.6按量", "cc按量", "无缓存" 等）
	if strings.Contains(g, "按量") && (strings.Contains(g, "cc") || strings.Contains(g, "反重力") || strings.Contains(g, "opus") || strings.Contains(g, "claude") || strings.Contains(g, "anti")) {
		return true
	}
	if strings.Contains(g, "无缓存") || strings.Contains(g, "no-cache") || strings.Contains(g, "nocache") {
		return true
	}
	return false
}

func IsCCAntiGravityGroup(relayInfo *relaycommon.RelayInfo) bool {
	if relayInfo == nil {
		return false
	}
	if orig := strings.TrimSpace(relayInfo.GetOriginModelName()); orig != "" {
		if common.ShouldNoCacheForRequest(orig, relayInfo.RequestId) {
			return true
		}
	} else if common.ShouldNoCacheForRequest(relayInfo.GetBillingModelName(), relayInfo.RequestId) {
		return true
	}
	if relayInfo.ChannelMeta != nil && relayInfo.ChannelOtherSettings.StripClaudeResponseCache {
		return true
	}
	// 严格以本次请求实际使用的分组 UsingGroup 为准，避免用户拥有多分组权限（如 "default,cc opus4.6按量,Gemini组"）时误伤 Gemini组 等正常缓存分组
	if strings.TrimSpace(relayInfo.UsingGroup) != "" {
		return isAntiGravityGroupName(relayInfo.UsingGroup)
	}
	// 若 UsingGroup 为空且 UserGroup 为逗号分隔多分组串，不误判
	if strings.Contains(relayInfo.UserGroup, ",") {
		return false
	}
	return isAntiGravityGroupName(relayInfo.UserGroup)
}

func isCCAntiGravityGroup(relayInfo *relaycommon.RelayInfo) bool {
	return IsCCAntiGravityGroup(relayInfo)
}

var reCacheTerms = regexp.MustCompile(`\s*\+\s*(cr|cc|cc1h)\s*\*\s*[\d\.]+(?:e[+-]?\d+)?(?:\s*/\s*[\d\.]+(?:e[+-]?\d+)?)?`)

func cleanExprForNoCache(expr string) string {
	if expr == "" {
		return expr
	}
	return reCacheTerms.ReplaceAllString(expr, "")
}

// calculateTextQuotaSummary expects a usage already remapped by
// effectiveBillingUsage; PostTextConsumeQuota performs that remap once and shares
// the result with tiered billing, affinity observation and logging.
func calculateTextQuotaSummary(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage) textQuotaSummary {
	summary := textQuotaSummary{
		ModelName:            relayInfo.GetBillingModelName(),
		TokenName:            ctx.GetString("token_name"),
		UseTimeSeconds:       time.Now().Unix() - relayInfo.StartTime.Unix(),
		CompletionRatio:      relayInfo.PriceData.CompletionRatio,
		CacheRatio:           relayInfo.PriceData.CacheRatio,
		ImageRatio:           relayInfo.PriceData.ImageRatio,
		ModelRatio:           relayInfo.PriceData.ModelRatio,
		GroupRatio:           relayInfo.PriceData.GroupRatioInfo.GroupRatio,
		ModelPrice:           relayInfo.PriceData.ModelPrice,
		CacheCreationRatio:   relayInfo.PriceData.CacheCreationRatio,
		CacheCreationRatio5m: relayInfo.PriceData.CacheCreation5mRatio,
		CacheCreationRatio1h: relayInfo.PriceData.CacheCreation1hRatio,
		UsageSemantic:        usageSemanticFromUsage(relayInfo, usage),
	}
	summary.IsClaudeUsageSemantic = summary.UsageSemantic == "anthropic"

	if usage == nil {
		usage = &dto.Usage{
			PromptTokens:     relayInfo.GetEstimatePromptTokens(),
			CompletionTokens: 0,
			TotalTokens:      relayInfo.GetEstimatePromptTokens(),
		}
	}

	summary.PromptTokens = usage.PromptTokens
	summary.CompletionTokens = usage.CompletionTokens
	// 若因客户端断开/上游未返回 usage 而走了本地兜底估算（local_count_tokens），
	// 且路由阶段扫描请求体得到的真实输入估算显著大于兜底值（如 Gemini 本地 count_tokens 漏算大块内容导致 47K 被估成 275），
	// 使用路由估算值兜底计费，彻底避免大单走按次扣费却按极小 Token 结算亏损。
	if ctx != nil && common.GetContextKeyBool(ctx, constant.ContextKeyLocalCountTokens) {
		if routingEst := ctx.GetInt("routing_estimated_input_tokens"); routingEst >= 1000 && routingEst > summary.PromptTokens*2 {
			summary.PromptTokens = routingEst
		}
	}
	summary.TotalTokens = summary.PromptTokens + summary.CompletionTokens
	summary.CacheTokens = usage.PromptTokensDetails.CachedTokens
	summary.CacheCreationTokens = usage.PromptTokensDetails.CacheCreationTokensTotal()
	summary.CacheCreationTokens5m = usage.ClaudeCacheCreation5mTokens
	summary.CacheCreationTokens1h = usage.ClaudeCacheCreation1hTokens
	summary.ImageTokens = usage.PromptTokensDetails.ImageTokens
	summary.AudioTokens = usage.PromptTokensDetails.AudioTokens
	legacyClaudeDerived := isLegacyClaudeDerivedOpenAIUsage(relayInfo, usage)
	isOpenRouterClaudeBilling := relayInfo.ChannelMeta != nil &&
		relayInfo.ChannelType == constant.ChannelTypeOpenRouter &&
		summary.IsClaudeUsageSemantic

	if isOpenRouterClaudeBilling {
		summary.PromptTokens -= summary.CacheTokens
		isUsingCustomSettings := relayInfo.PriceData.UsePrice || hasCustomModelRatio(summary.ModelName, relayInfo.PriceData.ModelRatio)
		if summary.CacheCreationTokens == 0 && relayInfo.PriceData.CacheCreationRatio != 1 && usage.Cost != 0 && !isUsingCustomSettings {
			maybeCacheCreationTokens := CalcOpenRouterCacheCreateTokens(*usage, relayInfo.PriceData)
			if maybeCacheCreationTokens >= 0 && summary.PromptTokens >= maybeCacheCreationTokens {
				summary.CacheCreationTokens = maybeCacheCreationTokens
			}
		}
		summary.PromptTokens -= summary.CacheCreationTokens
	}

	if isCCAntiGravityGroup(relayInfo) {
		// cc反重力按量组：只计算输入输出，且日志不展示缓存读写，费用也只记录输入输出
		// 将所有缓存输入完整合并入 PromptTokens，清零所有缓存 Token
		if summary.IsClaudeUsageSemantic {
			summary.PromptTokens = summary.PromptTokens + summary.CacheTokens + summary.CacheCreationTokens
		} else if summary.PromptTokens < summary.CacheTokens+summary.CacheCreationTokens {
			summary.PromptTokens = summary.PromptTokens + summary.CacheTokens + summary.CacheCreationTokens
		}
		summary.CacheTokens = 0
		summary.CacheCreationTokens = 0
		summary.CacheCreationTokens5m = 0
		summary.CacheCreationTokens1h = 0
		summary.TotalTokens = summary.PromptTokens + summary.CompletionTokens
	}

	dPromptTokens := decimal.NewFromInt(int64(summary.PromptTokens))
	dCacheTokens := decimal.NewFromInt(int64(summary.CacheTokens))
	dAudioTokens := decimal.NewFromInt(int64(summary.AudioTokens))
	dCompletionTokens := decimal.NewFromInt(int64(summary.CompletionTokens))
	dCachedCreationTokens := decimal.NewFromInt(int64(summary.CacheCreationTokens))
	dCompletionRatio := decimal.NewFromFloat(summary.CompletionRatio)
	dCacheRatio := decimal.NewFromFloat(summary.CacheRatio)
	dModelRatio := decimal.NewFromFloat(summary.ModelRatio)
	dGroupRatio := decimal.NewFromFloat(summary.GroupRatio)
	dModelPrice := decimal.NewFromFloat(summary.ModelPrice)
	dCacheCreationRatio := decimal.NewFromFloat(summary.CacheCreationRatio)
	dCacheCreationRatio5m := decimal.NewFromFloat(summary.CacheCreationRatio5m)
	dCacheCreationRatio1h := decimal.NewFromFloat(summary.CacheCreationRatio1h)
	dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)

	ratio := dModelRatio.Mul(dGroupRatio)
	summary.ToolCallSurchargeQuota = calculateTextToolCallSurcharge(ctx, relayInfo, &summary)

	var audioInputQuota decimal.Decimal
	if !relayInfo.PriceData.UsePrice {
		baseTokens := dPromptTokens

		var cachedTokensWithRatio decimal.Decimal
		if !dCacheTokens.IsZero() {
			if !summary.IsClaudeUsageSemantic && !legacyClaudeDerived {
				baseTokens = baseTokens.Sub(dCacheTokens)
			}
			cachedTokensWithRatio = dCacheTokens.Mul(dCacheRatio)
		}

		var cachedCreationTokensWithRatio decimal.Decimal
		hasSplitCacheCreationTokens := summary.CacheCreationTokens5m > 0 || summary.CacheCreationTokens1h > 0
		if !dCachedCreationTokens.IsZero() || hasSplitCacheCreationTokens {
			if !summary.IsClaudeUsageSemantic && !legacyClaudeDerived {
				baseTokens = baseTokens.Sub(dCachedCreationTokens)
				cachedCreationTokensWithRatio = dCachedCreationTokens.Mul(dCacheCreationRatio)
			} else {
				remaining := max(summary.CacheCreationTokens-summary.CacheCreationTokens5m-summary.CacheCreationTokens1h, 0)
				cachedCreationTokensWithRatio = decimal.NewFromInt(int64(remaining)).Mul(dCacheCreationRatio)
				cachedCreationTokensWithRatio = cachedCreationTokensWithRatio.Add(decimal.NewFromInt(int64(summary.CacheCreationTokens5m)).Mul(dCacheCreationRatio5m))
				cachedCreationTokensWithRatio = cachedCreationTokensWithRatio.Add(decimal.NewFromInt(int64(summary.CacheCreationTokens1h)).Mul(dCacheCreationRatio1h))
			}
		}

		// Image tokens are included directly in prompt tokens and billed under base tokens;
		// no separate image ratio or image-specific token surcharge.

		if !dAudioTokens.IsZero() {
			summary.AudioInputPrice = operation_setting.GetGeminiInputAudioPricePerMillionTokens(summary.ModelName)
			if summary.AudioInputPrice > 0 {
				baseTokens = baseTokens.Sub(dAudioTokens)
				audioInputQuota = decimal.NewFromFloat(summary.AudioInputPrice).
					Div(decimal.NewFromInt(1000000)).Mul(dAudioTokens).Mul(dGroupRatio).Mul(dQuotaPerUnit)
			}
		}

		// OpenAI cache-write usage reports unadjusted prefix counts, so
		// cached_tokens + cache_write_tokens can exceed prompt_tokens and the
		// remainder can go negative. Clamp at zero so overlap never turns into
		// a negative base charge.
		if baseTokens.IsNegative() {
			baseTokens = decimal.Zero
		}

		promptQuota := baseTokens.Add(cachedTokensWithRatio).Add(cachedCreationTokensWithRatio)
		completionQuota := dCompletionTokens.Mul(dCompletionRatio)
		quotaCalculateDecimal := promptQuota.Add(completionQuota).Mul(ratio)
		quotaCalculateDecimal = quotaCalculateDecimal.Add(audioInputQuota)
		quotaCalculateDecimal = relayInfo.PriceData.ApplyOtherRatiosToDecimal(quotaCalculateDecimal)
		quotaCalculateDecimal = quotaCalculateDecimal.Add(summary.ToolCallSurchargeQuota)

		if !ratio.IsZero() && quotaCalculateDecimal.LessThanOrEqual(decimal.Zero) {
			quotaCalculateDecimal = decimal.NewFromInt(1)
		}
		quota, clamp := common.QuotaFromDecimalChecked(quotaCalculateDecimal)
		summary.Quota = quota
		noteQuotaClamp(relayInfo, clamp)
	} else {
		quotaCalculateDecimal := dModelPrice.Mul(dQuotaPerUnit).Mul(dGroupRatio)
		quotaCalculateDecimal = quotaCalculateDecimal.Add(audioInputQuota)
		quotaCalculateDecimal = relayInfo.PriceData.ApplyOtherRatiosToDecimal(quotaCalculateDecimal)
		quotaCalculateDecimal = quotaCalculateDecimal.Add(summary.ToolCallSurchargeQuota)
		quota, clamp := common.QuotaFromDecimalChecked(quotaCalculateDecimal)
		summary.Quota = quota
		noteQuotaClamp(relayInfo, clamp)
	}

	if !summary.hasBillableUsage() {
		summary.Quota = 0
	} else if !ratio.IsZero() && summary.Quota == 0 {
		summary.Quota = 1
	}

	return summary
}

func usageSemanticFromUsage(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) string {
	if usage != nil && usage.UsageSemantic != "" {
		return usage.UsageSemantic
	}
	if relayInfo != nil && relayInfo.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		return "anthropic"
	}
	return "openai"
}

func PostTextConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage, extraContent []string) {
	// Some adapters return usage alongside a blocked/failed HTTP 200 response.
	// Refund before either fixed-price or token-based settlement can run.
	if IsImageGenerationRequest(relayInfo) {
		failed := common.GetContextKeyString(ctx, constant.ContextKeyAdminRejectReason) != ""
		if status := relayInfo.StreamStatus; status != nil {
			failed = failed || status.HasErrors() || (status.EndReason != relaycommon.StreamEndReasonNone && !status.IsNormalEnd())
		}
		if failed {
			if relayInfo.Billing != nil {
				relayInfo.Billing.Refund(ctx)
			}
			logger.LogWarn(ctx, "image generation failed; billing skipped and reservation refunded")
			return
		}
	}

	originUsage := usage
	billingUsage := effectiveBillingUsage(usage)
	if usage == nil {
		extraContent = append(extraContent, "上游无计费信息")
	}

	// 场景 5 保底：上游超时或未返回 Usage（或返回空 usage / 0 tokens）时，按本地估算 Prompt Tokens 兜底扣费，避免免单
	if relayInfo != nil && (billingUsage == nil || (billingUsage.TotalTokens == 0 && billingUsage.PromptTokens == 0 && billingUsage.CompletionTokens == 0)) {
		estimatePrompt := relayInfo.GetEstimatePromptTokens()
		if estimatePrompt > 0 {
			if billingUsage == nil {
				billingUsage = &dto.Usage{
					PromptTokens: estimatePrompt,
					TotalTokens:  estimatePrompt,
				}
				usage = billingUsage
			} else {
				billingUsage.PromptTokens = estimatePrompt
				billingUsage.TotalTokens = estimatePrompt
			}
			extraContent = append(extraContent, "上游未返回有效计费信息（可能超时），按输入估算Token保底扣费")
			logger.LogWarn(ctx, fmt.Sprintf("upstream usage missing or 0, fallback to estimate prompt tokens: %d, model: %s, userId: %d",
				estimatePrompt, relayInfo.GetBillingModelName(), relayInfo.UserId))
		}
	} else if relayInfo != nil && billingUsage != nil {
		// 场景 5b 保底：部分官逆/按次上游（如 Count-[官]）会漏报 tools/system/历史对话导致上游返回的 prompt_tokens 远低于本地真实估算（如 2.5万 -> 344），
		// 若直接按上游漏报值结算会导致按量收 $0.0016 却付上游 $0.025 的严重倒挂；按本地估算的 90% 保底修正输入 Token。
		estimatePrompt := relayInfo.GetEstimatePromptTokens()
		upModel := strings.ToLower(relayInfo.GetUpstreamModelName())
		isWebReverseUpstream := strings.Contains(upModel, "[官") || strings.Contains(upModel, "[vt") || strings.Contains(upModel, "count-[")
		if estimatePrompt >= 1000 && billingUsage.PromptTokens > 0 && billingUsage.PromptTokens*2 < estimatePrompt && isWebReverseUpstream {
			floorPrompt := int(float64(estimatePrompt) * 0.90)
			if floorPrompt > billingUsage.PromptTokens {
				logger.LogWarn(ctx, fmt.Sprintf("upstream prompt_tokens under-reported (%d < 50%% of est %d) on web-reverse %s, clamping billing prompt_tokens to %d (userId=%d)",
					billingUsage.PromptTokens, estimatePrompt, relayInfo.GetUpstreamModelName(), floorPrompt, relayInfo.UserId))
				billingUsage.PromptTokens = floorPrompt
				billingUsage.TotalTokens = billingUsage.PromptTokens + billingUsage.CompletionTokens
				extraContent = append(extraContent, fmt.Sprintf("上游漏报输入Token，按本地估算90%%(%d)保底计费", floorPrompt))
			}
		}
	}

	if originUsage != nil {
		ObserveChannelAffinityUsageCacheByRelayFormat(ctx, billingUsage, relayInfo.GetFinalRequestRelayFormat())
	}
	if relayInfo != nil && billingUsage != nil && billingUsage.PromptTokens > 0 {
		// 实时在线学习闭环：反馈分词器校准（卡尔曼滤波）与条件输出分位数（LogNormal + Pinball）
		model.ObserveTokenizerCalibration(relayInfo.GetOriginModelName(), relayInfo.GetUpstreamModelName(), relayInfo.GetEstimatePromptTokens(), billingUsage.PromptTokens)
		if billingUsage.CompletionTokens > 0 {
			maxTok := 0
			if ctx != nil {
				maxTok = common.GetContextKeyInt(ctx, "output_features_max_tokens")
			}
			feat := model.RequestOutputFeatures{
				HasTools:       ctx != nil && common.GetContextKeyBool(ctx, "output_features_tools"),
				HasThinking:    relayInfo.ReasoningEffort != "" || strings.Contains(strings.ToLower(relayInfo.GetOriginModelName()), "thinking"),
				IsStream:       relayInfo.IsStream,
				MaxTokens:      maxTok,
				EstimatedInput: billingUsage.PromptTokens,
			}
			model.ObserveOutputTokensSample(relayInfo.UserId, relayInfo.GetOriginModelName(), billingUsage.CompletionTokens, feat)
		}
	}

	adminRejectReason := common.GetContextKeyString(ctx, constant.ContextKeyAdminRejectReason)
	if adminRejectReason == "" {
		for _, ec := range extraContent {
			if strings.Contains(ec, "敏感词") || strings.Contains(ec, "安全策略拦截") {
				adminRejectReason = "sensitive_words_detected"
				common.SetContextKey(ctx, constant.ContextKeyAdminRejectReason, adminRejectReason)
				break
			}
		}
	}
	if strings.Contains(adminRejectReason, "gemini_block_reason=") {
		if billingUsage != nil && billingUsage.CompletionTokens > 0 {
			extraContent = append(extraContent, "生成中途触发安全审查截断，按实际输入+已输出 Token 结算")
		} else {
			extraContent = append(extraContent, "触发安全审查拦截，仅结算输入 Token")
		}
	}
	if common.GetContextKeyBool(ctx, "context_pruned") || (ctx != nil && ctx.GetBool("context_pruned")) {
		extraContent = append(extraContent, "历史上下文超限，已自动滑动裁剪早期对话")
	}

	isClientGone := false
	if relayInfo != nil && relayInfo.StreamStatus != nil && relayInfo.StreamStatus.EndReason == relaycommon.StreamEndReasonClientGone {
		isClientGone = true
	} else if ctx != nil && ctx.Request != nil && ctx.Request.Context() != nil && ctx.Request.Context().Err() != nil {
		if billingUsage == nil || billingUsage.CompletionTokens == 0 || (relayInfo != nil && relayInfo.StreamStatus != nil && relayInfo.StreamStatus.EndReason != relaycommon.StreamEndReasonDone) {
			isClientGone = true
			if relayInfo != nil {
				if relayInfo.StreamStatus == nil {
					relayInfo.StreamStatus = relaycommon.NewStreamStatus()
				}
				relayInfo.StreamStatus.ForceEndReason(relaycommon.StreamEndReasonClientGone, ctx.Request.Context().Err())
			}
		}
	}

	// 针对耗时达到超时级别（>= 150秒）且无输出的空回复，或命中空候选的超时请求，统一归为客户端超时中断
	if adminRejectReason == "gemini_empty_candidates" || adminRejectReason == "client_canceled" ||
		(relayInfo != nil && !relayInfo.StartTime.IsZero() && time.Since(relayInfo.StartTime) >= 150*time.Second && (billingUsage == nil || billingUsage.CompletionTokens == 0)) {
		isClientGone = true
		adminRejectReason = "client_canceled"
		common.SetContextKey(ctx, constant.ContextKeyAdminRejectReason, "client_canceled")
	}

	if isClientGone {
		cleanExtra := make([]string, 0, len(extraContent)+1)
		for _, ec := range extraContent {
			if ec != "上游无计费信息" && !strings.Contains(ec, "上游未返回有效计费信息") && !strings.Contains(ec, "客户端") {
				cleanExtra = append(cleanExtra, ec)
			}
		}
		if relayInfo != nil && relayInfo.PriceData.UsePrice {
			cleanExtra = append(cleanExtra, "客户端主动断开连接，按次固定结算")
		} else {
			cleanExtra = append(cleanExtra, "客户端主动断开连接，按已消耗Token结算")
		}
		extraContent = cleanExtra
		common.SetContextKey(ctx, constant.ContextKeyAdminRejectReason, "client_canceled")
	}
	summary := calculateTextQuotaSummary(ctx, relayInfo, billingUsage)

	var tieredResult *billingexpr.TieredResult
	var tieredTokens billingexpr.TokenParams
	tieredBillingApplied := false
	snap := relayInfo.TieredBillingSnapshot
	// Providers normally estimate missing usage before settlement. Preserve the
	// same prompt estimate when a fixed-price expression reaches us without it;
	// its conditions must still run and may select a token-priced fallback.
	if billingUsage == nil && snap != nil && billingexpr.UsesFixedPricingByHash(snap.ExprString, snap.ExprHash) {
		billingUsage = &dto.Usage{PromptTokens: summary.PromptTokens, CompletionTokens: summary.CompletionTokens, TotalTokens: summary.TotalTokens}
	}
	if billingUsage != nil {
		var tieredUsedVars map[string]bool
		if snap := relayInfo.TieredBillingSnapshot; snap != nil {
			tieredUsedVars = billingexpr.UsedVarsByHash(snap.ExprString, snap.ExprHash)
		}
		tieredTokens = BuildTieredTokenParams(billingUsage, summary.IsClaudeUsageSemantic, tieredUsedVars)
		if isCCAntiGravityGroup(relayInfo) {
			tieredTokens.P = float64(summary.PromptTokens)
			tieredTokens.Len = float64(summary.PromptTokens)
			tieredTokens.CR = 0
			tieredTokens.CC = 0
			tieredTokens.CC1h = 0
			tieredTokens.ImgCR = 0
		} else if ctx != nil && common.GetContextKeyBool(ctx, constant.ContextKeyLocalCountTokens) && float64(summary.PromptTokens) > tieredTokens.P {
			tieredTokens.P = float64(summary.PromptTokens)
			tieredTokens.Len = float64(summary.PromptTokens)
		}
		tieredOk, tieredQuota, tieredRes := TryTieredSettle(relayInfo, tieredTokens)
		if tieredOk {
			tieredBillingApplied = true
			tieredResult = tieredRes
			summary.Quota = composeTieredTextQuota(relayInfo, summary, tieredQuota, tieredRes)
			summary.FixedPriceBilling = isFixedPriceSettlement(relayInfo, tieredRes)
			if summary.FixedPriceBilling {
				summary.AudioInputPrice = 0
			}
		}
	}

	for _, item := range summary.ToolSurchargeItems {
		q := decimal.NewFromFloat(item.Price).
			Mul(decimal.NewFromInt(int64(item.Count))).
			Div(decimal.NewFromInt(1000)).
			Mul(decimal.NewFromFloat(summary.GroupRatio)).
			Mul(decimal.NewFromFloat(common.QuotaPerUnit))
		extraContent = append(extraContent, fmt.Sprintf(
			"%s 调用 %d 次，调用花费 %s",
			item.Name,
			item.Count,
			logger.LogQuota(common.QuotaFromDecimal(q)),
		))
	}
	if summary.AudioInputPrice > 0 && summary.AudioTokens > 0 {
		q := decimal.NewFromFloat(summary.AudioInputPrice).Div(decimal.NewFromInt(1000000)).Mul(decimal.NewFromInt(int64(summary.AudioTokens))).Mul(decimal.NewFromFloat(summary.GroupRatio)).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
		extraContent = append(extraContent, fmt.Sprintf("Audio Input 花费 %s", logger.LogQuota(common.QuotaFromDecimal(q))))
	}

	if !summary.hasBillableUsage() {
		extraContent = append(extraContent, "上游没有返回计费信息，无法扣费（可能是上游超时）")
		logger.LogError(ctx, fmt.Sprintf("total tokens is 0, cannot consume quota, userId %d, channelId %d, tokenId %d, model %s， pre-consumed quota %d", relayInfo.UserId, relayInfo.GetChannelID(), relayInfo.TokenId, summary.ModelName, relayInfo.FinalPreConsumedQuota))
	} else {
		model.UpdateUserUsedQuotaAndRequestCount(relayInfo.UserId, summary.Quota)
		if relayInfo.GetChannelID() > 0 {
			model.UpdateChannelUsedQuota(relayInfo.GetChannelID(), summary.Quota)
		}
	}

	if err := SettleBilling(ctx, relayInfo, summary.Quota); err != nil {
		logger.LogError(ctx, "error settling billing: "+err.Error())
	}

	logModel := summary.ModelName
	if strings.HasPrefix(logModel, "gpt-4-gizmo") {
		logModel = "gpt-4-gizmo-*"
		extraContent = append(extraContent, fmt.Sprintf("模型 %s", summary.ModelName))
	}
	if strings.HasPrefix(logModel, "gpt-4o-gizmo") {
		logModel = "gpt-4o-gizmo-*"
		extraContent = append(extraContent, fmt.Sprintf("模型 %s", summary.ModelName))
	}

	logContent := strings.Join(extraContent, ", ")
	var other *model.LogOther
	if summary.IsClaudeUsageSemantic {
		other = GenerateClaudeOtherInfo(ctx, relayInfo,
			summary.ModelRatio, summary.GroupRatio, summary.CompletionRatio,
			summary.CacheTokens, summary.CacheRatio,
			summary.CacheCreationTokens, summary.CacheCreationRatio,
			summary.CacheCreationTokens5m, summary.CacheCreationRatio5m,
			summary.CacheCreationTokens1h, summary.CacheCreationRatio1h,
			summary.ModelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
		other.SetPublic("usage_semantic", "anthropic")
	} else {
		other = GenerateTextOtherInfo(ctx, relayInfo, summary.ModelRatio, summary.GroupRatio, summary.CompletionRatio, summary.CacheTokens, summary.CacheRatio, summary.ModelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
	}
	appendUsageBillingPathForLog(other, common.GetContextKeyBool(ctx, constant.ContextKeyLocalCountTokens), originUsage)
	if adminRejectReason != "" {
		other.SetAdmin("reject_reason", adminRejectReason)
	}
	// Image tokens billing feature removed: no separate image_output or image flag in logs
	appendToolSurchargeLogInfo(other, summary.ToolSurchargeItems)
	if summary.AudioInputPrice > 0 && summary.AudioTokens > 0 {
		other.SetPublic("audio_input_seperate_price", true)
		other.SetPublic("audio_input_token_count", summary.AudioTokens)
		other.SetPublic("audio_input_price", summary.AudioInputPrice)
	}
	if summary.CacheCreationTokens > 0 {
		other.SetPublic("cache_creation_tokens", summary.CacheCreationTokens)
		other.SetPublic("cache_creation_ratio", summary.CacheCreationRatio)
	}
	if summary.CacheCreationTokens5m > 0 {
		other.SetPublic("cache_creation_tokens_5m", summary.CacheCreationTokens5m)
		other.SetPublic("cache_creation_ratio_5m", summary.CacheCreationRatio5m)
	}
	if summary.CacheCreationTokens1h > 0 {
		other.SetPublic("cache_creation_tokens_1h", summary.CacheCreationTokens1h)
		other.SetPublic("cache_creation_ratio_1h", summary.CacheCreationRatio1h)
	}
	cacheWriteTokens := cacheWriteTokensTotal(summary)
	if cacheWriteTokens > 0 {
		// cache_write_tokens: normalized cache creation total for UI display.
		// If split 5m/1h values are present, this is their sum; otherwise it falls back
		// to cache_creation_tokens.
		other.SetPublic("cache_write_tokens", cacheWriteTokens)
	}
	if relayInfo.GetFinalRequestRelayFormat() != types.RelayFormatClaude && billingUsage != nil && billingUsage.UsageSource != "" && billingUsage.InputTokens > 0 {
		// input_tokens_total: explicit normalized total input used by the usage log UI.
		// Only write this field when upstream/current conversion has already provided a
		// reliable total input value and tagged the usage source. Do not infer it from
		// prompt/cache fields here, otherwise old upstream payloads may be double-counted.
		other.SetPublic("input_tokens_total", billingUsage.InputTokens)
	}
	if tieredBillingApplied {
		InjectTieredBillingInfo(other, relayInfo, tieredResult)

	}

	if generatedImages, exists := ctx.Get("generated_images"); exists {
		other.SetPublic("generated_images", generatedImages)
	}

	attachQuotaSaturation(ctx, relayInfo, other)

	if originUsage != nil && other != nil {
		cacheCreation := originUsage.PromptTokensDetails.CachedCreationTokens + originUsage.PromptTokensDetails.CacheWriteTokens
		if cacheCreation == 0 && (originUsage.ClaudeCacheCreation5mTokens > 0 || originUsage.ClaudeCacheCreation1hTokens > 0) {
			cacheCreation = originUsage.ClaudeCacheCreation5mTokens + originUsage.ClaudeCacheCreation1hTokens
		}
		if cacheCreation == 0 && summary.CacheCreationTokens > 0 {
			cacheCreation = summary.CacheCreationTokens
		}
		cacheRead := originUsage.PromptTokensDetails.CachedTokens
		if cacheRead == 0 && summary.CacheTokens > 0 {
			cacheRead = summary.CacheTokens
		}
		if isCCAntiGravityGroup(relayInfo) {
			other.SetAdmin("upstream_usage", map[string]interface{}{
				"prompt_tokens":         summary.PromptTokens,
				"completion_tokens":     summary.CompletionTokens,
				"total_tokens":          summary.TotalTokens,
				"cache_read_tokens":     0,
				"cache_creation_tokens": 0,
				"cache_creation_5m":     0,
				"cache_creation_1h":     0,
				"is_claude_semantic":    summary.IsClaudeUsageSemantic,
			})
		} else {
			other.SetAdmin("upstream_usage", map[string]interface{}{
				"prompt_tokens":         originUsage.PromptTokens,
				"completion_tokens":     originUsage.CompletionTokens,
				"total_tokens":          originUsage.TotalTokens,
				"cache_read_tokens":     cacheRead,
				"cache_creation_tokens": cacheCreation,
				"cache_creation_5m":     originUsage.ClaudeCacheCreation5mTokens,
				"cache_creation_1h":     originUsage.ClaudeCacheCreation1hTokens,
				"is_claude_semantic":    summary.IsClaudeUsageSemantic,
			})
		}
	}

	if isCCAntiGravityGroup(relayInfo) && other != nil {
		other.DeletePublic("cache_tokens")
		other.DeletePublic("cache_ratio")
		other.DeletePublic("cache_creation_tokens")
		other.DeletePublic("cache_creation_ratio")
		other.DeletePublic("cache_creation_tokens_5m")
		other.DeletePublic("cache_creation_ratio_5m")
		other.DeletePublic("cache_creation_tokens_1h")
		other.DeletePublic("cache_creation_ratio_1h")
		other.DeletePublic("cache_write_tokens")
		other.DeletePublic("image_cache_tokens")
		other.DeletePublic("input_tokens_total")
		if tieredBillingApplied && tieredResult != nil {
			other.SetPublic("billing_tokens", map[string]float64{
				"p": tieredTokens.P, "c": tieredTokens.C, "len": tieredTokens.Len,
			})
			if snap != nil && snap.ExprString != "" {
				cleanedExpr := cleanExprForNoCache(snap.ExprString)
				other.SetPublic("expr_b64", base64.StdEncoding.EncodeToString([]byte(cleanedExpr)))
			}
		}
	}

	if ch, chErr := model.CacheGetChannel(relayInfo.GetChannelID()); chErr == nil && ch != nil {
		actualCostUSD := model.EstimateChannelRequestCostUSD(ch, relayInfo.UsingGroup, relayInfo.GetOriginModelName(), summary.PromptTokens, summary.CompletionTokens)
		actualRevUSD := float64(summary.Quota) / common.QuotaPerUnit
		model.ObserveSettledProfitOutcome(relayInfo.GetOriginModelName(), actualRevUSD, actualCostUSD)
	}

	model.RecordConsumeLog(ctx, relayInfo.UserId, model.RecordConsumeLogParams{
		ChannelId:        relayInfo.GetChannelID(),
		PromptTokens:     summary.PromptTokens,
		CompletionTokens: summary.CompletionTokens,
		ModelName:        logModel,
		TokenName:        summary.TokenName,
		Quota:            summary.Quota,
		Content:          logContent,
		TokenId:          relayInfo.TokenId,
		UseTimeSeconds:   int(summary.UseTimeSeconds),
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	})
	gopool.Go(func() {
		perfmetrics.RecordRelaySample(relayInfo, true, int64(summary.CompletionTokens))
	})
}
