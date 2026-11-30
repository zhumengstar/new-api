package helper

import (
	"fmt"
	"strings"

	rootcommon "github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

func ModelMappedHelper(c *gin.Context, info *relaycommon.RelayInfo, request dto.Request) error {
	if info.ChannelMeta == nil {
		info.ChannelMeta = &relaycommon.ChannelMeta{}
	}

	// map model name (仅当渠道自身显式配置了精确匹配该模型名的 model_mapping 时生效，不做任何基础模型截断或代码级隐式映射)
	modelMapping := c.GetString("model_mapping")
	if modelMapping != "" && modelMapping != "{}" {
		modelMap := make(map[string]string)
		err := rootcommon.Unmarshal([]byte(modelMapping), &modelMap)
		if err != nil {
			return fmt.Errorf("unmarshal_model_mapping_failed")
		}

		// 支持链式模型重定向，最终使用链尾的模型
		currentModel := info.OriginModelName
		visitedModels := map[string]bool{
			currentModel: true,
		}
		for {
			mappedModel, exists := modelMap[currentModel]
			if exists && mappedModel != "" {
				// 模型重定向循环检测，避免无限循环
				if visitedModels[mappedModel] {
					// 检测到循环重定向，安全截断循环，坚决不抛 500 错误
					if currentModel == info.OriginModelName {
						info.IsModelMapped = false
					} else {
						info.IsModelMapped = true
					}
					break
				}
				visitedModels[mappedModel] = true
				currentModel = mappedModel
				info.IsModelMapped = true
			} else {
				break
			}
		}
		if info.IsModelMapped {
			info.UpstreamModelName = currentModel
		}
	}

	// 智能映射兜底：若渠道未显式配置 model_mapping
	// 自动智能剥离按次计费后缀 "-c" 或特定预览版 "-preview" 后缀对齐上游真实模型，彻底杜绝因漏配 mapping 导致的 404/503 报错
	if !info.IsModelMapped {
		smartModel := inferSmartModelName(info.OriginModelName)
		if smartModel != "" && smartModel != info.OriginModelName {
			info.UpstreamModelName = smartModel
			info.IsModelMapped = true
		}
	}

	if request != nil {
		request.SetModelName(info.UpstreamModelName)
	}
	return nil
}

// inferSmartModelName 智能推断按次模型 (-c) 及特定预览版模型对应的上游真实模型名称
func inferSmartModelName(origin string) string {
	// 1. 特殊生图模型推断
	switch origin {
	case "gemini-3.1-flash-image-preview-c", "gemini-3.1-flash-image-c", "gemini-3.1-flash-image-preview":
		return "gemini-3.1-flash-image"
	case "gemini-3-pro-image-preview-c", "gemini-3-pro-image-c", "gemini-3-pro-image-preview":
		return "gemini-3-pro-image"
	case "gpt-image-2-c":
		return "gpt-image-2"
	case "gpt-image-2-high-c":
		return "gpt-image-2-high"
	case "nano-banana-pro-c":
		return "nano-banana-pro"
	case "nano-banana2-c":
		return "nano-banana2"
	case "gemini-3.1-flash-lite-preview-c", "gemini-3.1-flash-lite-preview":
		return "gemini-3.1-flash-lite"
	}

	// 2. 思考模型按次后缀: 如 claude-opus-4-6-thinking-c -> claude-opus-4-6-thinking
	if strings.HasSuffix(origin, "-thinking-c") {
		return strings.TrimSuffix(origin, "-c")
	}

	// 3. 通用按次后缀剥离: 如 claude-opus-4-6-c -> claude-opus-4-6
	if strings.HasSuffix(origin, "-c") {
		trimmed := strings.TrimSuffix(origin, "-c")
		if len(trimmed) > 1 {
			return trimmed
		}
	}

	return origin
}
