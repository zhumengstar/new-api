package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestResolveAutoChannelModelMapping_PeerAndSibling(t *testing.T) {
	prevCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() {
		common.MemoryCacheEnabled = prevCache
	})

	peerBaseURL := "https://aiwenxiu.xyz"
	peerMapping := `{"gemini-3.6-flash":"gemini-3.8-flash","gemini-3.7-flash":"gemini-3.8-flash"}`
	emptyMapping := `{}`
	apiloopURL := "https://www.apiloop.top"
	schedulerURL := "http://147.124.216.251:18331"

	channelSyncLock.Lock()
	channelsIDM = map[int]*Channel{
		486: {
			Id:           486,
			Status:       common.ChannelStatusEnabled,
			BaseURL:      &peerBaseURL,
			Models:       "gemini-3.6-flash,gemini-3.7-flash,gemini-3.8-flash",
			ModelMapping: &peerMapping,
		},
		471: {
			Id:           471,
			Status:       common.ChannelStatusEnabled,
			BaseURL:      &peerBaseURL,
			Models:       "gemini-3.6-flash,gemini-3.7-flash,gemini-3.8-flash",
			ModelMapping: &emptyMapping,
		},
		483: {
			Id:           483,
			Status:       common.ChannelStatusEnabled,
			BaseURL:      &apiloopURL,
			Models:       "claude-opus-4-6,claude-opus-4-6-c,claude-opus-4-6-thinking,claude-opus-4-6-thinking-c",
			ModelMapping: &emptyMapping,
		},
		457: {
			Id:           457,
			Status:       common.ChannelStatusEnabled,
			BaseURL:      &schedulerURL,
			Models:       "gemini-2.5-flash,gemini-3-flash,gemini-3.1-flash-lite,gemini-3.8-flash-tiered",
			ModelMapping: &emptyMapping,
		},
	}
	channelSyncLock.Unlock()

	// 1. 同 BaseURL 兄弟渠道已配置的 model_mapping 自动复用
	target, ok := ResolveAutoChannelModelMapping(471, "gemini-3.6-flash")
	require.True(t, ok)
	require.Equal(t, "gemini-3.8-flash", target)

	// 2. 当前渠道 models 列表中去 -c 后缀自动对齐
	target, ok = ResolveAutoChannelModelMapping(483, "claude-opus-4-6-c")
	require.True(t, ok)
	require.Equal(t, "claude-opus-4-6", target)

	target, ok = ResolveAutoChannelModelMapping(483, "claude-opus-4-6-thinking-c")
	require.True(t, ok)
	require.Equal(t, "claude-opus-4-6-thinking", target)

	// 3. 本地调度器 (18331) 自动将 gemini-3.8-flash 映射到 gemini-3.8-flash-tiered，将 gemini-3.1-flash-lite-preview 映射到 gemini-3.1-flash-lite
	target, ok = ResolveAutoChannelModelMapping(457, "gemini-3.8-flash")
	require.True(t, ok)
	require.Equal(t, "gemini-3.8-flash-tiered", target)

	target, ok = ResolveAutoChannelModelMapping(457, "gemini-3.1-flash-lite-preview")
	require.True(t, ok)
	require.Equal(t, "gemini-3.1-flash-lite", target)
}

func TestMatchBestUpstreamModel(t *testing.T) {
	// 1. 渠道 #381 (sub.xtapi.site) 真实 /v1/models 场景
	xtapiModels := []string{
		"gemini-2.0-flash",
		"gemini-2.5-flash",
		"gemini-2.5-flash-image",
		"gemini-3.5-flash",
		"gemini-3-flash-preview",
		"gemini-3.1-pro-preview",
		"gemini-3.1-flash-image",
	}
	target, verified := MatchBestUpstreamModel("gemini-3.8-flash", "gemini-3.8-flash", xtapiModels)
	require.True(t, verified)
	require.Equal(t, "gemini-3.5-flash", target)

	target, verified = MatchBestUpstreamModel("gemini-3-flash", "gemini-3-flash", xtapiModels)
	require.True(t, verified)
	require.Equal(t, "gemini-3-flash-preview", target)

	target, verified = MatchBestUpstreamModel("gemini-3.1-flash-lite-preview", "gemini-3.1-flash-lite-preview", xtapiModels)
	require.True(t, verified)
	require.Equal(t, "gemini-2.5-flash", target)

	// 2. 渠道 #254 (18333) 小香蕉图像模型自动映射场景
	schedulerModels := []string{
		"gemini-2.5-flash",
		"gemini-3-flash",
		"gemini-3.1-flash-lite",
		"gemini-3.1-flash-image",
		"gemini-3.8-flash-tiered",
	}
	target, verified = MatchBestUpstreamModel("gemini-3.1-flash-image-preview-c", "gemini-3.1-flash-image-preview-c", schedulerModels)
	require.True(t, verified)
	require.Equal(t, "gemini-3.1-flash-image", target)

	target, verified = MatchBestUpstreamModel("gemini-3-flash-preview", "gemini-3-flash-preview", schedulerModels)
	require.True(t, verified)
	require.Equal(t, "gemini-3-flash", target)

	// 3. 图像模型 nano-banana 别名自动识别场景
	bananaModels := []string{"nano-banana-2", "nano-banana-pro"}
	target, verified = MatchBestUpstreamModel("gemini-3.1-flash-image-preview-c", "gemini-3.1-flash-image-preview-c", bananaModels)
	require.True(t, verified)
	require.Equal(t, "nano-banana-2", target)

	target, verified = MatchBestUpstreamModel("gemini-3-pro-image-preview-c", "gemini-3-pro-image-preview-c", bananaModels)
	require.True(t, verified)
	require.Equal(t, "nano-banana-pro", target)
}
