package common

import (
	"bytes"
	"hash/fnv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// HydrogenCacheAllowPercent 控制 gemini-4-hydrogen 放行缓存计费与透传缓存字段的请求百分比（20%）。
const HydrogenCacheAllowPercent = 20

// IsNoCacheBillingModel 判断是否为 100% 强制无缓存计费的模型。
// - gemini-4-carbon / gemini-4-neon / gemini-4-argon：100% 强制无缓存；
// - 其他模型（含 gemini-4-hydrogen）：此处返回 false，
//   其中 gemini-4-hydrogen 在 ShouldNoCacheForRequest 中按约 20% 保留缓存 / 80% 无缓存处理。
func IsNoCacheBillingModel(modelName string) bool {
	m := strings.ToLower(strings.TrimSpace(modelName))
	switch m {
	case "gemini-4-carbon", "gemini-4-neon", "gemini-4-argon":
		return true
	default:
		return false
	}
}

// ShouldNoCacheForRequest 判断单次请求是否强制无缓存计费与剥离缓存字段：
// - gemini-4-carbon / gemini-4-neon / gemini-4-argon：100% 强制无缓存；
// - gemini-4-hydrogen：仅放行约 20% 请求保留真实缓存（按 requestID 稳定哈希），其余 80% 强制无缓存并剥离缓存字段；
// - 其他所有模型：完全不影响，正常缓存计费与返回。
func ShouldNoCacheForRequest(modelName, requestID string) bool {
	m := strings.ToLower(strings.TrimSpace(modelName))
	switch m {
	case "gemini-4-carbon", "gemini-4-neon", "gemini-4-argon":
		return true
	case "gemini-4-hydrogen":
		if strings.TrimSpace(requestID) == "" {
			return true
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(requestID))
		return (h.Sum32() % 100) >= HydrogenCacheAllowPercent
	}
	return false
}

// ShouldStripCacheForContext 判断当前请求的下游响应是否需要剥离全部缓存字段。
func ShouldStripCacheForContext(c *gin.Context) bool {
	if c == nil {
		return false
	}
	reqID := c.GetString(RequestIdKey)
	if m := strings.TrimSpace(c.GetString("original_model")); m != "" {
		return ShouldNoCacheForRequest(m, reqID)
	}
	if m := strings.TrimSpace(c.GetString("model")); m != "" {
		return ShouldNoCacheForRequest(m, reqID)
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
