package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestResolveAutoChannelModelMapping_NoImplicitCrossMapping(t *testing.T) {
	prevCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() {
		common.MemoryCacheEnabled = prevCache
	})

	peerBaseURL := "http://147.124.216.251:8050"
	peerMapping := `{"gemini-4-argon":"gemini-3.1-pro-preview"}`
	emptyMapping := `{}`

	channelSyncLock.Lock()
	channelsIDM = map[int]*Channel{
		458: {
			Id:           458,
			Status:       common.ChannelStatusEnabled,
			BaseURL:      &peerBaseURL,
			Models:       "gemini-4-argon,gemini-3.1-pro-preview",
			ModelMapping: &peerMapping,
		},
		459: {
			Id:           459,
			Status:       common.ChannelStatusEnabled,
			BaseURL:      &peerBaseURL,
			Models:       "gemini-4-argon,gemini-3.1-pro-preview",
			ModelMapping: &emptyMapping,
		},
	}
	channelSyncLock.Unlock()

	// 未配置 model_mapping 的渠道 #459 严禁复用同 BaseURL 兄弟渠道 #458 的映射，必须保持原生模型
	target, ok := ResolveAutoChannelModelMapping(459, "gemini-4-argon")
	require.False(t, ok)
	require.Empty(t, target)

	// MatchBestUpstreamModel 严禁自动将原生模型替换为其他模型
	target, verified := MatchBestUpstreamModel("gemini-4-argon", "gemini-4-argon", []string{"gemini-3.1-pro-preview"})
	require.False(t, verified)
	require.Empty(t, target)
}
