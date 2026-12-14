package gemini

import (
	"bytes"
	"encoding/base64"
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
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRewriteGeminiHostedImagesAndEstimateTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tmpDir := t.TempDir()
	prevDir := service.HostedImagesDirOverride
	service.HostedImagesDirOverride = tmpDir
	t.Cleanup(func() { service.HostedImagesDirOverride = prevDir })

	prevAddr := system_setting.ServerAddress
	system_setting.ServerAddress = "https://vip.muling.store"
	t.Cleanup(func() { system_setting.ServerAddress = prevAddr })

	img := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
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
	expectedTok := service.EstimateImageOutputTokens(buf.Len())

	// 1. Default mode (no response_format=url): upstream URL -> converted to B64 inlineData
	defaultCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	defaultCtx.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-nano-banana-3:generateContent", nil)

	respDefault := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{FileData: &dto.GeminiFileData{MimeType: "image/jpeg", FileUri: srv.URL + "/images/123.jpeg"}},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{PromptTokenCount: 11},
	}
	changed, extraTok := rewriteGeminiHostedImagesAndEstimateTokens(defaultCtx, info, respDefault)
	require.True(t, changed)
	require.Equal(t, expectedTok, extraTok)
	require.Nil(t, respDefault.Candidates[0].Content.Parts[0].FileData)
	require.NotNil(t, respDefault.Candidates[0].Content.Parts[0].InlineData)
	require.Equal(t, base64.StdEncoding.EncodeToString(buf.Bytes()), respDefault.Candidates[0].Content.Parts[0].InlineData.Data)
	require.Equal(t, expectedTok, respDefault.UsageMetadata.CandidatesTokenCount)
	genRaw, exists := defaultCtx.Get("generated_images")
	require.True(t, exists)
	genList, ok := genRaw.([]service.GeneratedImageInfo)
	require.True(t, ok)
	require.Len(t, genList, 1)
	require.True(t, strings.HasPrefix(genList[0].URL, "https://vip.muling.store/api/images/hosted/"))

	// 2. Explicit URL mode (?response_format=url): upstream URL -> system hosted URL
	urlCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	urlCtx.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-nano-banana-3:generateContent?response_format=url", nil)

	respURL := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{FileData: &dto.GeminiFileData{MimeType: "image/jpeg", FileUri: srv.URL + "/images/123.jpeg"}},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{PromptTokenCount: 11},
	}
	changed, extraTok = rewriteGeminiHostedImagesAndEstimateTokens(urlCtx, info, respURL)
	require.True(t, changed)
	require.Equal(t, expectedTok, extraTok)
	require.NotNil(t, respURL.Candidates[0].Content.Parts[0].FileData)
	require.True(t, strings.HasPrefix(respURL.Candidates[0].Content.Parts[0].FileData.FileUri, "https://vip.muling.store/api/images/hosted/"))

	// 3. Explicit URL mode (?response_format=url) with inlineData B64 upstream -> converted to system hosted URL
	respInlineToURL := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{InlineData: &dto.GeminiInlineData{MimeType: "image/jpeg", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{PromptTokenCount: 11},
	}
	changed, _ = rewriteGeminiHostedImagesAndEstimateTokens(urlCtx, info, respInlineToURL)
	require.True(t, changed)
	require.Nil(t, respInlineToURL.Candidates[0].Content.Parts[0].InlineData)
	require.NotNil(t, respInlineToURL.Candidates[0].Content.Parts[0].FileData)
	require.True(t, strings.HasPrefix(respInlineToURL.Candidates[0].Content.Parts[0].FileData.FileUri, "https://vip.muling.store/api/images/hosted/"))
}

func TestNormalizeGeminiStreamChunkMatchesNative(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 589,
		},
	}

	// #589 empty parts[] STOP chunk -> normalized to non-empty parts:[{"text":""}]
	stopChunk := `{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"STOP","index":0}],"modelVersion":"[官逆]gemini-4-argon"}`
	outStop := rewriteGeminiResponseModelString(ctx, info, stopChunk, "gemini-4-argon")
	require.NotContains(t, outStop, `"parts":[]`)
	require.Contains(t, outStop, `"parts":[{"text":""}]`)
	require.Contains(t, outStop, `"modelVersion":"gemini-4-argon"`)

	// #589 empty candidates[] + billing_usage chunk -> normalized with candidate[0] and stripped billing_usage
	tailChunk := `{"candidates":[],"usageMetadata":{"promptTokenCount":13,"candidatesTokenCount":4,"totalTokenCount":17,"billing_usage":{"source":"gemini_chat"}}}`
	outTail := rewriteGeminiResponseModelString(ctx, info, tailChunk, "gemini-4-argon")
	require.NotContains(t, outTail, "billing_usage")
	require.NotContains(t, outTail, `"candidates":[]`)
	require.Contains(t, outTail, `"parts":[{"text":""}]`)
}
