package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const (
	tinyPromptProbeMaxTokens    = 10
	tinyPromptProbeMaxPerMinute = 1
	tinyPromptProbeReplyText    = "当前服务运行正常，请勿高频探活。"
)

// shouldShortCircuitTinyPromptProbe 判断极小输入高频探活请求是否需要本地直接返回并扣费：
// 同一非管理员用户 1 分钟内最多真实放行 1 次到上游，其余探活直接本地返回提示并正常扣费，不消耗上游资源。
func shouldShortCircuitTinyPromptProbe(c *gin.Context, relayInfo *relaycommon.RelayInfo, promptTokens int) bool {
	if relayInfo == nil || relayInfo.UserId <= 0 || promptTokens <= 0 || promptTokens > tinyPromptProbeMaxTokens {
		return false
	}
	if c.GetInt("role") >= common.RoleAdminUser {
		return false
	}
	if !common.RedisEnabled || common.RDB == nil {
		return false
	}
	ctx := c.Request.Context()
	key := fmt.Sprintf("rateLimit:tinyProbe:%d", relayInfo.UserId)
	cnt, err := common.RDB.Incr(ctx, key).Result()
	if err != nil {
		return false
	}
	if cnt == 1 {
		common.RDB.Expire(ctx, key, time.Minute)
	}
	if cnt > tinyPromptProbeMaxPerMinute {
		logger.LogWarn(c, fmt.Sprintf("TINY_PROMPT_PROBE_SHORT_CIRCUIT: user=%d model=%s prompt_tokens=%d rpm_1m=%d",
			relayInfo.UserId, relayInfo.OriginModelName, promptTokens, cnt))
		return true
	}
	return false
}

// writeTinyPromptProbeResponse 按客户端请求协议（Gemini/Claude/OpenAI，流式/非流式）返回正常的礼貌文字响应
func writeTinyPromptProbeResponse(c *gin.Context, relayInfo *relaycommon.RelayInfo, promptTokens int) *dto.Usage {
	const completionTokens = 16
	usage := &dto.Usage{
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalTokens:      promptTokens + completionTokens,
	}
	modelName := relayInfo.OriginModelName
	if modelName == "" {
		modelName = "gemini-3-flash"
	}

	switch relayInfo.RelayFormat {
	case types.RelayFormatGemini:
		payload := map[string]any{
			"candidates": []map[string]any{
				{
					"content": map[string]any{
						"parts": []map[string]any{{"text": tinyPromptProbeReplyText}},
						"role":  "model",
					},
					"finishReason": "STOP",
					"index":        0,
				},
			},
			"usageMetadata": map[string]any{
				"promptTokenCount":     promptTokens,
				"candidatesTokenCount": completionTokens,
				"totalTokenCount":      promptTokens + completionTokens,
			},
			"modelVersion": modelName,
		}
		if relayInfo.IsStream {
			helper.SetEventStreamHeaders(c)
			raw, _ := json.Marshal(payload)
			c.Status(http.StatusOK)
			_, _ = c.Writer.WriteString("data: " + string(raw) + "\n\n")
			c.Writer.Flush()
		} else {
			c.JSON(http.StatusOK, payload)
		}
	case types.RelayFormatClaude:
		msgId := fmt.Sprintf("msg_%s", common.GetUUID())
		if relayInfo.IsStream {
			helper.SetEventStreamHeaders(c)
			c.Status(http.StatusOK)
			ev1, _ := json.Marshal(map[string]any{"type": "message_start", "message": map[string]any{"id": msgId, "type": "message", "role": "assistant", "model": modelName, "usage": map[string]any{"input_tokens": promptTokens, "output_tokens": 0}}})
			ev2, _ := json.Marshal(map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
			ev3, _ := json.Marshal(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": tinyPromptProbeReplyText}})
			ev4, _ := json.Marshal(map[string]any{"type": "content_block_stop", "index": 0})
			ev5, _ := json.Marshal(map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn"}, "usage": map[string]any{"output_tokens": completionTokens}})
			_, _ = c.Writer.WriteString("event: message_start\ndata: " + string(ev1) + "\n\n" +
				"event: content_block_start\ndata: " + string(ev2) + "\n\n" +
				"event: content_block_delta\ndata: " + string(ev3) + "\n\n" +
				"event: content_block_stop\ndata: " + string(ev4) + "\n\n" +
				"event: message_delta\ndata: " + string(ev5) + "\n\n" +
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			c.Writer.Flush()
		} else {
			c.JSON(http.StatusOK, map[string]any{
				"id":          msgId,
				"type":        "message",
				"role":        "assistant",
				"model":       modelName,
				"stop_reason": "end_turn",
				"content":     []map[string]any{{"type": "text", "text": tinyPromptProbeReplyText}},
				"usage": map[string]any{
					"input_tokens":  promptTokens,
					"output_tokens": completionTokens,
				},
			})
		}
	default:
		reqId := fmt.Sprintf("chatcmpl-%s", common.GetUUID())
		nowUnix := time.Now().Unix()
		if relayInfo.IsStream {
			helper.SetEventStreamHeaders(c)
			c.Status(http.StatusOK)
			chunk1, _ := json.Marshal(map[string]any{
				"id": reqId, "object": "chat.completion.chunk", "created": nowUnix, "model": modelName,
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{"role": "assistant", "content": tinyPromptProbeReplyText}, "finish_reason": nil}},
			})
			chunk2, _ := json.Marshal(map[string]any{
				"id": reqId, "object": "chat.completion.chunk", "created": nowUnix, "model": modelName,
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
				"usage":   map[string]any{"prompt_tokens": promptTokens, "completion_tokens": completionTokens, "total_tokens": promptTokens + completionTokens},
			})
			_, _ = c.Writer.WriteString("data: " + string(chunk1) + "\n\ndata: " + string(chunk2) + "\n\ndata: [DONE]\n\n")
			c.Writer.Flush()
		} else {
			c.JSON(http.StatusOK, map[string]any{
				"id": reqId, "object": "chat.completion", "created": nowUnix, "model": modelName,
				"choices": []map[string]any{{"index": 0, "message": map[string]any{"role": "assistant", "content": tinyPromptProbeReplyText}, "finish_reason": "stop"}},
				"usage":   map[string]any{"prompt_tokens": promptTokens, "completion_tokens": completionTokens, "total_tokens": promptTokens + completionTokens},
			})
		}
	}
	return usage
}

func relayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	switch info.RelayMode {
	case relayconstant.RelayModeImagesGenerations, relayconstant.RelayModeImagesEdits:
		err = relay.ImageHelper(c, info)
	case relayconstant.RelayModeAudioSpeech:
		fallthrough
	case relayconstant.RelayModeAudioTranslation:
		fallthrough
	case relayconstant.RelayModeAudioTranscription:
		err = relay.AudioHelper(c, info)
	case relayconstant.RelayModeRerank:
		err = relay.RerankHelper(c, info)
	case relayconstant.RelayModeEmbeddings:
		err = relay.EmbeddingHelper(c, info)
	case relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		err = relay.ResponsesHelper(c, info)
	case relayconstant.RelayModeAlphaSearch:
		err = relay.AlphaSearchHelper(c, info)
	default:
		err = relay.TextHelper(c, info)
	}
	return err
}

func geminiRelayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	if strings.Contains(c.Request.URL.Path, "embed") {
		err = relay.GeminiEmbeddingHandler(c, info)
	} else {
		err = relay.GeminiHelper(c, info)
	}
	return err
}

func Relay(c *gin.Context, relayFormat types.RelayFormat) {

	requestId := c.GetString(common.RequestIdKey)
	//group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	//originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)

	var (
		newAPIError *types.NewAPIError
		ws          *websocket.Conn
		relayInfo   *relaycommon.RelayInfo
	)

	if relayFormat == types.RelayFormatOpenAIRealtime {
		var err error
		ws, err = upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			helper.WssError(c, ws, types.NewError(err, types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry()).ToOpenAIError())
			return
		}
		defer ws.Close()
	}

	defer func() {
		if newAPIError != nil {
			logger.LogError(c, fmt.Sprintf("relay error: %s", common.LocalLogPreview(newAPIError.Error())))
			if isChannelBalanceExhaustedError(newAPIError) {
				newAPIError.StatusCode = http.StatusServiceUnavailable
				newAPIError.SetMessage(types.ChannelBalanceExhaustedMaskedMessage)
			}
			adminReason := common.GetContextKeyString(c, constant.ContextKeyAdminRejectReason)
			if isUpstreamContentFilterError(newAPIError) ||
				newAPIError.GetErrorCode() == types.ErrorCodeSensitiveWordsDetected ||
				newAPIError.GetErrorCode() == types.ErrorCodePromptBlocked ||
				strings.Contains(adminReason, "sensitive") ||
				strings.Contains(adminReason, "PROHIBITED_CONTENT") ||
				strings.Contains(adminReason, "SAFETY") {
				newAPIError.ResetAsSensitiveWordsError()
			}
			if !common.GetContextKeyBool(c, constant.ContextKeyErrorLogRecorded) {
				recordChannelErrorLog(c, 0, newAPIError, relayInfo)
			}
			// 实际报错信息禁止透传到下游客户端，统一使用干净的默认报错
			sanitizeClientFacingError(newAPIError)
			newAPIError.SetMessage(common.MessageWithRequestId(newAPIError.Error(), requestId))
			if !c.Writer.Written() {
				switch relayFormat {
				case types.RelayFormatOpenAIRealtime:
					helper.WssError(c, ws, newAPIError.ToOpenAIError())
				case types.RelayFormatClaude:
					c.JSON(newAPIError.StatusCode, gin.H{
						"type":  "error",
						"error": newAPIError.ToClaudeError(),
					})
				default:
					c.JSON(newAPIError.StatusCode, gin.H{
						"error": newAPIError.ToOpenAIError(),
					})
				}
			} else {
				isSensitiveErr := isUpstreamContentFilterError(newAPIError) ||
					newAPIError.GetErrorCode() == types.ErrorCodeSensitiveWordsDetected ||
					newAPIError.GetErrorCode() == types.ErrorCodePromptBlocked ||
					strings.Contains(adminReason, "sensitive") ||
					strings.Contains(adminReason, "PROHIBITED_CONTENT") ||
					strings.Contains(adminReason, "SAFETY")
				if relayFormat == types.RelayFormatOpenAIRealtime {
					helper.WssError(c, ws, newAPIError.ToOpenAIError())
				} else if isSensitiveErr {
					writeStreamSensitiveError(c, relayFormat, relayInfo, newAPIError)
				}
			}
		}
	}()

	request, err := helper.GetAndValidateRequest(c, relayFormat)
	if err != nil {
		// Map "request body too large" to 413 so clients can handle it correctly
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
		} else {
			newAPIError = types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithStatusCode(http.StatusBadRequest), types.ErrOptionWithSkipRetry())
		}
		return
	}

	var genErr error
	relayInfo, genErr = relaycommon.GenRelayInfo(c, relayFormat, request, ws)
	if genErr != nil {
		newAPIError = types.NewError(genErr, types.ErrorCodeGenRelayInfoFailed)
		return
	}

	needSensitiveCheck := setting.ShouldCheckPromptSensitiveForGroup(relayInfo.UsingGroup, relayInfo.TokenGroup, relayInfo.UserGroup)
	needCountToken := constant.CountToken || helper.IsCCAntigravityPerCallGroup(relayInfo) || service.IsGroupRequiringTokenCount(relayInfo)
	// Avoid building huge CombineText (strings.Join) when token counting and sensitive check are both disabled.
	var meta *types.TokenCountMeta
	if needSensitiveCheck || needCountToken {
		meta = request.GetTokenCountMeta()
	} else {
		meta = fastTokenCountMetaForPricing(request)
	}

	tokens, err := service.EstimateRequestToken(c, meta, relayInfo)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeCountTokenFailed)
		return
	}

	relayInfo.SetEstimatePromptTokens(tokens)
	if meta != nil {
		common.SetContextKey(c, "output_features_tools", meta.ToolsCount > 0)
		common.SetContextKey(c, "output_features_max_tokens", meta.MaxTokens)
	}

	priceData, err := helper.ModelPriceHelper(c, relayInfo, tokens, meta)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest))
		return
	}

	// common.SetContextKey(c, constant.ContextKeyTokenCountMeta, meta)

	if priceData.FreeModel {
		logger.LogInfo(c, fmt.Sprintf("模型 %s 免费，跳过预扣费", relayInfo.OriginModelName))
	} else {
		newAPIError = service.PreConsumeBilling(c, priceData.QuotaToPreConsume, relayInfo)
		if newAPIError != nil {
			return
		}
	}

	if shouldShortCircuitTinyPromptProbe(c, relayInfo, tokens) {
		probeUsage := writeTinyPromptProbeResponse(c, relayInfo, tokens)
		service.PostTextConsumeQuota(c, relayInfo, probeUsage, []string{"高频探活本地正常返回，1分钟限1次上游，请勿高频探活"})
		return
	}

	defer func() {
		// Only return quota if downstream failed and quota was actually pre-consumed
		if newAPIError != nil {
			common.SetContextKey(c, "relay_final_failure", true)
			newAPIError = service.NormalizeViolationFeeError(newAPIError)
			if !service.SettleInterruptedRequestIfNeeded(c, relayInfo, nil, newAPIError) && relayInfo.Billing != nil {
				relayInfo.Billing.Refund(c)
			}
			service.ChargeViolationFeeIfNeeded(c, relayInfo, newAPIError)
		}
	}()

	sensitiveDetected := false
	var sensitiveWords []string
	if needSensitiveCheck && meta != nil {
		sensitiveDetected, sensitiveWords = service.CheckSensitiveText(meta.CombineText)
		if sensitiveDetected {
			logger.LogWarn(c, fmt.Sprintf("user sensitive words detected: %s", strings.Join(sensitiveWords, ", ")))
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, fmt.Sprintf("sensitive_words_detected: %s", strings.Join(sensitiveWords, ", ")))
		}
	}

	retryParam := &service.RetryParam{
		Ctx:             c,
		TokenGroup:      relayInfo.TokenGroup,
		ModelName:       relayInfo.OriginModelName,
		RequestPath:     c.Request.URL.Path,
		Retry:           common.GetPointer(0),
		AllowMultiPass:  false,
		RequirePaidCost: sensitiveDetected,
	}
	relayInfo.RetryIndex = 0
	relayInfo.LastError = nil
	hasUpstreamAttempt := false
	deficitSkips := 0
	var lastCostGuardErr *types.NewAPIError
	relayLoopStartedAt := time.Now()
	if relayInfo != nil && !relayInfo.StartTime.IsZero() {
		relayLoopStartedAt = relayInfo.StartTime
	}
	const maxRelayRetryElapsedBudget = 120 * time.Second
	c.Set("relay_loop_started_at", relayLoopStartedAt)

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		relayInfo.RetryIndex = retryParam.GetRetry()
		channel, channelErr := getChannel(c, relayInfo, retryParam)
		if channelErr != nil {
			logger.LogError(c, channelErr.Error())
			if channel != nil {
				service.AppendRetryHop(c, service.RetryHopInfo{
					ChannelId:   channel.Id,
					ChannelName: channel.Name,
					Stage:       "get_channel",
					StatusCode:  channelErr.StatusCode,
					Error:       channelErr.MaskSensitiveErrorWithStatusCode(),
				})
				processChannelAttemptError(c, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), channelErr, false, relayInfo)
				relayInfo.LastError = channelErr
				if isChannelBalanceExhaustedError(channelErr) {
					model.RecordChannelBalanceExhausted(channel.Id, channelErr.Error())
					retryParam.MarkChannelHardExcluded(channel.Id)
				} else if types.IsChannelError(channelErr) || service.IsFastCircuitError(channelErr) {
					retryParam.MarkChannelHardExcluded(channel.Id)
				}
				if shouldRetry(c, channelErr, common.RetryTimes-retryParam.GetRetry()) {
					retryParam.MarkChannelTried(channel.Id)
					if !waitBeforeChannelRetry(c, channelErr, retryParam.GetRetry()) {
						break
					}
					continue
				}
			}
			newAPIError = preservePreviousRelayError(relayInfo.LastError, channelErr)
			break
		}
		addUsedChannel(c, channel.Id)
		if limitErr := helper.ValidateChannelCostLimit(relayInfo, channel, relayInfo.GetEstimatePromptTokens()); limitErr != nil {
			logger.LogWarn(c, fmt.Sprintf("channel #%d (%s) deficit intercepted: %v, attempting next candidate...", channel.Id, channel.Name, limitErr))
			service.AppendRetryHop(c, service.RetryHopInfo{
				ChannelId:   channel.Id,
				ChannelName: channel.Name,
				Stage:       "cost_guard",
				StatusCode:  http.StatusBadRequest,
				Error:       limitErr.Error(),
			})
			lastCostGuardErr = types.NewError(limitErr, types.ErrorCodeModelNotFound, types.ErrOptionWithStatusCode(http.StatusBadRequest))
			retryParam.MarkChannelHardExcluded(channel.Id)
			cleanBusyErr := types.NewError(
				errors.New("当前模型通道繁忙或暂不支持该请求，请稍后重试"),
				types.ErrorCodeModelNotFound,
				types.ErrOptionWithStatusCode(http.StatusServiceUnavailable),
				types.ErrOptionWithSkipRetry(),
			)
			if relayInfo.LastError == nil {
				relayInfo.LastError = cleanBusyErr
			}
			deficitSkips++
			if deficitSkips <= 5 {
				continue
			}
			newAPIError = preservePreviousRelayError(relayInfo.LastError, cleanBusyErr)
			break
		}
		if billingErr := service.PrepareTieredBillingForSelectedGroup(c, relayInfo); billingErr != nil {
			newAPIError = billingErr
			break
		}

		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			// Ensure consistent 413 for oversized bodies even when error occurs later (e.g., retry path)
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
			} else {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		hasUpstreamAttempt = true
		common.SetContextKey(c, "relay_has_upstream_attempt", true)
		attemptStartedAt := time.Now()
		runRelayFormatAttempt := func() *types.NewAPIError {
			switch relayFormat {
			case types.RelayFormatOpenAIRealtime:
				return relay.WssHelper(c, relayInfo)
			case types.RelayFormatClaude:
				return relay.ClaudeHelper(c, relayInfo)
			case types.RelayFormatGemini:
				return geminiRelayHandler(c, relayInfo)
			default:
				return relayHandler(c, relayInfo)
			}
		}
		newAPIError = runRelayFormatAttempt()
		attemptDurationMs := time.Since(attemptStartedAt).Milliseconds()

		if relayInfo.DisarmFirstByteTimer != nil {
			relayInfo.DisarmFirstByteTimer()
			relayInfo.DisarmFirstByteTimer = nil
		}

		if newAPIError == nil {
			if len(service.GetRetryChain(c)) > 0 {
				service.AppendRetryHop(c, service.RetryHopInfo{
					ChannelId:     channel.Id,
					ChannelName:   channel.Name,
					UpstreamModel: relayInfo.GetUpstreamModelName(),
					Stage:         "success",
					StatusCode:    http.StatusOK,
					DurationMs:    attemptDurationMs,
				})
			}
			relayInfo.LastError = nil
			model.RecordChannelRelayOutcome(channel.Id, true)
			model.ObserveChannelModelOutcome(channel.Id, relayInfo.GetOriginModelName(), true)
			model.RecordChannelRelayLatency(channel.Id, attemptDurationMs, false)
			model.ObserveChannelModelLatency(channel.Id, relayInfo.GetOriginModelName(), attemptDurationMs, false)
			model.RecordChannelModelSuccess(channel.Id, relayInfo.GetOriginModelName(), relayInfo.GetUpstreamModelName())
			service.RecordChannelModelSuccess(channel.Id, relayInfo.GetOriginModelName())
			service.RecordChannelControlRequestMetric(c.Request.Context(), relayInfo.TokenGroup, true, int64(len(c.GetStringSlice("use_channel"))))
			return
		}

		newAPIError = service.NormalizeViolationFeeError(newAPIError)
		service.AppendRetryHop(c, service.RetryHopInfo{
			ChannelId:     channel.Id,
			ChannelName:   channel.Name,
			UpstreamModel: relayInfo.GetUpstreamModelName(),
			Stage:         "upstream",
			StatusCode:    newAPIError.StatusCode,
			Error:         newAPIError.MaskSensitiveErrorWithStatusCode(),
			DurationMs:    attemptDurationMs,
		})
		isUnsupported, _ := isChannelModelUnsupportedError(newAPIError)
		if isChannelBalanceExhaustedError(newAPIError) {
			model.RecordChannelBalanceExhausted(channel.Id, newAPIError.Error())
			retryParam.MarkChannelHardExcluded(channel.Id)
		} else {
			errMsgForRetry := strings.ToLower(newAPIError.Error())
			isDoReqTimeout := strings.Contains(errMsgForRetry, "do request failed") ||
				strings.Contains(errMsgForRetry, "do_request_failed") ||
				strings.Contains(errMsgForRetry, "timeout awaiting response headers") ||
				strings.Contains(errMsgForRetry, "client.timeout") ||
				strings.Contains(errMsgForRetry, "deadline exceeded")
			if isUnsupported || service.IsFastCircuitError(newAPIError) || types.IsChannelError(newAPIError) || isDoReqTimeout {
				retryParam.MarkChannelHardExcluded(channel.Id)
			}
		}
		if isUnsupported && relayInfo.LastError != nil {
			if prevUnsupported, _ := isChannelModelUnsupportedError(relayInfo.LastError); !prevUnsupported {
				// 保留前序渠道的真实负载/限流错误（如 429），避免被缺少模型的兜底渠道 404 覆盖
			} else {
				relayInfo.LastError = newAPIError
			}
		} else {
			relayInfo.LastError = newAPIError
		}

		processChannelAttemptError(c, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), newAPIError, false, relayInfo)

		if shouldStopRetryAfterSlowImageAttempt(relayInfo, time.Since(attemptStartedAt)) {
			logger.LogInfo(c, "image upstream attempt exceeded 60s; skip channel retry")
			service.SettleInterruptedRequestIfNeeded(c, relayInfo, nil, newAPIError)
			break
		}
		if time.Since(attemptStartedAt) >= 30*time.Second {
			retryParam.MarkChannelHardExcluded(channel.Id)
		}
		if attemptDurationMs >= 60000 && !relayInfo.StreamContentSent {
			model.RecordChannelRelayLatency(channel.Id, attemptDurationMs, true)
			model.ObserveChannelModelLatency(channel.Id, relayInfo.GetOriginModelName(), attemptDurationMs, true)
		}
		if elapsed := time.Since(relayLoopStartedAt); elapsed >= maxRelayRetryElapsedBudget {
			logger.LogInfo(c, fmt.Sprintf("request elapsed %.1fs >= %.0fs; skip channel retry due to insufficient remaining time", elapsed.Seconds(), maxRelayRetryElapsedBudget.Seconds()))
			service.SettleInterruptedRequestIfNeeded(c, relayInfo, nil, newAPIError)
			break
		}
		if shouldStopRetryAfterResponseStarted(c, relayInfo, newAPIError) {
			logger.LogInfo(c, "upstream response has started; skip channel retry")
			service.SettleInterruptedRequestIfNeeded(c, relayInfo, nil, newAPIError)
			break
		}

		if isTokenLimitExceededError(newAPIError) {
			limit, _ := relaycommon.ParseUniversalContextLimit(newAPIError.Error())
			if limit > 0 {
				c.Set("forced_max_tokens", limit)
				common.SetContextKey(c, "forced_max_tokens", limit)
				relaycommon.RecordGlobalModelTokenLimit(relayInfo.GetOriginModelName(), limit)
				relaycommon.RecordGlobalModelTokenLimit(relayInfo.GetUpstreamModelName(), limit)
			}
			relaycommon.UniversalPruneAndRefreshRequest(c, relayInfo, limit)
		}

		if isImageDimensionExceededError(newAPIError) {
			safeDim := relaycommon.ParseMaxImageDimensionFromError(newAPIError.Error())
			relaycommon.UniversalDownscaleImagesInRequest(c, relayInfo, safeDim)
		}

		errMsgLower := strings.ToLower(newAPIError.Error())
		if strings.Contains(errMsgLower, "thought signature") || strings.Contains(errMsgLower, "thought_signature") {
			if rawBytes, rErr := bodyStorage.Bytes(); rErr == nil && len(rawBytes) > 0 {
				if stripped, sOk := relaycommon.StripGeminiThoughtSignatures(rawBytes); sOk {
					_ = relaycommon.UpdatePrunedRequestBodyBytes(c, relayInfo, stripped)
				}
			}
		}

		if isUpstreamContentFilterError(newAPIError) {
			retryParam.RequirePaidCost = true
			logger.LogWarn(c, "捕获到敏感词/安全审查拦截，仅允许顺延重试带成本的商业渠道")
		}

		if isUpstreamContentFilterError(newAPIError) || newAPIError.GetErrorType() != types.ErrorTypeNewAPIError || types.IsChannelError(newAPIError) {
			service.ClearCurrentChannelAffinityCache(c)
			if relayInfo != nil && relayInfo.TaskRelayInfo != nil {
				relayInfo.LockedChannel = nil
			}
		}

		if !shouldRetry(c, newAPIError, common.RetryTimes-retryParam.GetRetry()) {
			service.SettleInterruptedRequestIfNeeded(c, relayInfo, nil, newAPIError)
			break
		}
		retryParam.MarkChannelTried(channel.Id)
		if !waitBeforeChannelRetry(c, newAPIError, retryParam.GetRetry()) {
			service.SettleInterruptedRequestIfNeeded(c, relayInfo, nil, newAPIError)
			break
		}

		// 为下一次渠道重试重置单次尝试的流状态
		relayInfo.ReceivedResponseCount = 0
		relayInfo.SendResponseCount = 0
		relayInfo.StreamContentSent = false
		relayInfo.DisarmFirstByteTimer = nil
		relayInfo.StreamStatus = nil
		relayInfo.ClaudeToChatStreamState = nil
		relayInfo.ChatToGeminiStreamState = nil
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}
	if newAPIError != nil {
		if isUnsupported, _ := isChannelModelUnsupportedError(newAPIError); isUnsupported && relayInfo.LastError != nil {
			if prevUnsupported, _ := isChannelModelUnsupportedError(relayInfo.LastError); !prevUnsupported {
				newAPIError = relayInfo.LastError
			}
		}
		service.RecordChannelControlRequestMetric(c.Request.Context(), relayInfo.TokenGroup, false, int64(len(useChannel)))
		if shouldRecordFinalRelayError(hasUpstreamAttempt, newAPIError) {
			logErr := newAPIError
			if lastCostGuardErr != nil && strings.Contains(newAPIError.Error(), "当前模型通道繁忙或暂不支持该请求") {
				logErr = lastCostGuardErr
			}
			recordChannelErrorLog(c, 0, logErr, relayInfo)
		}
		gopool.Go(func() {
			perfmetrics.RecordRelaySample(relayInfo, false, 0)
		})
		newAPIError = sanitizeClientRelayError(newAPIError)
	}
}

// sanitizeClientRelayError ensures no internal channel IDs, cost/price rules,
// upstream quota errors, or upstream model prefixes ([官逆], [enterprise], etc.)
// are ever leaked to end users across any model or channel.
func sanitizeClientRelayError(err *types.NewAPIError) *types.NewAPIError {
	if err == nil {
		return nil
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	leakMarkers := []string{
		"通道 #", "channel #", "预估成本", "预估费用", "预估售价", "单次售价", "严格阈值", "已拦截防亏本",
		"insufficient_user_quota", "insufficient user quota", "remaining quota",
		"no available channel for model", "(distributor)", "account_rpm_disallowed",
		"[官逆]", "[vt逆]", "count-[官]", "[enterprise]", "[asf]",
		"terrakinc", "doro-chat", "myikrm", "corvis", "zzone", "junze", "pjmm", "menghuan", "chuangxiangai",
	}
	for _, marker := range leakMarkers {
		if strings.Contains(lower, marker) {
			statusCode := err.StatusCode
			if statusCode == 0 || statusCode == http.StatusBadRequest || statusCode == http.StatusForbidden || statusCode == http.StatusPaymentRequired {
				statusCode = http.StatusServiceUnavailable
			}
			return types.NewError(
				errors.New("当前模型服务繁忙，请稍后重试"),
				types.ErrorCodeModelNotFound,
				types.ErrOptionWithStatusCode(statusCode),
				types.ErrOptionWithSkipRetry(),
			)
		}
	}
	return err
}

// CountClaudeTokens implements Anthropic's token-counting utility endpoint.
// It deliberately skips upstream generation and billing; callers use this
// endpoint to size prompts before creating a Message.
func CountClaudeTokens(c *gin.Context) {
	request, err := helper.GetAndValidateClaudeRequest(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    "invalid_request_error",
				"message": common.MessageWithRequestId(err.Error(), c.GetString(common.RequestIdKey)),
			},
		})
		return
	}

	info := relaycommon.GenRelayInfoClaude(c, request)
	inputTokens, err := service.CountRequestToken(c, request.GetTokenCountMeta(), info)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    "api_error",
				"message": common.MessageWithRequestId(err.Error(), c.GetString(common.RequestIdKey)),
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{"input_tokens": inputTokens})
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"realtime"}, // WS 握手支持的协议，如果有使用 Sec-WebSocket-Protocol，则必须在此声明对应的 Protocol TODO add other protocol
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许跨域
	},
}

func addUsedChannel(c *gin.Context, channelId int) {
	useChannel := c.GetStringSlice("use_channel")
	useChannel = append(useChannel, fmt.Sprintf("%d", channelId))
	c.Set("use_channel", useChannel)
}

func fastTokenCountMetaForPricing(request dto.Request) *types.TokenCountMeta {
	if request == nil {
		return &types.TokenCountMeta{}
	}
	meta := &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
	switch r := request.(type) {
	case *dto.GeneralOpenAIRequest:
		maxCompletionTokens := lo.FromPtrOr(r.MaxCompletionTokens, uint(0))
		maxTokens := lo.FromPtrOr(r.MaxTokens, uint(0))
		if maxCompletionTokens > maxTokens {
			meta.MaxTokens = int(maxCompletionTokens)
		} else {
			meta.MaxTokens = int(maxTokens)
		}
	case *dto.OpenAIResponsesRequest:
		meta.MaxTokens = int(lo.FromPtrOr(r.MaxOutputTokens, uint(0)))
	case *dto.ClaudeRequest:
		meta.MaxTokens = int(lo.FromPtr(r.MaxTokens))
	case *dto.ImageRequest:
		// Pricing for image requests depends on ImagePriceRatio; safe to compute even when CountToken is disabled.
		return r.GetTokenCountMeta()
	default:
		// Best-effort: leave CombineText empty to avoid large allocations.
	}
	return meta
}

func getChannel(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam) (*model.Channel, *types.NewAPIError) {
	if info.ChannelMeta == nil && retryParam.GetRetry() == 0 && len(retryParam.TriedChannelIds) == 0 && len(retryParam.TriedChannelCounts) == 0 {
		channelId := c.GetInt("channel_id")
		usePreselected := channelId > 0
		if retryParam.RequirePaidCost {
			preChannel, _ := model.CacheGetChannel(channelId)
			if preChannel == nil || !service.IsChannelWithCost(preChannel, info.TokenGroup, info.OriginModelName) {
				usePreselected = false
			}
		}
		if usePreselected {
			autoBan := c.GetBool("auto_ban")
			autoBanInt := 1
			if !autoBan {
				autoBanInt = 0
			}
			return &model.Channel{
				Id:      channelId,
				Type:    c.GetInt("channel_type"),
				Name:    c.GetString("channel_name"),
				AutoBan: &autoBanInt,
			}, nil
		}
	}
	channel, selectGroup, err := service.CacheGetRandomSatisfiedChannel(retryParam)
	if err != nil || channel == nil {
		if retryParam.RequirePaidCost {
			return nil, types.NewError(fmt.Errorf("sensitive_words_detected: no paid cost channel available"), types.ErrorCodeSensitiveWordsDetected, types.ErrOptionWithStatusCode(http.StatusBadRequest))
		}
		if err != nil {
			return nil, types.NewError(fmt.Errorf("获取分组 %s 下模型 %s 的可用渠道失败（retry）: %s", selectGroup, info.OriginModelName, err.Error()), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
		}
		return nil, types.NewError(fmt.Errorf("分组 %s 下模型 %s 的可用渠道不存在（retry）", selectGroup, info.OriginModelName), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}

	if selectGroup != "" && selectGroup != info.UsingGroup {
		info.UsingGroup = selectGroup
		common.SetContextKey(c, constant.ContextKeyUsingGroup, selectGroup)
		common.SetContextKey(c, constant.ContextKeyAutoGroup, selectGroup)
	}

	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName)
	if newAPIError != nil {
		return channel, newAPIError
	}
	_ = helper.ModelMappedHelper(c, info, nil)

	info.PriceData.GroupRatioInfo = helper.HandleGroupRatio(c, info)
	if userModelPrice, ok := helper.GetUserPerCallModelPrice(info); ok {
		info.PriceData.ModelPrice = userModelPrice
		info.PriceData.UsePrice = true
		info.PriceData.GroupRatioInfo.GroupRatio = 1.0
		info.PriceData.GroupRatioInfo.GroupSpecialRatio = 1.0
		info.PriceData.GroupRatioInfo.HasSpecialRatio = true
	}
	return channel, nil
}

func shouldRetry(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	if openaiErr == nil {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	if service.GetChannelConstraints(c).SuppressesRetry() {
		return false
	}
	if service.IsClientCanceled(c, openaiErr) {
		return false
	}
	// 上游渠道返回的任何异常（非本机生成的客户端错误）或单渠道配置错误，
	// 即使命中了渠道亲和性也自动解绑缓存，顺延同分组下的其他渠道重试
	if isUpstreamContentFilterError(openaiErr) || openaiErr.GetErrorType() != types.ErrorTypeNewAPIError || types.IsChannelError(openaiErr) {
		service.ClearCurrentChannelAffinityCache(c)
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if isTokenLimitExceededError(openaiErr) {
		limit, _ := relaycommon.ParseUniversalContextLimit(openaiErr.Error())
		if limit > 0 {
			c.Set("forced_max_tokens", limit)
			common.SetContextKey(c, "forced_max_tokens", limit)
			modelName := c.GetString("model")
			relaycommon.RecordGlobalModelTokenLimit(modelName, limit)
			logger.LogWarn(c, fmt.Sprintf("捕获到上游输入 Token 超限错误，检测到上限为 %d tokens，已启用通用自愈裁剪并在重试中执行", limit))
		} else {
			c.Set("forced_max_tokens", -1)
			common.SetContextKey(c, "forced_max_tokens", -1)
			logger.LogWarn(c, "捕获到上游输入 Token 超限错误，已启用通用自愈裁剪并在重试中执行")
		}
		return true
	}
	if isImageDimensionExceededError(openaiErr) {
		logger.LogWarn(c, "捕获到上游图片尺寸超限错误（单边>8000px），已自动等比例缩放图片并在重试中执行")
		return true
	}
	if types.IsChannelError(openaiErr) {
		return true
	}
	if isNonRetryableClientError(openaiErr) {
		return false
	}
	if isFirstByteTimeoutError(openaiErr) {
		firstByteRetryCount := c.GetInt("first_byte_retry_count")
		c.Set("first_byte_retry_count", firstByteRetryCount+1)
		return true
	}
	if isCapacityUnavailableError(openaiErr) || isChannelBalanceExhaustedError(openaiErr) || isRetryableUpstreamError(openaiErr) || isRetryableImageDecodingError(openaiErr) || relaycommon.IsClaudeUnavailablePrompt(openaiErr.Error()) || isUpstreamContentFilterError(openaiErr) || isUpstreamChannelUnavailableError(openaiErr) {
		return true
	}
	if types.IsSkipRetryError(openaiErr) {
		return false
	}
	code := openaiErr.StatusCode
	if code >= 200 && code < 300 {
		return false
	}
	if code < 100 || code > 599 {
		return true
	}
	// 来自上游渠道返回的所有 4xx/5xx（非本机客户端请求体解析报错、非违禁扣费）均属于单渠道级别异常或限制，
	// 始终允许顺延切换同分组下的其他渠道并支持多轮回环重试
	if openaiErr.GetErrorType() != types.ErrorTypeNewAPIError && !service.IsViolationFeeCode(openaiErr.GetErrorCode()) {
		if (code >= 400 && code <= 499) || (code >= 500 && code <= 599) {
			return true
		}
	}
	if operation_setting.IsAlwaysSkipRetryCode(openaiErr.GetErrorCode()) {
		return false
	}
	return operation_setting.ShouldRetryByStatusCode(code)
}

// waitBeforeChannelRetry applies a bounded, request-aware delay. Upstreams
// control 429 pacing through Retry-After; other retryable failures use a short
// exponential delay so failover does not amplify an outage.
func waitBeforeChannelRetry(c *gin.Context, apiErr *types.NewAPIError, retryIndex int) bool {
	delay := 100 * time.Millisecond
	if apiErr != nil && apiErr.StatusCode == http.StatusTooManyRequests && apiErr.RetryAfter > 0 {
		delay = boundedRetryAfter(apiErr.RetryAfter)
	} else if retryIndex > 0 {
		for i := 0; i < retryIndex && delay < time.Second; i++ {
			delay *= 2
		}
		if delay > time.Second {
			delay = time.Second
		}
	}
	ctx := c.Request.Context()
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= delay {
			return false
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

const maxChannelRetryDelay = time.Second

func boundedRetryAfter(retryAfter time.Duration) time.Duration {
	if retryAfter <= 0 {
		return 0
	}
	if retryAfter > maxChannelRetryDelay {
		return maxChannelRetryDelay
	}
	return retryAfter
}

func isNonRetryableClientError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	// 5xx 服务端错误（包括上游返回的 500 sensitive_words_detected 等）属于上游服务端异常/风控，而非不可恢复的客户端请求格式错误，
	// 允许顺延重试下一个渠道
	if err.StatusCode >= 500 && err.StatusCode < 600 {
		return false
	}
	// 上游内容风控/敏感词/安全策略拦截（如 451 prompt or image unsafe、上游返回的 sensitive_words_detected 等）属于单渠道策略拦截，允许顺延重试其他渠道
	if isUpstreamContentFilterError(err) {
		return false
	}
	// 上游特定代理或能力不支持错误（如 AI Studio ProxyUnaryCall 返回 HTTP 400 PROXY_GENERATION_DISABLED）属于渠道端故障，允许重试顺延下一个渠道
	if isUpstreamChannelUnavailableError(err) {
		return false
	}
	if err.IsLocalUserQuotaError() {
		return true
	}
	// 来自上游渠道响应的错误（非本机网关生成的 ErrorTypeNewAPIError），其 error_code（如上游 New-API 返回的 model_not_found / access_denied 等）
	// 仅代表该上游渠道自身不可用或受限，不应视为本机客户端请求错误拦截重试
	if err.GetErrorType() != types.ErrorTypeNewAPIError && !types.IsSkipRetryError(err) {
		return false
	}
	switch err.GetErrorCode() {
	case types.ErrorCodeInvalidRequest,
		types.ErrorCodeSensitiveWordsDetected,
		types.ErrorCodeReadRequestBodyFailed,
		types.ErrorCodeConvertRequestFailed,
		types.ErrorCodeAccessDenied,
		types.ErrorCodeBadRequestBody,
		types.ErrorCodePromptBlocked,
		types.ErrorCodeModelNotFound:
		return true
	default:
		return false
	}
}

func isUpstreamContentFilterError(err *types.NewAPIError) bool {
	if !service.IsUpstreamContentFilterError(err) {
		return false
	}
	if types.IsSkipRetryError(err) {
		return false
	}
	// 本地网关主动生成的 4xx 错误不重试，仅针对 5xx 或上游渠道返回的错误生效
	if err.StatusCode < 500 && err.GetErrorType() == types.ErrorTypeNewAPIError {
		return false
	}
	return true
}

func isUpstreamChannelUnavailableError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{
		"proxy_generation_disabled",
		"generatecontent is not supported",
		"streamgeneratecontent is not supported",
		"proxyunarycall",
		"proxystreamcall",
		"no_media_after_stop",
		"not supported by any configured account",
		"404_not_found",
		"requested entity was not found",
		"the requested resource was not found",
		"was not found or your project",
		"is not available",
		"temporarily overloaded",
		"temporarily unavailable",
		"bad response status code 400",
		"does not have a known",
		"requires adaptive thinking",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func isTokenLimitExceededError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	_, isExceeded := relaycommon.ParseUniversalContextLimit(err.Error())
	return isExceeded
}

func isImageDimensionExceededError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	return relaycommon.IsImageDimensionExceededError(err.Error())
}

func isRetryableUpstreamError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	retryableStatus := func(status int) bool {
		return status == 0 || status == http.StatusRequestTimeout ||
			status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
	}
	switch err.GetErrorCode() {
	case types.ErrorCodeDoRequestFailed,
		types.ErrorCodeReadResponseBodyFailed,
		types.ErrorCodeBadResponse,
		types.ErrorCodeBadResponseBody,
		types.ErrorCodeEmptyResponse,
		types.ErrorCodeAwsInvokeError,
		types.ErrorCodeBadResponseStatusCode,
		types.ErrorCodeSensitiveWordsDetected:
		return retryableStatus(err.StatusCode)
	default:
		return false
	}
}

func shouldStopRetryAfterResponseStarted(c *gin.Context, info *relaycommon.RelayInfo, err *types.NewAPIError) bool {
	if isEmptyResponsesOutputError(err) {
		return false
	}
	if info != nil && info.IsStream {
		// 流式请求：如果尚未向客户端发送任何实质内容（仅发送了保活心跳 Ping 或 SSE Header），允许重试
		if !info.HasStreamContentSent() {
			return false
		}
		return true
	}
	// 非流式请求：如果已写入响应头或 Body，不能重试
	return c != nil && c.Writer != nil && c.Writer.Written()
}

// sanitizeClientFacingError 对返回给下游客户端的错误进行脱敏，防止泄露上游渠道私有报错、限流提示或服务商内部信息
func sanitizeClientFacingError(err *types.NewAPIError) {
	if err == nil {
		return
	}
	// 1. 本地用户自身业务错误（额度不足、预扣失败、敏感词拦截等）保留明确的用户提示
	if err.IsLocalUserQuotaError() || err.GetErrorCode() == types.ErrorCodeSensitiveWordsDetected {
		return
	}
	// 2. 本地生成的客户端参数校验错误（如请求体格式错误、模型未找到等且非上游引发）保留
	if (err.StatusCode == http.StatusBadRequest || err.StatusCode == http.StatusNotFound) &&
		err.GetErrorType() == types.ErrorTypeNewAPIError &&
		!types.IsChannelError(err) &&
		!isUpstreamContentFilterError(err) {
		errStr := strings.ToLower(err.Error())
		if !strings.Contains(errStr, "upstream") &&
			!strings.Contains(errStr, "channel") &&
			!strings.Contains(errStr, "请求数限制") &&
			!strings.Contains(errStr, "banned") {
			return
		}
	}
	// 3. 所有上游引发的错误（5xx 服务不可用、429 上游限流、403 上游封号/鉴权失败、渠道报错等）：
	// 坚决屏蔽真实上游报错信息，统一归一化为标准的默认报错
	if err.StatusCode == 0 || err.StatusCode < 500 {
		err.StatusCode = http.StatusServiceUnavailable
	}
	err.SetMessage(types.ChannelBalanceExhaustedMaskedMessage)
}

func isFirstByteTimeoutError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	if err.StatusCode == http.StatusGatewayTimeout {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "first-byte timeout")
}

func isHostLevelFailure(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	if err.StatusCode == http.StatusGatewayTimeout || err.StatusCode == http.StatusBadGateway {
		return true
	}
	errMsg := strings.ToLower(err.Error())
	return strings.Contains(errMsg, "first-byte timeout") ||
		strings.Contains(errMsg, "upstream service temporarily unavailable") ||
		strings.Contains(errMsg, "upstream request failed") ||
		strings.Contains(errMsg, "upstream service request failed")
}

func isEmptyResponsesOutputError(err *types.NewAPIError) bool {
	return err != nil &&
		err.GetErrorCode() == types.ErrorCodeBadResponse &&
		err.StatusCode == http.StatusBadGateway &&
		strings.Contains(err.Error(), "upstream responses returned no output")
}

func isChannelBalanceExhaustedError(err *types.NewAPIError) bool {
	if err == nil || err.IsLocalUserQuotaError() {
		return false
	}
	if err.StatusCode == http.StatusPaymentRequired || err.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
		return true
	}
	return types.IsChannelBalanceExhaustedMessage(err.Error())
}

func isCapacityUnavailableError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"容量", "capacity", "no available", "暂时无可用", "已达到总请求数限制", "总请求数限制", "最多请求"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func isRetryableImageDecodingError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{
		"unable to process input image",
		"unable to process the input image",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func shouldStopRetryAfterSlowImageAttempt(info *relaycommon.RelayInfo, attemptDuration time.Duration) bool {
	if info == nil {
		return false
	}
	if info.RelayMode != relayconstant.RelayModeImagesGenerations && info.RelayMode != relayconstant.RelayModeImagesEdits {
		return false
	}
	return attemptDuration >= 60*time.Second
}

func preservePreviousRelayError(previous, selectionErr *types.NewAPIError) *types.NewAPIError {
	if previous != nil {
		return previous
	}
	return selectionErr
}

func shouldRecordFinalRelayError(hasUpstreamAttempt bool, err *types.NewAPIError) bool {
	return err != nil
}

func processChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	processChannelAttemptError(c, channelError, err, true, relayInfo)
}

func isChannelModelUnsupportedError(err *types.NewAPIError) (unsupported bool, immediate bool) {
	if err == nil || err.GetErrorType() == types.ErrorTypeNewAPIError {
		return false, false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{
		"is not supported by any configured account",
		"当前分组",
		"无可用渠道",
		"no available channel for model",
		"no available channel in group",
		"the model ",
		"model_not_supported",
	} {
		if strings.Contains(msg, marker) && (strings.Contains(msg, "not supported") || strings.Contains(msg, "无可用渠道") || strings.Contains(msg, "no available channel") || strings.Contains(msg, "does not exist")) {
			return true, true
		}
	}
	if err.StatusCode == http.StatusNotFound {
		for _, marker := range []string{
			"404_not_found",
			"model_not_found",
			"model not found",
			"requested entity was not found",
			"not supported",
			"does not exist",
			"not found for api version",
			"unsupported model",
		} {
			if strings.Contains(msg, marker) {
				return true, false
			}
		}
	}
	return false, false
}

func processChannelAttemptError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, recordErrorLog bool, relayInfo *relaycommon.RelayInfo) {
	if err == nil {
		return
	}
	logger.LogError(c, fmt.Sprintf("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, common.LocalLogPreview(err.Error())))
	if channelError.ChannelId > 0 {
		mName := ""
		if relayInfo != nil {
			mName = relayInfo.GetOriginModelName()
		}
		model.ObserveChannelModelOutcome(channelError.ChannelId, mName, false)
		model.RecordChannelSiteRateLimited(channelError.ChannelId, err.Error())
	}
	if unsupported, immediate := isChannelModelUnsupportedError(err); unsupported && channelError.ChannelId > 0 {
		originModel := ""
		upstreamModel := ""
		if relayInfo != nil {
			originModel = relayInfo.GetOriginModelName()
			upstreamModel = relayInfo.GetUpstreamModelName()
		}
		if originModel == "" && c != nil {
			originModel = c.GetString("original_model")
			if originModel == "" {
				originModel = c.GetString("model")
			}
		}
		model.RecordChannelModelUnsupportedFailure(channelError.ChannelId, immediate, originModel, upstreamModel)
		if c != nil {
			service.ClearCurrentChannelAffinityCache(c)
		}
	}
	if channelError.ChannelId > 0 {
		model.RecordChannelRelayOutcome(channelError.ChannelId, false)
	}
	if service.IsFastCircuitError(err) {
		until := common.GetTimestamp() + int64((5*time.Minute)/time.Second)
		if cooldownErr := model.SetChannelErrorGuardCooldown(c.Request.Context(), channelError.ChannelId, until, string(err.GetErrorCode())); cooldownErr != nil {
			logger.LogError(c, fmt.Sprintf("persist channel cooldown failed: %v", cooldownErr))
		}
	}
	// 不要使用context获取渠道信息，异步处理时可能会出现渠道信息不一致的情况
	// do not use context to get channel info, there may be inconsistent channel info when processing asynchronously
	if (service.ShouldDisableChannel(err) && channelError.AutoBan) || service.ShouldTrackFrequentModelError(err) {
		disableModel := ""
		if relayInfo != nil {
			disableModel = relayInfo.GetOriginModelName()
		}
		if disableModel == "" && c != nil {
			disableModel = c.GetString("original_model")
			if disableModel == "" {
				disableModel = c.GetString("model")
			}
		}
		gopool.Go(func() {
			service.AutoDisableChannelOrModel(channelError, disableModel, err)
		})
	}

	if recordErrorLog {
		recordChannelErrorLog(c, channelError.ChannelId, err, relayInfo)
	}
}

func recordChannelErrorLog(c *gin.Context, channelId int, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	if !constant.ErrorLogEnabled || !types.IsRecordErrorLog(err) {
		return
	}
	if common.GetContextKeyBool(c, constant.ContextKeyErrorLogRecorded) {
		return
	}
	// 若开启了“拦截敏感词时开启收取输入费用”，且当前错误属于敏感词/安全审查拦截，
	// 该请求将由 defer 统一结算并写入包含扣费详情的单条消费日志，禁止记录重复且混乱的 0 额度错误日志
	adminReason := common.GetContextKeyString(c, constant.ContextKeyAdminRejectReason)
	isSensitiveErr := isUpstreamContentFilterError(err) ||
		err.GetErrorCode() == types.ErrorCodeSensitiveWordsDetected ||
		err.GetErrorCode() == types.ErrorCodePromptBlocked ||
		strings.Contains(adminReason, "sensitive") ||
		strings.Contains(adminReason, "PROHIBITED_CONTENT") ||
		strings.Contains(adminReason, "SAFETY")
	if setting.ChargeSensitiveWordsPromptEnabled && isSensitiveErr && !service.IsImageGenerationRequest(relayInfo) {
		return
	}
	if isSensitiveErr {
		err.ResetAsSensitiveWordsError()
	}
	userId := c.GetInt("id")
	tokenName := c.GetString("token_name")
	modelName := c.GetString("original_model")
	if modelName == "" {
		modelName = c.GetString("model")
	}
	if modelName == "" && c.Request != nil && c.Request.URL != nil {
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/v1beta/models/") {
			modelName = extractModelNameFromPath(path)
		}
	}
	tokenId := c.GetInt("token_id")
	userGroup := c.GetString("group")
	if channelId == 0 {
		channelId = c.GetInt("channel_id")
	}
	other := model.NewLogOther()
	if c.Request != nil && c.Request.URL != nil {
		other.SetPublic("request_path", c.Request.URL.Path)
	}
	other.SetPublic("error_type", err.GetErrorType())
	other.SetPublic("error_code", err.GetErrorCode())
	other.SetPublic("status_code", err.StatusCode)
	other.SetAdmin("use_channel", c.GetStringSlice("use_channel"))
	if retryChain := service.GetRetryChain(c); len(retryChain) > 0 {
		other.SetAdmin("retry_chain", retryChain)
	}
	isMultiKey := common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey)
	if isMultiKey {
		other.SetAdmin("is_multi_key", true)
		other.SetAdmin("multi_key_index", common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex))
	}
	service.AppendChannelAffinityAdminInfo(c, other)
	if relayInfo != nil {
		service.AppendRelayLogAdminInfo(c, relayInfo, other)
	}
	service.AppendTaskPluginContextAuditInfo(c, other)
	startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
	if startTime.IsZero() {
		startTime = time.Now()
	}
	useTimeSeconds := int(time.Since(startTime).Seconds())
	actualContent := err.MaskSensitiveErrorWithStatusCode()
	publicContent := actualContent
	if sanitizedErr := sanitizeClientRelayError(err); sanitizedErr != nil && sanitizedErr != err {
		other.SetAdmin("actual_error", actualContent)
		publicContent = sanitizedErr.MaskSensitiveErrorWithStatusCode()
	}
	model.RecordErrorLog(c, userId, channelId, modelName, tokenName, publicContent, tokenId, useTimeSeconds, common.GetContextKeyBool(c, constant.ContextKeyIsStream), userGroup, other)
	common.SetContextKey(c, constant.ContextKeyErrorLogRecorded, true)
}

func extractModelNameFromPath(path string) string {
	modelsPrefix := "/models/"
	modelsIndex := strings.Index(path, modelsPrefix)
	if modelsIndex == -1 {
		return ""
	}
	start := modelsIndex + len(modelsPrefix)
	if start >= len(path) {
		return ""
	}
	colonIndex := strings.Index(path[start:], ":")
	if colonIndex == -1 {
		return path[start:]
	}
	return path[start : start+colonIndex]
}

func RelayMidjourney(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatMjProxy, nil, nil)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"description": fmt.Sprintf("failed to generate relay info: %s", err.Error()),
			"type":        "upstream_error",
			"code":        4,
		})
		return
	}

	var mjErr *taskdto.MidjourneyResponse
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeMidjourneyNotify:
		mjErr = relay.RelayMidjourneyNotify(c)
	case relayconstant.RelayModeMidjourneyTaskFetch, relayconstant.RelayModeMidjourneyTaskFetchByCondition:
		mjErr = relay.RelayMidjourneyTask(c, relayInfo.RelayMode)
	case relayconstant.RelayModeMidjourneyTaskImageSeed:
		mjErr = relay.RelayMidjourneyTaskImageSeed(c)
	case relayconstant.RelayModeSwapFace:
		mjErr = relay.RelaySwapFace(c, relayInfo)
	default:
		mjErr = relay.RelayMidjourneySubmit(c, relayInfo)
	}
	//err = relayMidjourneySubmit(c, relayMode)
	log.Println(mjErr)
	if mjErr != nil {
		statusCode := http.StatusBadRequest
		if mjErr.Code == 30 {
			mjErr.Result = "当前分组负载已饱和，请稍后再试，或升级账户以提升服务质量。"
			statusCode = http.StatusTooManyRequests
		}
		c.JSON(statusCode, gin.H{
			"description": fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result),
			"type":        "upstream_error",
			"code":        mjErr.Code,
		})
		channelId := c.GetInt("channel_id")
		logger.LogError(c, fmt.Sprintf("relay error (channel #%d, status code %d): %s", channelId, statusCode, fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)))
	}
}

func RelayNotImplemented(c *gin.Context) {
	err := types.OpenAIError{
		Message: "API not implemented",
		Type:    "new_api_error",
		Param:   "",
		Code:    "api_not_implemented",
	}
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": err,
	})
}

func RelayNotFound(c *gin.Context) {
	// The web fallback may already have applied static-asset cache headers.
	// A missing API or asset can appear after an upgrade; never cache its 404.
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate, private, max-age=0")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	err := types.OpenAIError{
		Message: fmt.Sprintf("Invalid URL (%s %s)", c.Request.Method, c.Request.URL.Path),
		Type:    "invalid_request_error",
		Param:   "",
		Code:    "",
	}
	c.JSON(http.StatusNotFound, gin.H{
		"error": err,
	})
}

// RelayTaskPluginEndpoint keeps unclaimed shared-endpoint traffic on its
// existing handler while claimed requests enter the generation-pinned
// host-owned protocol bridge.
func RelayTaskPluginEndpoint(c *gin.Context, fallback gin.HandlerFunc) {
	pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedEndpoint)
	if !exists {
		fallback(c)
		return
	}
	pinned, ok := pinnedValue.(pluginruntime.PinnedEndpoint)
	if !ok || pinned.Plugin == nil || pinned.Generation == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{
				"message": "Task protocol request failed",
				"type":    "new_api_error",
				"code":    "task_protocol_error",
			},
		})
		return
	}
	if pinned.Protocol != "openai_responses" {
		fallback(c)
		return
	}
	serveTaskPluginProtocol(c, pinned, defaultPluginProtocolBridgeDeps())
}

func RelayTaskFetch(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if taskErr := relay.RelayTaskFetch(c, relayInfo.RelayMode); taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

type taskSubmissionOutcome struct {
	Result    *relay.TaskSubmitResult
	Task      *model.Task
	RelayInfo *relaycommon.RelayInfo
}

func RelayTask(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		respondTaskSubmissionError(c, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if action := c.GetString("task_action"); action != "" {
		relayInfo.Action = action
	}

	if taskErr := relay.ResolveOriginTask(c, relayInfo); taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}
	if taskErr := relay.ApplyOriginTaskAffinity(c, relayInfo); taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}

	outcome, taskErr := executeTaskSubmission(c, relayInfo)
	if taskErr != nil {
		service.RecordChannelControlRequestMetric(c.Request.Context(), relayInfo.TokenGroup, false, int64(len(c.GetStringSlice("use_channel"))))
		respondTaskSubmissionError(c, taskErr)
		return
	}
	service.RecordChannelControlRequestMetric(c.Request.Context(), relayInfo.TokenGroup, true, int64(len(c.GetStringSlice("use_channel"))))
	presentTaskSubmission(c, outcome)
}

// executeTaskSubmission owns the retry, billing, and persistence lifecycle.
// It deliberately performs no client response writes so JSON and protocol
// presenters share the same durable task barrier. Its cancellation semantics
// come from c.Request.Context: native task endpoints use the client context,
// while the Responses bridge supplies an independently bounded context.
func executeTaskSubmission(c *gin.Context, relayInfo *relaycommon.RelayInfo) (*taskSubmissionOutcome, *taskdto.TaskError) {
	return executeTaskSubmissionWith(c, relayInfo, relay.RelayTaskSubmit)
}

type taskSubmitAttempt func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError)

func executeTaskSubmissionWith(
	c *gin.Context,
	relayInfo *relaycommon.RelayInfo,
	submit taskSubmitAttempt,
) (*taskSubmissionOutcome, *taskdto.TaskError) {
	diagnostics := newTaskPluginSubmitDiagnostics(c)
	diagnostics.start(relayInfo)
	var result *relay.TaskSubmitResult
	var taskErr *taskdto.TaskError
	durable := false
	stage := "start"
	defer func() {
		if !durable && relayInfo.Billing != nil {
			diagnostics.refund(stage)
			relayInfo.Billing.Refund(c)
		}
	}()
	stage = "before_attempt"
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_attempt", 0)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	retryParam := &service.RetryParam{
		Ctx:            c,
		TokenGroup:     relayInfo.TokenGroup,
		ModelName:      relayInfo.OriginModelName,
		RequestPath:    c.Request.URL.Path,
		Retry:          common.GetPointer(0),
		AllowMultiPass: false,
	}

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		stage = "select_channel"
		if requestErr := c.Request.Context().Err(); requestErr != nil {
			diagnostics.cancelled("before_attempt", retryParam.GetRetry()+1)
			taskErr = service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
			break
		}
		var channel *model.Channel

		if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
			channel = lockedCh
			if retryParam.GetRetry() > 0 {
				if setupErr := middleware.SetupContextForSelectedChannel(c, channel, relayInfo.OriginModelName); setupErr != nil {
					taskErr = service.TaskErrorWrapperLocal(setupErr.Err, "setup_locked_channel_failed", http.StatusInternalServerError)
					break
				}
			}
		} else {
			var channelErr *types.NewAPIError
			channel, channelErr = getChannel(c, relayInfo, retryParam)
			if channelErr != nil {
				logger.LogError(c, channelErr.Error())
				if channel != nil {
					processChannelAttemptError(c, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), channelErr, false, relayInfo)
					if shouldRetry(c, channelErr, common.RetryTimes-retryParam.GetRetry()) {
						retryParam.MarkChannelTried(channel.Id)
						if !waitBeforeChannelRetry(c, channelErr, retryParam.GetRetry()) {
							break
						}
						continue
					}
				}
				taskErr = service.TaskErrorWrapperLocal(channelErr.Err, "get_channel_failed", http.StatusInternalServerError)
				break
			}
		}
		diagnostics.attempt(retryParam.GetRetry()+1, channel, relayInfo.LockedChannel != nil)

		addUsedChannel(c, channel.Id)
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			stage = "read_body"
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusRequestEntityTooLarge)
			} else {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusBadRequest)
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		stage = "submit"
		result, taskErr = submit(c, relayInfo)
		if requestErr := c.Request.Context().Err(); requestErr != nil {
			diagnostics.cancelled("after_submit", retryParam.GetRetry()+1)
			taskErr = service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
			break
		}
		if taskErr == nil {
			diagnostics.attemptSucceeded(retryParam.GetRetry()+1, result)
			break
		}

		if !taskErr.LocalError {
			processChannelError(c,
				*types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey,
					common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()),
				types.NewOpenAIError(taskErr.Error, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode),
				relayInfo)
		}

		willRetry := shouldRetryTaskRelay(c, channel.Id, taskErr, common.RetryTimes-retryParam.GetRetry())
		diagnostics.attemptFailed(retryParam.GetRetry()+1, channel, taskErr, willRetry)
		if !willRetry {
			break
		}
		if isTaskUpstreamContentFilterError(taskErr) {
			service.ClearCurrentChannelAffinityCache(c)
			if relayInfo != nil && relayInfo.TaskRelayInfo != nil {
				relayInfo.LockedChannel = nil
			}
		}
		retryParam.MarkChannelTried(channel.Id)
		if !waitBeforeChannelRetry(c, types.NewOpenAIError(taskErr.Error, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode), retryParam.GetRetry()) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}

	if taskErr != nil {
		diagnostics.failed(stage, "task_error", taskErr, false)
		return nil, taskErr
	}
	if result == nil {
		taskErr = service.TaskErrorWrapperLocal(errors.New("task submission returned no result"), "task_submit_failed", http.StatusInternalServerError)
		diagnostics.failed("submit", "missing_result", taskErr, false)
		return nil, taskErr
	}
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_reserve", retryParam.GetRetry()+1)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	// Reserve any submit-time upward billing adjustment before persistence.
	// This keeps insertion failures fully refundable while ensuring settlement
	// after the barrier normally has a zero positive delta.
	if relayInfo.Billing != nil {
		stage = "reserve"
		diagnostics.reserve("reserve_start", result.Quota)
		if reserveErr := relayInfo.Billing.Reserve(result.Quota); reserveErr != nil {
			common.SysError("reserve adjusted task billing error: " + reserveErr.Error())
			taskErr = service.TaskErrorWrapperLocal(errors.New("insufficient quota for adjusted task cost"), string(types.ErrorCodeInsufficientUserQuota), http.StatusForbidden)
			diagnostics.failed("reserve", "insufficient_quota", taskErr, false)
			return nil, taskErr
		}
		diagnostics.reserve("reserve_complete", result.Quota)
	}
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_insert", retryParam.GetRetry()+1)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	stage = "insert"
	task := model.InitTask(result.Platform, relayInfo)
	task.PrivateData.Execution = service.TaskExecutionSnapshotFromContext(c)
	task.PrivateData.UpstreamTaskID = result.UpstreamTaskID
	task.PrivateData.BillingSource = relayInfo.BillingSource
	task.PrivateData.SubscriptionId = relayInfo.SubscriptionId
	task.PrivateData.TokenId = relayInfo.TokenId
	task.PrivateData.NodeName = common.NodeName
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		ModelPrice:      relayInfo.PriceData.ModelPrice,
		GroupRatio:      relayInfo.PriceData.GroupRatioInfo.GroupRatio,
		ModelRatio:      relayInfo.PriceData.ModelRatio,
		OtherRatios:     relayInfo.PriceData.OtherRatios(),
		OriginModelName: relayInfo.OriginModelName,
		PerCallBilling:  common.StringsContains(constant.TaskPricePatches, relayInfo.OriginModelName) || relayInfo.PriceData.UsePrice,
		TieredSnapshot:  relayInfo.TieredBillingSnapshot,
	}
	task.Quota = result.Quota
	task.Data = result.TaskData
	if len(result.PluginState) > 0 {
		task.PrivateData.PluginState = result.PluginState
	}
	task.Action = relayInfo.Action
	if immediate := result.Immediate; immediate != nil {
		task.Status = model.TaskStatus(immediate.Status)
		task.Progress = immediate.Progress
		if immediate.Status == model.TaskStatusSuccess || immediate.Status == model.TaskStatusFailure {
			task.FinishTime = time.Now().Unix()
		}
		if immediate.Status == model.TaskStatusFailure {
			task.FailReason = immediate.Reason
		}
		if immediate.Url != "" {
			task.PrivateData.ResultURL = immediate.Url
		} else if immediate.Status == model.TaskStatusSuccess {
			task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
		}
	}
	diagnostics.insertStart(task)
	if insertErr := task.InsertWithContext(c.Request.Context()); insertErr != nil {
		common.SysError("insert task error: " + insertErr.Error())
		taskErr = service.TaskErrorWrapperLocal(errors.New("failed to persist task"), "task_insert_failed", http.StatusInternalServerError)
		diagnostics.failed("insert", "database_error", taskErr, false)
		return nil, taskErr
	}
	durable = true
	stage = "settle"
	diagnostics.durable(task)
	diagnostics.settleStart(task, result.Quota)

	if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
		common.SysError("settle task billing error: " + settleErr.Error())
		taskErr = service.TaskErrorWrapperLocal(errors.New("failed to settle task billing"), "task_billing_settlement_failed", http.StatusInternalServerError)
		diagnostics.failed("settle", "billing_error", taskErr, true)
		return nil, taskErr
	}
	service.LogTaskConsumption(c, relayInfo, task)
	diagnostics.complete(task, result.Quota)

	return &taskSubmissionOutcome{Result: result, Task: task, RelayInfo: relayInfo}, nil
}

func presentTaskSubmission(c *gin.Context, outcome *taskSubmissionOutcome) {
	diagnostics := newTaskPluginSubmitDiagnostics(c)
	otherRatios := outcome.RelayInfo.PriceData.OtherRatios()
	if otherRatios == nil {
		otherRatios = map[string]float64{}
	}
	if ratiosJSON, err := common.Marshal(otherRatios); err == nil {
		c.Header("X-New-Api-Other-Ratios", string(ratiosJSON))
	}
	if pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedRoute); exists {
		if pinned, ok := pinnedValue.(pluginruntime.PinnedRoute); ok && pinned.Plugin != nil && pinned.Route.Render != "" {
			view, err := service.BuildTaskPluginView(outcome.Task)
			requestValue, _ := c.Get(pluginruntime.ContextKeyRouteRequest)
			requestContext, _ := requestValue.(pluginruntime.RouteRequestContext)
			if err == nil {
				viewValue, valueErr := taskPluginProtocolJSONValue(view)
				if valueErr == nil {
					if body, callErr := pinned.Plugin.Engine.CallPath(c.Request.Context(), "native", []string{pinned.Route.Render}, requestContext.JSValue(), viewValue); callErr == nil {
						diagnostics.present(outcome.Task, "native_presenter")
						c.JSON(http.StatusOK, body)
						return
					} else {
						logger.LogError(c, "task plugin native submit presenter failed: "+callErr.Error())
					}
				} else {
					logger.LogError(c, "encode task plugin native submit view failed: "+valueErr.Error())
				}
			} else {
				logger.LogError(c, "build task plugin native submit view failed: "+err.Error())
			}
		}
	}
	if pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedEndpoint); exists {
		if pinned, ok := pinnedValue.(pluginruntime.PinnedEndpoint); ok && pinned.Protocol == "openai_video" && pinned.Operation.Name == "create" {
			diagnostics.present(outcome.Task, "openai_video_create")
			c.JSON(http.StatusOK, outcome.Task.ToOpenAIVideo())
			return
		}
	}
	createdAt := outcome.Task.CreatedAt
	if createdAt == 0 {
		createdAt = outcome.Task.SubmitTime
	}
	diagnostics.present(outcome.Task, "host_fallback")
	c.JSON(http.StatusOK, map[string]any{
		"id":         outcome.Task.TaskID,
		"task_id":    outcome.Task.TaskID,
		"status":     "queued",
		"model":      outcome.RelayInfo.OriginModelName,
		"created_at": createdAt,
	})
}

func respondTaskSubmissionError(c *gin.Context, taskErr *taskdto.TaskError) {
	newTaskPluginSubmitDiagnostics(c).presentError(taskErr)
	if middleware.RespondTaskPluginError(c, taskErr) {
		return
	}
	respondTaskError(c, taskErr)
}

// respondTaskError 统一输出 Task 错误响应（含 429 限流提示改写）
func respondTaskError(c *gin.Context, taskErr *taskdto.TaskError) {
	if taskErr.StatusCode == http.StatusTooManyRequests {
		taskErr.Message = "当前分组上游负载已饱和，请稍后再试"
	}
	if types.IsChannelBalanceExhaustedMessage(taskErr.Message) {
		taskErr.StatusCode = http.StatusServiceUnavailable
		taskErr.Message = types.ChannelBalanceExhaustedMaskedMessage
	}
	c.JSON(taskErr.StatusCode, taskErr)
}

func isTaskUpstreamContentFilterError(taskErr *taskdto.TaskError) bool {
	if taskErr == nil || taskErr.LocalError {
		return false
	}
	errObj := taskErr.Error
	if errObj == nil && taskErr.Message != "" {
		errObj = errors.New(taskErr.Message)
	}
	if errObj == nil {
		return false
	}
	return isUpstreamContentFilterError(types.NewOpenAIError(errObj, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode))
}

func shouldRetryTaskRelay(c *gin.Context, channelId int, taskErr *taskdto.TaskError, retryTimes int) bool {
	if taskErr == nil || taskErr.NoRetry {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if service.GetChannelConstraints(c).SuppressesRetry() {
		return false
	}
	if isTaskUpstreamContentFilterError(taskErr) {
		service.ClearCurrentChannelAffinityCache(c)
		return true
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if taskErr.StatusCode == http.StatusPaymentRequired || types.IsChannelBalanceExhaustedMessage(taskErr.Message) {
		return true
	}
	if taskErr.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if taskErr.StatusCode == 307 {
		return true
	}
	if taskErr.StatusCode/100 == 5 {
		// 超时不重试
		if operation_setting.IsAlwaysSkipRetryStatusCode(taskErr.StatusCode) {
			return false
		}
		return true
	}
	if taskErr.StatusCode == http.StatusBadRequest {
		return false
	}
	if taskErr.StatusCode == 408 {
		// azure处理超时不重试
		return false
	}
	if taskErr.LocalError {
		return false
	}
	if taskErr.StatusCode/100 == 2 {
		return false
	}
	return true
}

func writeStreamSensitiveError(c *gin.Context, relayFormat types.RelayFormat, relayInfo *relaycommon.RelayInfo, newAPIError *types.NewAPIError) {
	if c == nil || c.Writer == nil || newAPIError == nil {
		return
	}
	modelName := ""
	if relayInfo != nil {
		modelName = relayInfo.GetOriginModelName()
	}
	if modelName == "" {
		modelName = c.GetString("original_model")
	}
	if modelName == "" {
		modelName = c.GetString("model")
	}

	switch relayFormat {
	case types.RelayFormatClaude:
		claudeErrJson, err := common.Marshal(gin.H{
			"type":  "error",
			"error": newAPIError.ToClaudeError(),
		})
		if err == nil {
			_ = helper.StringData(c, fmt.Sprintf("event: error\ndata: %s", string(claudeErrJson)))
		}
	case types.RelayFormatGemini:
		safetyBlockResp := gin.H{
			"candidates": []gin.H{
				{
					"content": gin.H{
						"role": "model",
						"parts": []gin.H{
							{"text": "抱歉，由于触发内容安全审查策略，请求已被拦截。"},
						},
					},
					"finishReason": "SAFETY",
				},
			},
		}
		_ = helper.ObjectData(c, safetyBlockResp)
	default:
		// 通用 OpenAI 兼容 SSE 格式
		if relayInfo == nil || !relayInfo.HasStreamContentSent() {
			choice := dto.ChatCompletionsStreamResponseChoice{
				Index:        0,
				FinishReason: &types.FinishReasonContentFilter,
			}
			choice.Delta.SetContentString("抱歉，由于触发内容安全审查策略，请求已被拦截。")
			refusalChunk := dto.ChatCompletionsStreamResponse{
				Id:      helper.GetResponseID(c),
				Created: common.GetTimestamp(),
				Model:   modelName,
				Choices: []dto.ChatCompletionsStreamResponseChoice{choice},
			}
			_ = helper.ObjectData(c, refusalChunk)
		}
		_ = helper.ObjectData(c, gin.H{
			"error": newAPIError.ToOpenAIError(),
		})
	}
	helper.Done(c)
	_ = helper.FlushWriter(c)
}
