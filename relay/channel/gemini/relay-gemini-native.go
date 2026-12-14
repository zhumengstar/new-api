package gemini

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func rewriteGeminiResponseModelBytes(c *gin.Context, info *relaycommon.RelayInfo, body []byte, originModel string) []byte {
	if len(body) == 0 {
		return body
	}
	if mv := gjson.GetBytes(body, "modelVersion"); mv.Exists() {
		helper.InspectAndRecordUpstreamResponseModel(c, info, mv.String())
		if originModel != "" {
			if updated, err := sjson.SetBytes(body, "modelVersion", originModel); err == nil {
				body = updated
			}
		}
	}
	if m := gjson.GetBytes(body, "model"); m.Exists() {
		helper.InspectAndRecordUpstreamResponseModel(c, info, m.String())
		if originModel != "" {
			if updated, err := sjson.SetBytes(body, "model", originModel); err == nil {
				body = updated
			}
		}
	}
	// 剥离上游透传的内部计费字段，并把 #589 等逆向渠道的空 candidates/parts 块规范化为与 #574 一致的标准结构
	if gjson.GetBytes(body, "usageMetadata.billing_usage").Exists() {
		if updated, err := sjson.DeleteBytes(body, "usageMetadata.billing_usage"); err == nil {
			body = updated
		}
	}
	cands := gjson.GetBytes(body, "candidates")
	if cands.IsArray() {
		candArr := cands.Array()
		if len(candArr) == 0 && gjson.GetBytes(body, "usageMetadata").Exists() {
			if updated, err := sjson.SetRawBytes(body, "candidates.0", []byte(`{"content":{"role":"model","parts":[{"text":""}]},"index":0}`)); err == nil {
				body = updated
			}
		} else if len(candArr) > 0 {
			parts := gjson.GetBytes(body, "candidates.0.content.parts")
			if parts.IsArray() && len(parts.Array()) == 0 {
				if updated, err := sjson.SetRawBytes(body, "candidates.0.content.parts.0", []byte(`{"text":""}`)); err == nil {
					body = updated
				}
			}
		}
	}
	return body
}

func rewriteGeminiResponseModelString(c *gin.Context, info *relaycommon.RelayInfo, data string, originModel string) string {
	if data == "" {
		return data
	}
	if !strings.Contains(data, "modelVersion") &&
		!strings.Contains(data, `"model"`) &&
		!strings.Contains(data, "billing_usage") &&
		!strings.Contains(data, `"candidates":[]`) &&
		!strings.Contains(data, `"parts":[]`) {
		return data
	}
	return string(rewriteGeminiResponseModelBytes(c, info, []byte(data), originModel))
}

func GeminiTextGenerationHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	// 读取响应体
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	logger.LogDebug(c, "Gemini native response body: %s", responseBody)

	// 解析为 Gemini 原生响应格式
	var geminiResponse dto.GeminiChatResponse
	err = common.Unmarshal(responseBody, &geminiResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	countGeminiBillableFunctionCalls(info, &geminiResponse)

	isSafetyBlock := false
	var blockReason string
	var finishMsg *string
	hasRealOutput := hasRealGeminiCandidateOutput(&geminiResponse)

	if geminiResponse.PromptFeedback != nil && geminiResponse.PromptFeedback.BlockReason != nil && IsGeminiBlockReason(*geminiResponse.PromptFeedback.BlockReason) {
		isSafetyBlock = true
		blockReason = *geminiResponse.PromptFeedback.BlockReason
		common.SetContextKey(c, constant.ContextKeyAdminRejectReason, fmt.Sprintf("gemini_block_reason=%s", blockReason))
	} else {
		for _, cand := range geminiResponse.Candidates {
			if cand.FinishReason != nil && IsGeminiBlockReason(*cand.FinishReason) {
				isSafetyBlock = true
				blockReason = *cand.FinishReason
				finishMsg = cand.FinishMessage
				common.SetContextKey(c, constant.ContextKeyAdminRejectReason, fmt.Sprintf("gemini_block_reason=%s", blockReason))
				break
			}
		}
	}

	if len(geminiResponse.Candidates) == 0 {
		if isSafetyBlock {
			refusalText := FormatGeminiBlockRefusalText(blockReason, finishMsg)
			safetyReason := blockReason
			geminiResponse.Candidates = []dto.GeminiChatCandidate{
				{
					Content: dto.GeminiChatContent{
						Role: "model",
						Parts: []dto.GeminiPart{
							{Text: refusalText},
						},
					},
					FinishReason: &safetyReason,
				},
			}
			newBody, errMarshal := common.Marshal(&geminiResponse)
			if errMarshal == nil {
				responseBody = newBody
			}
			usage := buildUsageFromGeminiResponse(c, info, &geminiResponse)
			zeroBillingUsageCompletion(&usage)
			responseBody = rewriteGeminiResponseModelBytes(c, info, responseBody, info.GetOriginModelName())
	service.IOCopyBytesGracefully(c, resp, responseBody)
			return &usage, nil
		}
		isClientTimeout := service.IsClientCanceled(c, nil) ||
			(c.Request != nil && c.Request.Context().Err() != nil) ||
			(info != nil && !info.StartTime.IsZero() && time.Since(info.StartTime) >= 150*time.Second)
		if isClientTimeout {
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "client_canceled")
		} else {
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "gemini_empty_candidates")
		}
		responseBody = rewriteGeminiResponseModelBytes(c, info, responseBody, info.GetOriginModelName())
	service.IOCopyBytesGracefully(c, resp, responseBody)
		return nil, nil
	}

	// 如果命中审查且 content 为空，回填明确拒绝文本，拒绝白屏空回
	if isSafetyBlock {
		modified := false
		for i := range geminiResponse.Candidates {
			cand := &geminiResponse.Candidates[i]
			if len(cand.Content.Parts) == 0 && cand.FinishReason != nil && IsGeminiBlockReason(*cand.FinishReason) {
				cand.Content.Role = "model"
				cand.Content.Parts = []dto.GeminiPart{
					{Text: FormatGeminiBlockRefusalText(*cand.FinishReason, cand.FinishMessage)},
				}
				modified = true
			}
		}
		if modified {
			newBody, errMarshal := common.Marshal(&geminiResponse)
			if errMarshal == nil {
				responseBody = newBody
			}
		}
	}

	if !isSafetyBlock {
		if hostedChanged, _ := rewriteGeminiHostedImagesAndEstimateTokens(c, info, &geminiResponse); hostedChanged {
			if newBody, errMarshal := common.Marshal(&geminiResponse); errMarshal == nil {
				responseBody = newBody
			}
		}
	}

	// 如果上游返回了内联生成图片但漏算了图片档位基础 Token（如 nano-banana-2 仅上报思考 Token），自动补齐并同步回写响应体
	if !isSafetyBlock && ensureGeminiInlineImageUsageMetadata(&geminiResponse) {
		if newBody, errMarshal := common.Marshal(&geminiResponse); errMarshal == nil {
			responseBody = newBody
		}
	}

	// 计算使用量（优先上游 UsageMetadata，缺失时本地估算并保留 Gemini 计费语义）
	usage := buildUsageFromGeminiResponse(c, info, &geminiResponse)
	if isSafetyBlock && !hasRealOutput {
		zeroBillingUsageCompletion(&usage)
	}

	if usage.CompletionTokens == 0 {
		logger.LogWarn(c, fmt.Sprintf("GEMINI_NATIVE_ZERO_TOKEN_DEBUG: req_id=%s, model=%s, candidates_count=%d, has_usage=%v, prompt_tok=%d, cand_tok=%d, body=%s",
			c.GetString(common.RequestIdKey), info.UpstreamModelName, len(geminiResponse.Candidates),
			geminiResponse.HasUsageMetadata, geminiResponse.UsageMetadata.PromptTokenCount, geminiResponse.UsageMetadata.CandidatesTokenCount,
			string(responseBody)))
	}

	responseBody = rewriteGeminiResponseModelBytes(c, info, responseBody, info.GetOriginModelName())
	service.IOCopyBytesGracefully(c, resp, responseBody)

	return &usage, nil
}

func NativeGeminiEmbeddingHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	logger.LogDebug(c, "Gemini native embedding response body: %s", responseBody)

	usage := service.ResponseText2Usage(c, "", info.UpstreamModelName, info.GetEstimatePromptTokens())

	if info.IsGeminiBatchEmbedding {
		var geminiResponse dto.GeminiBatchEmbeddingResponse
		err = common.Unmarshal(responseBody, &geminiResponse)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	} else {
		var geminiResponse dto.GeminiEmbeddingResponse
		err = common.Unmarshal(responseBody, &geminiResponse)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	}

	responseBody = rewriteGeminiResponseModelBytes(c, info, responseBody, info.GetOriginModelName())
	service.IOCopyBytesGracefully(c, resp, responseBody)

	return usage, nil
}

func GeminiTextGenerationStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	helper.SetEventStreamHeaders(c)

	usage, err := geminiStreamHandler(c, info, resp, func(data string, geminiResponse *dto.GeminiChatResponse) bool {
		data = rewriteGeminiResponseModelString(c, info, data, info.GetOriginModelName())
		err := helper.StringData(c, data)
		if err != nil {
			logger.LogError(c, "failed to write stream data: "+err.Error())
			return false
		}
		info.SendResponseCount++
		info.MarkStreamContentSent()
		return true
	})
	if err != nil {
		return usage, err
	}
	if !info.HasStreamContentSent() && strings.Contains(common.GetContextKeyString(c, constant.ContextKeyAdminRejectReason), "gemini_block_reason=") {
		return usage, types.NewOpenAIError(
			fmt.Errorf("gemini safety block: %s", common.GetContextKeyString(c, constant.ContextKeyAdminRejectReason)),
			types.ErrorCodePromptBlocked,
			http.StatusBadRequest,
		)
	}
	return usage, nil
}
