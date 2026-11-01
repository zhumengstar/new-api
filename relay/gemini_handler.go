package relay

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"

	"github.com/gin-gonic/gin"
)

func init() {
	relaycommon.RegisterInternalAIChannelResolver(func(group, modelName string) (string, string, bool) {
		ch, err := model.GetRandomSatisfiedChannel(group, modelName, 0, nil)
		if err != nil || ch == nil || ch.GetBaseURL() == "" {
			return "", "", false
		}
		key, _, kErr := ch.GetNextEnabledKey()
		if kErr != nil || key == "" {
			key = ch.Key
		}
		if key == "" {
			return "", "", false
		}
		return ch.GetBaseURL(), key, true
	})
}

func GeminiHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)

	geminiReq, ok := info.Request.(*dto.GeminiChatRequest)
	if !ok {
		return types.NewErrorWithStatusCode(fmt.Errorf("invalid request type, expected *dto.GeminiChatRequest, got %T", info.Request), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}

	request, err := common.DeepCopy(geminiReq)
	if err != nil {
		return types.NewError(fmt.Errorf("failed to copy request to GeminiChatRequest: %w", err), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	// model mapped 模型映射
	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}
	if err := helper.ApplyReasoningModelSuffix(c, info, request); err != nil {
		return newConvertRequestFailedError(c, info, err)
	}

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}

	adaptor.Init(info)

	if info.ChannelSetting.SystemPrompt != "" {
		if request.SystemInstructions == nil {
			request.SystemInstructions = &dto.GeminiChatContent{
				Parts: []dto.GeminiPart{
					{Text: info.ChannelSetting.SystemPrompt},
				},
			}
		} else if len(request.SystemInstructions.Parts) == 0 {
			request.SystemInstructions.Parts = []dto.GeminiPart{{Text: info.ChannelSetting.SystemPrompt}}
		} else if info.ChannelSetting.SystemPromptOverride {
			common.SetContextKey(c, constant.ContextKeySystemPromptOverride, true)
			merged := false
			for i := range request.SystemInstructions.Parts {
				if request.SystemInstructions.Parts[i].Text == "" {
					continue
				}
				request.SystemInstructions.Parts[i].Text = info.ChannelSetting.SystemPrompt + "\n" + request.SystemInstructions.Parts[i].Text
				merged = true
				break
			}
			if !merged {
				request.SystemInstructions.Parts = append([]dto.GeminiPart{{Text: info.ChannelSetting.SystemPrompt}}, request.SystemInstructions.Parts...)
			}
		}
	}

	// Clean up empty system instruction
	if request.SystemInstructions != nil {
		hasContent := false
		for _, part := range request.SystemInstructions.Parts {
			if part.Text != "" {
				hasContent = true
				break
			}
		}
		if !hasContent {
			request.SystemInstructions = nil
		}
	}

	// 使用 ConvertGeminiRequest 转换请求格式（包含 ResponseSchema 清洗与历史对话滑动裁剪）
	convertedRequest, err := adaptor.ConvertGeminiRequest(c, info, request)
	if err != nil {
		return newConvertRequestFailedError(c, info, err)
	}
	relaycommon.AppendRequestConversionFromRequest(info, convertedRequest)

	var requestBody io.Reader
	isPruned := common.GetContextKeyBool(c, "context_pruned") || (c != nil && c.GetBool("context_pruned"))
	// 跨协议异构防护：只有当上游渠道原生支持 Gemini 格式时，才允许透传客户端原始 Gemini 请求体。
	// 若上游渠道是 OpenAI 兼容渠道等异构渠道，必须强制将 convertedRequest 序列化发送，避免透传 contents 导致上游报错。
	canPassThrough := !isPruned &&
		(model_setting.GetGlobalSettings().PassThroughRequestEnabled || info.ChannelSetting.PassThroughBodyEnabled) &&
		common.IsAPITypeGeminiCompatible(info.ApiType)
	if canPassThrough {
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		rawBytes, rerr := storage.Bytes()
		if rerr != nil {
			return types.NewErrorWithStatusCode(rerr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		if len(info.ParamOverride) > 0 {
			if overridden, oerr := relaycommon.ApplyParamOverrideWithRelayInfo(rawBytes, info); oerr == nil && len(overridden) > 0 {
				rawBytes = overridden
			}
		}
		if cleaned, cerr := relaycommon.EnsureGeminiSchemaCleanliness(rawBytes); cerr == nil && len(cleaned) > 0 {
			rawBytes = cleaned
		}
		_ = relaycommon.UpdatePrunedRequestBody(c, info)
		body, closer, berr := relaycommon.NewOutboundJSONBody(rawBytes)
		if berr != nil {
			return types.NewError(berr, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		defer closer.Close()
		requestBody = body
	} else {
		jsonData, err := common.Marshal(convertedRequest)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}

		// apply param override
		if len(info.ParamOverride) > 0 {
			jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
			if err != nil {
				return newAPIErrorFromParamOverride(err)
			}
		}

		// 确保清洗空 enum 和非标准 schema
		if cleaned, cerr := relaycommon.EnsureGeminiSchemaCleanliness(jsonData); cerr == nil && len(cleaned) > 0 {
			jsonData = cleaned
		}

		logger.LogDebug(c, "Gemini request body: %s", jsonData)

		body, closer, err := relaycommon.NewOutboundJSONBody(jsonData)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		defer closer.Close()
		jsonData = nil
		requestBody = body
	}

	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		logger.LogError(c, "Do gemini request failed: "+err.Error())
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")

	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.(*http.Response)
		info.IsStream = info.IsStream || strings.HasPrefix(httpResp.Header.Get("Content-Type"), "text/event-stream")
		if httpResp.StatusCode != http.StatusOK {
			newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
			// reset status code 重置状态码
			service.ResetStatusCode(newAPIError, statusCodeMappingStr)

			// 若上游中转节点将 Google 官方内容安全审查拦截 (PROHIBITED_CONTENT) 包装为非 200 (如 500/503) 返回，
			// 转为标准 200 安全拦截响应，直接返回友好提示并正常结算输入 Token，避免无意义跨渠道重试。
			if isUpstreamGoogleProhibitedContentError(newAPIError) {
				logger.LogInfo(c, fmt.Sprintf("捕获到上游非 200 Google 内容安全审查拦截 (%s)，已转换为标准安全拦截响应并结算输入 Token", newAPIError.Error()))
				synthResp := buildSyntheticGeminiProhibitedContentResponse(info)
				usage, openaiErr := adaptor.DoResponse(c, synthResp, info)
				if openaiErr != nil {
					service.ResetStatusCode(openaiErr, statusCodeMappingStr)
					service.SettleInterruptedRequestIfNeeded(c, info, usage, openaiErr)
					return openaiErr
				}
				service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), nil)
				return nil
			}

			// 只要出现 Token 超限报错，则就进行智能裁剪重试请求（通用自愈）！
			if !c.GetBool("gemini_token_limit_retried") {
				limit, isExceeded := relaycommon.ParseUniversalContextLimit(newAPIError.Error())
				if isExceeded {
					c.Set("gemini_token_limit_retried", true)
					if limit > 0 {
						c.Set("forced_max_tokens", limit)
						common.SetContextKey(c, "forced_max_tokens", limit)
						relaycommon.RecordGlobalModelTokenLimit(info.GetOriginModelName(), limit)
						relaycommon.RecordGlobalModelTokenLimit(info.GetUpstreamModelName(), limit)
					}
					if relaycommon.AutoPruneGeminiChatRequest(c, info, request, limit) {
						logger.LogWarn(c, fmt.Sprintf("收到 Gemini 上游 Token 超限报错 (%s)，已自动通用智能滑动裁剪历史对话，正在立即重试请求...", newAPIError.Error()))
						newJsonData, mErr := common.Marshal(request)
						if mErr == nil {
							if len(info.ParamOverride) > 0 {
								newJsonData, _ = relaycommon.ApplyParamOverrideWithRelayInfo(newJsonData, info)
							}
							if cleaned, cerr := relaycommon.EnsureGeminiSchemaCleanliness(newJsonData); cerr == nil && len(cleaned) > 0 {
								newJsonData = cleaned
							}
							_ = relaycommon.UpdatePrunedRequestBody(c, info)
							newBody, closer, bErr := relaycommon.NewOutboundJSONBody(newJsonData)
							if bErr == nil {
								defer closer.Close()
								retryResp, rErr := adaptor.DoRequest(c, info, newBody)
								if rErr == nil && retryResp != nil {
									retryHttpResp := retryResp.(*http.Response)
									if retryHttpResp.StatusCode == http.StatusOK {
										logger.LogInfo(c, "Gemini Token 超限就地滑动裁剪重试成功，已拿到上游 200 OK 响应")
										usage, openaiErr := adaptor.DoResponse(c, retryHttpResp, info)
										if openaiErr != nil {
											service.ResetStatusCode(openaiErr, statusCodeMappingStr)
											service.SettleInterruptedRequestIfNeeded(c, info, usage, openaiErr)
											return openaiErr
										}
										service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), nil)
										return nil
									}
									newAPIError = service.RelayErrorHandler(c.Request.Context(), retryHttpResp, false)
									service.ResetStatusCode(newAPIError, statusCodeMappingStr)
								}
							}
						}
					}
				}
			}

			// 只要出现图片尺寸超限报错，则自动等比例缩放图片并立即重试！
			if !c.GetBool("gemini_image_dimension_retried") && relaycommon.IsImageDimensionExceededError(newAPIError.Error()) {
				c.Set("gemini_image_dimension_retried", true)
				safeDim := relaycommon.ParseMaxImageDimensionFromError(newAPIError.Error())
				if relaycommon.DownscaleOversizedImagesInGeminiRequest(c, request, safeDim) {
					logger.LogWarn(c, fmt.Sprintf("收到 Gemini 上游图片尺寸超限报错 (%s)，已自动等比例缩放图片并立即重试...", newAPIError.Error()))
					newJsonData, mErr := common.Marshal(request)
					if mErr == nil {
						if len(info.ParamOverride) > 0 {
							newJsonData, _ = relaycommon.ApplyParamOverrideWithRelayInfo(newJsonData, info)
						}
						_ = relaycommon.UpdatePrunedRequestBody(c, info)
						newBody, closer, bErr := relaycommon.NewOutboundJSONBody(newJsonData)
						if bErr == nil {
							defer closer.Close()
							retryResp, rErr := adaptor.DoRequest(c, info, newBody)
							if rErr == nil && retryResp != nil {
								retryHttpResp := retryResp.(*http.Response)
								if retryHttpResp.StatusCode == http.StatusOK {
									logger.LogInfo(c, "Gemini 图片尺寸超限就地缩放重试成功，已拿到上游 200 OK 响应")
									usage, openaiErr := adaptor.DoResponse(c, retryHttpResp, info)
									if openaiErr != nil {
										service.ResetStatusCode(openaiErr, statusCodeMappingStr)
										service.SettleInterruptedRequestIfNeeded(c, info, usage, openaiErr)
										return openaiErr
									}
									service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), nil)
									return nil
								}
								newAPIError = service.RelayErrorHandler(c.Request.Context(), retryHttpResp, false)
								service.ResetStatusCode(newAPIError, statusCodeMappingStr)
							}
						}
					}
				}
			}

			// 只要出现缺少 tool_use.id / functionCall.id 报错，则深度自愈工具调用 ID 并立即重试！
			if !c.GetBool("gemini_tool_id_retried") && relaycommon.IsToolUseIDError(newAPIError.Error()) {
				c.Set("gemini_tool_id_retried", true)
				rawBytes, _ := relaycommon.GetPrunedRequestBody(c, info)
				if len(rawBytes) == 0 {
					rawBytes, _ = common.Marshal(request)
				}
				if repaired, repOk := relaycommon.RepairToolIDsInRawJSON(rawBytes); repOk {
					logger.LogWarn(c, fmt.Sprintf("收到 Gemini 上游缺少工具ID报错 (%s)，已自动深度自愈补齐 tool ID 并立即重试...", newAPIError.Error()))
					_ = relaycommon.UpdatePrunedRequestBody(c, info)
					newBody, closer, bErr := relaycommon.NewOutboundJSONBody(repaired)
					if bErr == nil {
						defer closer.Close()
						retryResp, rErr := adaptor.DoRequest(c, info, newBody)
						if rErr == nil && retryResp != nil {
							retryHttpResp := retryResp.(*http.Response)
							if retryHttpResp.StatusCode == http.StatusOK {
								logger.LogInfo(c, "Gemini 缺少工具ID就地自愈重试成功，已拿到上游 200 OK 响应")
								usage, openaiErr := adaptor.DoResponse(c, retryHttpResp, info)
								if openaiErr != nil {
									service.ResetStatusCode(openaiErr, statusCodeMappingStr)
									service.SettleInterruptedRequestIfNeeded(c, info, usage, openaiErr)
									return openaiErr
								}
								service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), nil)
								return nil
							}
							newAPIError = service.RelayErrorHandler(c.Request.Context(), retryHttpResp, false)
							service.ResetStatusCode(newAPIError, statusCodeMappingStr)
						}
					}
				}
			}

			// 只要出现 Gemini Part 数据未初始化或非标准 Part 顶层字段报错，则深度自愈并立即重试！
			if !c.GetBool("gemini_part_data_retried") && relaycommon.IsGeminiPartDataError(newAPIError.Error()) {
				c.Set("gemini_part_data_retried", true)
				rawBytes, _ := relaycommon.GetPrunedRequestBody(c, info)
				if len(rawBytes) == 0 {
					if storage, sErr := common.GetBodyStorage(c); sErr == nil {
						rawBytes, _ = storage.Bytes()
					}
				}
				if len(rawBytes) == 0 && request != nil {
					rawBytes, _ = common.Marshal(request)
				}
				cleanedBytes, cErr := relaycommon.EnsureGeminiSchemaCleanliness(rawBytes)
				if cErr == nil && len(cleanedBytes) > 0 {
					logger.LogWarn(c, fmt.Sprintf("收到 Gemini 上游 Part 数据格式报错 (%s)，已自动深度自愈并填充有效 data 字段，正在立即重试请求...", newAPIError.Error()))
					if len(info.ParamOverride) > 0 {
						cleanedBytes, _ = relaycommon.ApplyParamOverrideWithRelayInfo(cleanedBytes, info)
					}
					if strings.Contains(strings.ToLower(newAPIError.Error()), "thought signature") || strings.Contains(strings.ToLower(newAPIError.Error()), "invalid argument") {
						if sigStripped, sOk := relaycommon.StripGeminiThoughtSignatures(cleanedBytes); sOk {
							cleanedBytes = sigStripped
						}
					}
					if reCleaned, rcErr := relaycommon.EnsureGeminiSchemaCleanliness(cleanedBytes); rcErr == nil && len(reCleaned) > 0 {
						cleanedBytes = reCleaned
					}
					_ = relaycommon.UpdatePrunedRequestBody(c, info)
					newBody, closer, bErr := relaycommon.NewOutboundJSONBody(cleanedBytes)
					if bErr == nil {
						defer closer.Close()
						retryResp, rErr := adaptor.DoRequest(c, info, newBody)
						if rErr == nil && retryResp != nil {
							retryHttpResp := retryResp.(*http.Response)
							if retryHttpResp.StatusCode == http.StatusOK {
								logger.LogInfo(c, "Gemini Part 数据深度自愈重试成功，已拿到上游 200 OK 响应")
								usage, openaiErr := adaptor.DoResponse(c, retryHttpResp, info)
								if openaiErr != nil {
									service.ResetStatusCode(openaiErr, statusCodeMappingStr)
									service.SettleInterruptedRequestIfNeeded(c, info, usage, openaiErr)
									return openaiErr
								}
								service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), nil)
								return nil
							}
							newAPIError = service.RelayErrorHandler(c.Request.Context(), retryHttpResp, false)
							service.ResetStatusCode(newAPIError, statusCodeMappingStr)
						}
					}
				}
			}

			// 兜底 AI 动态沙箱自愈：若遇到未知参数或协议报错，优先执行 ai_auto_heal_patch.js 极速自愈（未覆盖则异步触发项目自身 AI 演进更新该脚本）
			if !c.GetBool("ai_self_heal_retried") && relaycommon.IsCandidateForAISelfHeal(newAPIError.Error()) {
				rawBytes, _ := relaycommon.GetPrunedRequestBody(c, info)
				if len(rawBytes) == 0 {
					if storage, sErr := common.GetBodyStorage(c); sErr == nil {
						rawBytes, _ = storage.Bytes()
					}
				}
				if len(rawBytes) == 0 && request != nil {
					rawBytes, _ = common.Marshal(request)
				}
				if healedBytes, ruleID, healedOk := relaycommon.TryAISelfHealRequest(c, info, rawBytes, newAPIError.Error()); healedOk {
					logger.LogWarn(c, fmt.Sprintf("触发 Gemini AI 动态脚本自愈 (rule=%s, err=%s)，正在立即重试请求...", ruleID, newAPIError.Error()))
					newBody, closer, bErr := relaycommon.NewOutboundJSONBody(healedBytes)
					if bErr == nil {
						defer closer.Close()
						retryResp, rErr := adaptor.DoRequest(c, info, newBody)
						if rErr == nil && retryResp != nil {
							retryHttpResp := retryResp.(*http.Response)
							if retryHttpResp.StatusCode == http.StatusOK {
								logger.LogInfo(c, fmt.Sprintf("Gemini AI 动态脚本自愈重试成功 (rule=%s)，已拿到上游 200 OK 响应", ruleID))
								usage, openaiErr := adaptor.DoResponse(c, retryHttpResp, info)
								if openaiErr != nil {
									service.ResetStatusCode(openaiErr, statusCodeMappingStr)
									service.SettleInterruptedRequestIfNeeded(c, info, usage, openaiErr)
									return openaiErr
								}
								service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), nil)
								return nil
							}
							newAPIError = service.RelayErrorHandler(c.Request.Context(), retryHttpResp, false)
							service.ResetStatusCode(newAPIError, statusCodeMappingStr)
						}
					}
				}
			}

			return newAPIError
		}
	}

	usage, openaiErr := adaptor.DoResponse(c, resp.(*http.Response), info)
	if openaiErr != nil {
		service.ResetStatusCode(openaiErr, statusCodeMappingStr)
		service.SettleInterruptedRequestIfNeeded(c, info, usage, openaiErr)
		return openaiErr
	}

	service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), nil)
	return nil
}

func GeminiEmbeddingHandler(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)

	isBatch := strings.HasSuffix(c.Request.URL.Path, "batchEmbedContents")
	info.IsGeminiBatchEmbedding = isBatch

	var req dto.Request
	var err error
	var inputTexts []string

	if isBatch {
		batchRequest := &dto.GeminiBatchEmbeddingRequest{}
		err = common.UnmarshalBodyReusable(c, batchRequest)
		if err != nil {
			return types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
		}
		req = batchRequest
		for _, r := range batchRequest.Requests {
			for _, part := range r.Content.Parts {
				if part.Text != "" {
					inputTexts = append(inputTexts, part.Text)
				}
			}
		}
	} else {
		singleRequest := &dto.GeminiEmbeddingRequest{}
		err = common.UnmarshalBodyReusable(c, singleRequest)
		if err != nil {
			return types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
		}
		req = singleRequest
		for _, part := range singleRequest.Content.Parts {
			if part.Text != "" {
				inputTexts = append(inputTexts, part.Text)
			}
		}
	}

	err = helper.ModelMappedHelper(c, info, req)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}
	if err := helper.ApplyReasoningModelSuffix(c, info, req); err != nil {
		return newConvertRequestFailedError(c, info, err)
	}

	req.SetModelName("models/" + info.UpstreamModelName)

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)

	var requestBody io.Reader
	jsonData, err := common.Marshal(req)
	if err != nil {
		return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}

	// apply param override
	if len(info.ParamOverride) > 0 {
		jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
		if err != nil {
			return newAPIErrorFromParamOverride(err)
		}
	}
	logger.LogDebug(c, "Gemini embedding request body: %s", jsonData)
	body, closer, err := relaycommon.NewOutboundJSONBody(jsonData)
	if err != nil {
		return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	defer closer.Close()
	jsonData = nil
	requestBody = body

	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		logger.LogError(c, "Do gemini request failed: "+err.Error())
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")
	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.(*http.Response)
		if httpResp.StatusCode != http.StatusOK {
			newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
			service.ResetStatusCode(newAPIError, statusCodeMappingStr)
			return newAPIError
		}
	}

	usage, openaiErr := adaptor.DoResponse(c, resp.(*http.Response), info)
	if openaiErr != nil {
		service.ResetStatusCode(openaiErr, statusCodeMappingStr)
		service.SettleInterruptedRequestIfNeeded(c, info, usage, openaiErr)
		return openaiErr
	}

	service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), nil)
	return nil
}

func isUpstreamGoogleProhibitedContentError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "prohibited_content") ||
		strings.Contains(msg, "generative ai prohibited use policy") ||
		strings.Contains(msg, "content policy blocked the response")
}

func buildSyntheticGeminiProhibitedContentResponse(info *relaycommon.RelayInfo) *http.Response {
	const jsonPayload = `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`
	header := make(http.Header)
	if info != nil && info.IsStream {
		header.Set("Content-Type", "text/event-stream")
		sseBody := "data: " + jsonPayload + "\n\n"
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     header,
			Body:       io.NopCloser(strings.NewReader(sseBody)),
		}
	}
	header.Set("Content-Type", "application/json")
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(jsonPayload)),
	}
}


