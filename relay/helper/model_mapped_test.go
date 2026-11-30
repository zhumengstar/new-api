package helper

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestInferSmartModelName(t *testing.T) {
	cases := []struct {
		origin   string
		expected string
	}{
		{"claude-opus-4-6-c", "claude-opus-4-6"},
		{"claude-opus-4-6-thinking-c", "claude-opus-4-6-thinking"},
		{"gemini-3.1-flash-image-preview-c", "gemini-3.1-flash-image"},
		{"gpt-image-2-c", "gpt-image-2"},
		{"gpt-image-2-high-c", "gpt-image-2-high"},
		{"gemini-3.1-flash-lite-preview", "gemini-3.1-flash-lite"},
		{"gemini-3.1-flash-lite-preview-c", "gemini-3.1-flash-lite"},
		{"claude-opus-4-6", "claude-opus-4-6"},
		{"gpt-4o", "gpt-4o"},
		{"custom-model-c", "custom-model"},
	}

	for _, tc := range cases {
		t.Run(tc.origin, func(t *testing.T) {
			actual := inferSmartModelName(tc.origin)
			assert.Equal(t, tc.expected, actual)
		})
	}
}

func TestModelMappedHelperSmartFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	// 模拟渠道没有配置任何 model_mapping
	c.Set("model_mapping", "{}")

	info := &relaycommon.RelayInfo{
		OriginModelName: "claude-opus-4-6-c",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "claude-opus-4-6-c",
		},
	}

	err := ModelMappedHelper(c, info, nil)
	assert.NoError(t, err)
	assert.True(t, info.IsModelMapped)
	assert.Equal(t, "claude-opus-4-6", info.UpstreamModelName)
}

func TestModelMappedHelperExplicitMappingTakesPrecedence(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	// 显式映射优先级最高
	c.Set("model_mapping", `{"claude-opus-4-6-c":"custom-opus"}`)

	info := &relaycommon.RelayInfo{
		OriginModelName: "claude-opus-4-6-c",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "claude-opus-4-6-c",
		},
	}

	err := ModelMappedHelper(c, info, nil)
	assert.NoError(t, err)
	assert.True(t, info.IsModelMapped)
	assert.Equal(t, "custom-opus", info.UpstreamModelName)
}

func TestModelMappedHelperCycleSafe(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	// 模拟相互重定向死循环配置: A -> B, B -> A
	c.Set("model_mapping", `{"model-a":"model-b", "model-b":"model-a"}`)

	info := &relaycommon.RelayInfo{
		OriginModelName: "model-a",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "model-a",
		},
	}

	err := ModelMappedHelper(c, info, nil)
	// 验证绝对不报错，安全截断
	assert.NoError(t, err)
	assert.True(t, info.IsModelMapped)
	assert.Contains(t, []string{"model-a", "model-b"}, info.UpstreamModelName)
}
