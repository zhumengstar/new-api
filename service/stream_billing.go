package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

// IsImageGenerationRequest identifies image output, not vision input. Check the
// mapped identity too, because public channel aliases can hide image models.
func IsImageGenerationRequest(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	switch req := info.Request.(type) {
	case *dto.ImageRequest:
		return req != nil
	case *dto.GeneralOpenAIRequest:
		if req != nil {
			var modalities []string
			if common.Unmarshal(req.Modalities, &modalities) == nil {
				for _, modality := range modalities {
					if strings.EqualFold(modality, "image") {
						return true
					}
				}
			}
		}
	case *dto.GeminiChatRequest:
		if req != nil {
			for _, modality := range req.GenerationConfig.ResponseModalities {
				if strings.EqualFold(modality, "IMAGE") {
					return true
				}
			}
		}
	}
	if strings.HasPrefix(info.RequestURLPath, "/v1/images/") {
		return true
	}
	for _, name := range []string{info.GetOriginModelName(), info.GetBillingModelName(), info.GetUpstreamModelName()} {
		name = strings.ToLower(name)
		if (strings.HasPrefix(name, "gemini-") && strings.Contains(name, "-image")) || strings.Contains(name, "nano-banana") || strings.HasPrefix(name, "gpt-image") || strings.HasPrefix(name, "dall-e") || strings.HasPrefix(name, "imagen") || strings.HasPrefix(name, "flux") || strings.Contains(name, "seedream") {
			return true
		}
	}
	return false
}

// IsClientCanceled 判断请求是否是由下游客户端断开连接或超时主动取消
func IsClientCanceled(c *gin.Context, err error) bool {
	// 1. 核心判定：下游客户端的 HTTP 连接已断开/取消（真正的客户中断）
	if c != nil && c.Request != nil && c.Request.Context() != nil {
		if errors.Is(c.Request.Context().Err(), context.Canceled) {
			return true
		}
	}
	// 2. 检查错误是否显式标记为客户端中断（例如 499 或客户端主动挂断/reset）
	if err != nil {
		var apiErr *types.NewAPIError
		if errors.As(err, &apiErr) && apiErr != nil {
			if apiErr.StatusCode == 499 {
				return true
			}
			if apiErr.StatusCode == 504 || strings.Contains(strings.ToLower(apiErr.Error()), "first-byte timeout") {
				return false
			}
		}
		errStr := strings.ToLower(err.Error())
		if strings.Contains(errStr, "first-byte timeout") {
			return false
		}
		if strings.Contains(errStr, "client_gone") || strings.Contains(errStr, "client closed") || strings.Contains(errStr, "broken pipe") || strings.Contains(errStr, "connection reset by peer") {
			return true
		}
	}
	// 3. 如果下游客户端仍然正常连接，上游的超时或连接中断绝不是客户中断，不能转嫁给客户
	if c != nil && c.Request != nil && c.Request.Context() != nil && c.Request.Context().Err() == nil {
		return false
	}
	// 4. 当缺少下游客户端上下文时（如部分离线或测试），回退到检查 context.Canceled
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return true
		}
		errStr := strings.ToLower(err.Error())
		if strings.Contains(errStr, "context canceled") {
			return true
		}
	}
	return false
}

// ShouldSettlePartialStream 检查请求是否在流式传输期间已经部分输出，需要按实际已接收/输出的 Token 执行扣费结算（防止长请求中途中断导致 0 元免单）
func ShouldSettlePartialStream(c *gin.Context, info *relaycommon.RelayInfo, usage any) bool {
	if info == nil || (!info.IsStream && !info.ConvertNonStreamToStream) {
		return false
	}
	if c.GetBool("partial_stream_settled") {
		return false
	}
	if info.Billing != nil && info.Billing.IsSettled() {
		return false
	}

	// 1. 如果已有明确的 Token 产生
	if usage != nil {
		if u, ok := usage.(*dto.Usage); ok && u != nil {
			if u.CompletionTokens > 0 || (u.PromptTokens > 0 && info.ReceivedResponseCount > 0) {
				return true
			}
		}
	}

	// 2. 如果流式已接收到 chunks 并转发给客户端
	if info.ReceivedResponseCount > 0 {
		return true
	}

	return false
}

// HasUpstreamDeliveredContent 检查上游是否已交付有效内容（出字、返回响应头或返回有效 Chunk）
func HasUpstreamDeliveredContent(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	return !info.FirstResponseTime.IsZero() || info.ReceivedResponseCount > 0 || info.StreamContentSent || info.HasStreamContentSent()
}

// IsTimeoutError 判定错误是否为超时错误（包括网关超时、上游连接/读取超时、首字超时等）
func IsTimeoutError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	if err.StatusCode == 504 || err.StatusCode == 408 {
		return true
	}
	errStr := strings.ToLower(err.Error())
	oaiMsg := strings.ToLower(err.ToOpenAIError().Message)
	combined := errStr + " " + oaiMsg
	return strings.Contains(combined, "timeout") ||
		strings.Contains(combined, "deadline exceeded") ||
		strings.Contains(combined, "client_timeout") ||
		strings.Contains(combined, "gateway timeout") ||
		strings.Contains(combined, "first-byte timeout")
}

// ShouldSettleClientCanceled 检查是否是客户端主动断连且需要进行计费结算
func ShouldSettleClientCanceled(c *gin.Context, info *relaycommon.RelayInfo, err error) bool {
	if info == nil {
		return false
	}
	if c.GetBool("partial_stream_settled") {
		return false
	}
	if info.Billing != nil && info.Billing.IsSettled() {
		return false
	}

	// 核心安全与防误扣原则：如果非敏感词拦截，且上游尚未返回任何有效内容（未吐字/零字节/零Chunk/上游未响应），
	// 无论是因为客户端等待超时主动断连，还是上游超时/卡死，一律不扣费并退款给用户
	if !HasUpstreamDeliveredContent(info) {
		logger.LogWarn(c, fmt.Sprintf("超时或客户端断开但上游零返回: userId=%d, channelId=%d, model=%s, 按配置不予扣费并全额退款",
			info.UserId, info.GetChannelID(), info.GetOriginModelName()))
		return false
	}

	if info.StreamStatus != nil && info.StreamStatus.EndReason == relaycommon.StreamEndReasonClientGone {
		return true
	}
	if !IsClientCanceled(c, err) {
		return false
	}

	return true
}

// IsUpstreamContentFilterError 判定错误是否为上游渠道的内容风控、敏感词拦截或安全策略拒绝
func IsUpstreamContentFilterError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	oaiMsg := strings.ToLower(err.ToOpenAIError().Message)
	combined := msg + " " + oaiMsg

	// 模型正常完成推理但未产出媒体文件（如仅返回了纯文本说明），并非内容违规或安全拦截
	if strings.Contains(combined, "no_media_after_stop") || strings.Contains(combined, "no media after stop") {
		return false
	}

	// HTTP 451 (Unavailable For Legal Reasons) 均来自上游渠道端的内容/合规风控（如 prompt or image unsafe）
	if err.StatusCode == 451 {
		return true
	}
	code := strings.ToLower(string(err.GetErrorCode()))
	oaiCode := strings.ToLower(fmt.Sprintf("%v", err.ToOpenAIError().Code))

	if code == "sensitive_words_detected" || code == "prompt_blocked" || code == "content_filter" ||
		code == "prompt or image unsafe" || code == "unsafe_prompt" || code == "image_unsafe" ||
		code == "prohibited_content" || code == "image_safety" ||
		oaiCode == "sensitive_words_detected" || oaiCode == "prompt_blocked" || oaiCode == "content_filter" {
		return true
	}

	for _, marker := range []string{
		"sensitive_words_detected",
		"sensitive words",
		"prompt or image unsafe",
		"image unsafe",
		"prompt unsafe",
		"prompt was blocked",
		"blocked by safety",
		"blocked by content filter",
		"content filter",
		"safety filter",
		"content policy",
		"prohibited_content",
		"image_safety",
		"empty-content refusal",
		"declined this image request",
		"moderation",
		"sensitive content",
		"prompt rejected",
		"security policy",
		"prohibited or sensitive content",
		"prohibited content",
		"content violates usage guidelines",
		"content violates our safety guidelines",
		"violates safety policy",
		"gemini safety block",
		"gemini_block_reason",
		"sensitive_detected",
		"敏感词",
		"内容安全",
		"违规",
		"安全审查",
		"安全策略",
	} {
		if strings.Contains(combined, marker) {
			return true
		}
	}
	return false
}

// ShouldSettleSensitiveWords 检查是否为敏感词/安全审查拦截并且启用了敏感词收取输入费用
func ShouldSettleSensitiveWords(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError) bool {
	if !setting.ChargeSensitiveWordsPromptEnabled || IsImageGenerationRequest(info) {
		return false
	}
	if info == nil {
		return false
	}
	if c != nil {
		adminReason := common.GetContextKeyString(c, constant.ContextKeyAdminRejectReason)
		lowerReason := strings.ToLower(adminReason)
		if strings.Contains(lowerReason, "no_media_after_stop") || strings.Contains(lowerReason, "no media after stop") {
			return false
		}
		if strings.Contains(adminReason, "PROHIBITED_CONTENT") ||
			strings.Contains(adminReason, "SAFETY") ||
			strings.Contains(adminReason, "content_filter") ||
			strings.Contains(adminReason, "sensitive") ||
			strings.Contains(adminReason, "gemini_block_reason") ||
			strings.Contains(adminReason, "违规") ||
			strings.Contains(adminReason, "安全策略拦截") ||
			strings.Contains(adminReason, "prompt_blocked") {
			return true
		}
	}
	if apiErr == nil {
		return false
	}
	if IsUpstreamContentFilterError(apiErr) {
		return true
	}
	code := apiErr.GetErrorCode()
	if code == types.ErrorCodeSensitiveWordsDetected || code == types.ErrorCodePromptBlocked {
		return true
	}
	return false
}

// SettleSensitiveWords 对触发敏感词或上游安全审查的请求按输入（Prompt）Token 进行结算
func SettleSensitiveWords(c *gin.Context, info *relaycommon.RelayInfo, usage any, apiErr *types.NewAPIError) bool {
	if info == nil {
		return false
	}
	reason := "敏感词拦截"
	if c != nil {
		adminReason := common.GetContextKeyString(c, constant.ContextKeyAdminRejectReason)
		if adminReason != "" {
			reason = adminReason
		}
	}
	if apiErr != nil && reason == "敏感词拦截" {
		reason = apiErr.Error()
	}
	if c != nil {
		common.SetContextKey(c, constant.ContextKeyAdminRejectReason, reason)
	}
	logMsg := fmt.Sprintf("触发敏感词/安全策略拦截，按配置扣除输入(Prompt)费用: userId=%d, channelId=%d, model=%s, reason=%s",
		info.UserId, info.GetChannelID(), info.GetOriginModelName(), common.LocalLogPreview(reason))
	extraContent := []string{"触发敏感词/安全策略拦截，仅结算输入 Token"}
	return settleInterruptedRequestWithMode(c, info, usage, logMsg, extraContent, true)
}

// IsUpstreamEmptyResponseError 判定错误是否为上游已完成推理但返回空响应（如 empty response from Gemini API）
func IsUpstreamEmptyResponseError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	combined := strings.ToLower(err.Error() + " " + err.ToOpenAIError().Message)
	return strings.Contains(combined, "empty response from gemini api") ||
		strings.Contains(combined, "upstream gemini stream error: empty response") ||
		strings.Contains(combined, "empty response from")
}

// ShouldSettlePreFirstByteClientCancel 检查是否属于“已发往上游且等待 >= 3s 后下游客户端主动挂断”，需要按输入 Token 补扣防损
func ShouldSettlePreFirstByteClientCancel(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError) bool {
	if c == nil || info == nil {
		return false
	}
	if !common.GetContextKeyBool(c, "relay_final_failure") || !common.GetContextKeyBool(c, "relay_has_upstream_attempt") {
		return false
	}
	if info.StartTime.IsZero() || time.Since(info.StartTime) < 3*time.Second {
		return false
	}
	if IsTimeoutError(apiErr) {
		return false
	}
	return IsClientCanceled(c, apiErr)
}

// SettlePromptOnlyLossRecovery 对上游空响应或客户端等待后提前挂断的请求，按输入(Prompt) Token 结算防损
func SettlePromptOnlyLossRecovery(c *gin.Context, info *relaycommon.RelayInfo, usage any, reasonLabel string, detail string) bool {
	if info == nil {
		return false
	}
	logMsg := fmt.Sprintf("%s，执行输入(Prompt)Token防损补扣: userId=%d, channelId=%d, model=%s, detail=%s",
		reasonLabel, info.UserId, info.GetChannelID(), info.GetOriginModelName(), common.LocalLogPreview(detail))
	extraContent := []string{fmt.Sprintf("%s，已按输入 Token 防损补扣", reasonLabel)}
	return settleInterruptedRequestWithMode(c, info, usage, logMsg, extraContent, true)
}

// SettleInterruptedRequestIfNeeded 统一检查并结算因客户端断连或流式中途中断的请求
func SettleInterruptedRequestIfNeeded(c *gin.Context, info *relaycommon.RelayInfo, usage any, apiErr *types.NewAPIError) bool {
	// Failed image generation is refundable, including safety rejection and partial streams.
	if IsImageGenerationRequest(info) {
		return false
	}
	// 1. 敏感词/安全策略拦截：按配置正常扣除输入 Token 费用
	if ShouldSettleSensitiveWords(c, info, apiErr) {
		return SettleSensitiveWords(c, info, usage, apiErr)
	}

	// 2. 最终失败兜底防损：上游返回空响应（如 empty response from Gemini API）按输入 Token 补扣
	if c != nil && common.GetContextKeyBool(c, "relay_final_failure") && common.GetContextKeyBool(c, "relay_has_upstream_attempt") {
		if IsUpstreamEmptyResponseError(apiErr) {
			return SettlePromptOnlyLossRecovery(c, info, usage, "上游返回空响应", apiErr.Error())
		}
	}

	// 3. 非敏感词的超时场景（网关超时 504/408、上游连接读取超时等）：坚决不扣费并全额退款
	if IsTimeoutError(apiErr) {
		logger.LogWarn(c, fmt.Sprintf("捕获到超时错误且非敏感词拦截: userId=%d, channelId=%d, model=%s, err=%v, 按配置不予扣费并全额退款",
			info.UserId, info.GetChannelID(), info.GetOriginModelName(), apiErr))
		return false
	}

	// 4. 上游未产生任何有效返回（未吐字/零字节/零Chunk）
	if !HasUpstreamDeliveredContent(info) {
		// 若确系已发往上游等待 >= 3s 后下游客户端主动断开，按输入 Token 防损补扣
		if ShouldSettlePreFirstByteClientCancel(c, info, apiErr) {
			detail := "client_canceled"
			if apiErr != nil {
				detail = apiErr.Error()
			}
			return SettlePromptOnlyLossRecovery(c, info, usage, "客户端等待>=3s后主动断开", detail)
		}
		return false
	}

	// 5. 客户端中断但上游已交付有效内容：按实际交付结算防白嫖
	if ShouldSettleClientCanceled(c, info, apiErr) {
		return SettleClientCanceled(c, info, usage, apiErr)
	}

	// 6. 流式中途中断但已输出内容：按实际输出结算
	if ShouldSettlePartialStream(c, info, usage) {
		return SettlePartialStream(c, info, usage, apiErr)
	}
	return false
}

// settleInterruptedRequest 统一执行中断请求的扣费结算与日志记录（客户中断由客户按实际消耗买单）
func settleInterruptedRequest(c *gin.Context, info *relaycommon.RelayInfo, usage any, logMsg string, extraContent []string) bool {
	return settleInterruptedRequestWithMode(c, info, usage, logMsg, extraContent, false)
}

func settleInterruptedRequestWithMode(c *gin.Context, info *relaycommon.RelayInfo, usage any, logMsg string, extraContent []string, isSensitive bool) bool {
	if IsImageGenerationRequest(info) {
		return false
	}
	if info == nil {
		return false
	}
	if c.GetBool("partial_stream_settled") {
		return true
	}
	if info.Billing != nil && info.Billing.IsSettled() {
		return true
	}

	var u *dto.Usage
	if usage != nil {
		if actualUsage, ok := usage.(*dto.Usage); ok && actualUsage != nil {
			u = actualUsage
		}
	}
	if u == nil {
		u = &dto.Usage{}
	}

	if u.PromptTokens == 0 {
		u.PromptTokens = max(0, info.GetEstimatePromptTokens())
	}
	// 敏感词/安全审查场景：若未吐字给客户端，输出 tokens 严格计为 0，仅正常扣除输入 Prompt Token 费用
	if isSensitive && !info.HasStreamContentSent() {
		u.CompletionTokens = 0
	} else if u.CompletionTokens == 0 && info.ReceivedResponseCount > 0 {
		// 如果经过流式传输但未统计到 completion tokens，按接收到的 chunk 数进行保底统计（每个 chunk 估算 15 tokens），并防止溢出
		u.CompletionTokens = max(1, min(info.ReceivedResponseCount*15, 1<<30))
	}
	if u.TotalTokens == 0 || u.TotalTokens < u.PromptTokens+u.CompletionTokens {
		u.TotalTokens = u.PromptTokens + u.CompletionTokens
	}
	if u.BillingUsage != nil && u.CompletionTokens > 0 {
		u.BillingUsage = dto.CloneBillingUsageWithEstimatedCompletion(u.BillingUsage, u.CompletionTokens)
	}

	logger.LogWarn(c, logMsg)

	var containAudioTokens = u.CompletionTokenDetails.AudioTokens > 0 || u.PromptTokensDetails.AudioTokens > 0
	var containsAudioRatios = ratio_setting.ContainsAudioRatio(info.OriginModelName) || ratio_setting.ContainsAudioCompletionRatio(info.OriginModelName)

	if containAudioTokens && containsAudioRatios {
		PostAudioConsumeQuota(c, info, u, "")
	} else {
		PostTextConsumeQuota(c, info, u, extraContent)
	}

	// 标记已结算，确保后续的 defer Refund 不会退费，避免重复记录 0 额度错误日志
	c.Set("partial_stream_settled", true)
	common.SetContextKey(c, constant.ContextKeyErrorLogRecorded, true)
	return true
}

// SettlePartialStream 对中途中断的流式请求按实际产生的 Token 进行强制结算并记录日志
func SettlePartialStream(c *gin.Context, info *relaycommon.RelayInfo, usage any, apiErr *types.NewAPIError) bool {
	if info == nil {
		return false
	}
	errMsg := "上游中途异常中断"
	if apiErr != nil {
		errMsg = fmt.Sprintf("上游异常中断(%d): %s", apiErr.StatusCode, common.LocalLogPreview(apiErr.Error()))
	}
	extraContent := []string{fmt.Sprintf("流式中途异常中断，已按实际输出结算 [%s]", errMsg)}
	logMsg := fmt.Sprintf("流式请求中途中断但已输出内容，执行保底按实结算: userId=%d, channelId=%d, model=%s, reason=%s",
		info.UserId, info.ChannelId, info.OriginModelName, errMsg)

	return settleInterruptedRequest(c, info, usage, logMsg, extraContent)
}

// SettleClientCanceled 对客户端主动取消/断开连接的请求进行按实扣费结算（防止客户端超时断连导致0元免单）
func SettleClientCanceled(c *gin.Context, info *relaycommon.RelayInfo, usage any, apiErr *types.NewAPIError) bool {
	if info == nil {
		return false
	}
	if info.StreamStatus == nil {
		info.StreamStatus = relaycommon.NewStreamStatus()
	}
	var endErr error
	if c != nil && c.Request != nil && c.Request.Context() != nil && c.Request.Context().Err() != nil {
		endErr = c.Request.Context().Err()
	} else if apiErr != nil {
		endErr = apiErr
	} else {
		endErr = errors.New("context canceled")
	}
	info.StreamStatus.ForceEndReason(relaycommon.StreamEndReasonClientGone, endErr)

	extraContent := []string{"客户端主动断开连接，按已消耗Token结算"}
	logMsg := fmt.Sprintf("客户端主动断开连接(499)，执行按实扣费结算: userId=%d, channelId=%d, model=%s",
		info.UserId, info.ChannelId, info.OriginModelName)

	return settleInterruptedRequest(c, info, usage, logMsg, extraContent)
}
