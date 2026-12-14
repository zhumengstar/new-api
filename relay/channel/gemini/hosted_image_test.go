package gemini

import (
	"bytes"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/require"
)

func TestRewriteGeminiHostedImagesAndEstimateTokens(t *testing.T) {
	tmpDir := t.TempDir()
	prevDir := service.HostedImagesDirOverride
	service.HostedImagesDirOverride = tmpDir
	t.Cleanup(func() { service.HostedImagesDirOverride = prevDir })

	prevAddr := system_setting.ServerAddress
	system_setting.ServerAddress = "https://vip.muling.store"
	t.Cleanup(func() { system_setting.ServerAddress = prevAddr })

	// 2048x2048 JPEG -> maps to 1680 official Gemini image tokens (<= 3072)
	img := image.NewRGBA(image.Rect(0, 0, 2048, 2048))
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 40}))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:      592,
			ChannelBaseUrl: "https://api.yottsuno.online",
		},
	}
	resp := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{
							FileData: &dto.GeminiFileData{
								MimeType: "image/jpeg",
								FileUri:  srv.URL + "/images/123.jpeg",
							},
						},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount: 11,
		},
	}

	expectedTok := service.EstimateImageOutputTokens(buf.Len())
	changed, extraTok := rewriteGeminiHostedImagesAndEstimateTokens(nil, info, resp)
	require.True(t, changed)
	require.Equal(t, expectedTok, extraTok)
	require.True(t, strings.HasPrefix(resp.Candidates[0].Content.Parts[0].FileData.FileUri, "https://vip.muling.store/api/images/hosted/"))
	require.Equal(t, expectedTok, resp.UsageMetadata.CandidatesTokenCount)
	require.Equal(t, 11+expectedTok, resp.UsageMetadata.TotalTokenCount)
	require.True(t, resp.HasUsageMetadata)
}
