package common

import (
	"bytes"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// IsNoCacheBillingModel 判断是否为强制无缓存计费、无缓存响应且日志不展示缓存命中的模型。
func IsNoCacheBillingModel(modelName string) bool {
	m := strings.ToLower(strings.TrimSpace(modelName))
	switch m {
	case "gemini-4-carbon", "gemini-4-neon", "gemini-4-argon":
		return true
	default:
		return false
	}
}

// ShouldStripCacheForContext 判断当前请求的下游响应是否需要剥离全部缓存字段。
func ShouldStripCacheForContext(c *gin.Context) bool {
	if c == nil {
		return false
	}
	if IsNoCacheBillingModel(c.GetString("original_model")) {
		return true
	}
	if IsNoCacheBillingModel(c.GetString("model")) {
		return true
	}
	return false
}

var cacheFieldPaths = []string{
	// Gemini native format
	"usageMetadata.cachedContentTokenCount",
	"usageMetadata.cacheTokensDetails",
	// OpenAI chat completions & responses format
	"usage.prompt_tokens_details.cached_tokens",
	"usage.prompt_tokens_details.cached_tokens_details",
	"usage.prompt_tokens_details.cached_creation_tokens",
	"usage.prompt_tokens_details.cache_write_tokens",
	"usage.input_tokens_details.cached_tokens",
	"usage.prompt_cache_hit_tokens",
	"usage.prompt_cache_miss_tokens",
	"usage.cached_tokens",
	// Anthropic format
	"usage.cache_read_input_tokens",
	"usage.cache_creation_input_tokens",
	"usage.cache_creation",
	"message.usage.cache_read_input_tokens",
	"message.usage.cache_creation_input_tokens",
	"message.usage.cache_creation",
}

// StripCacheFieldsFromJSONBytes 删除 JSON 响应中所有缓存命中/写入字段，使结构与无缓存响应一致。
func StripCacheFieldsFromJSONBytes(data []byte) []byte {
	if len(data) == 0 || !bytes.Contains(bytes.ToLower(data), []byte("cache")) {
		return data
	}
	out := data
	for _, path := range cacheFieldPaths {
		if gjson.GetBytes(out, path).Exists() {
			if updated, err := sjson.DeleteBytes(out, path); err == nil {
				out = updated
			}
		}
	}
	// 如果 prompt_tokens_details 已被清空为空对象 {}，一并移除
	for _, objPath := range []string{"usage.prompt_tokens_details", "usage.input_tokens_details"} {
		res := gjson.GetBytes(out, objPath)
		if res.Exists() && res.IsObject() && len(res.Map()) == 0 {
			if updated, err := sjson.DeleteBytes(out, objPath); err == nil {
				out = updated
			}
		}
	}
	return out
}

// StripCacheFieldsFromJSONString 删除 SSE 单条 JSON 文本中的缓存字段，非 JSON 或不含 cache 时零开销原样返回。
func StripCacheFieldsFromJSONString(str string) string {
	if str == "" || !strings.Contains(strings.ToLower(str), "cache") {
		return str
	}
	return string(StripCacheFieldsFromJSONBytes([]byte(str)))
}
