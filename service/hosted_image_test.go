package service

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/require"
)

func TestFetchAndHostUpstreamImage(t *testing.T) {
	tmpDir := t.TempDir()
	prevDir := HostedImagesDirOverride
	HostedImagesDirOverride = tmpDir
	t.Cleanup(func() { HostedImagesDirOverride = prevDir })

	prevAddr := system_setting.ServerAddress
	system_setting.ServerAddress = "https://vip.muling.store"
	t.Cleanup(func() { system_setting.ServerAddress = prevAddr })

	// Create a 16x16 PNG in memory
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 255, G: 220, B: 0, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:      592,
			ChannelBaseUrl: "https://api.yottsuno.online",
		},
	}
	require.True(t, ShouldHostUpstreamImage(info, srv.URL+"/images/test.png"))
	require.False(t, ShouldHostUpstreamImage(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 444}}, "https://example.com/a.png"))

	hostedURL, rawBytes, mime, w, h, err := FetchAndHostUpstreamImage(nil, info, srv.URL+"/images/test.png")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(hostedURL, "https://vip.muling.store/api/images/hosted/"))
	require.True(t, strings.HasSuffix(hostedURL, ".png"))
	require.Equal(t, "image/png", mime)
	require.Equal(t, 16, w)
	require.Equal(t, 16, h)
	require.Equal(t, buf.Bytes(), rawBytes)

	filename := strings.TrimPrefix(hostedURL, "https://vip.muling.store/api/images/hosted/")
	filePath, resolvedMime, ok := ResolveHostedImageFile(filename)
	require.True(t, ok)
	require.Equal(t, "image/png", resolvedMime)
	diskBytes, rErr := os.ReadFile(filePath)
	require.NoError(t, rErr)
	require.Equal(t, buf.Bytes(), diskBytes)

	// Path traversal must be rejected
	_, _, badOK := ResolveHostedImageFile("../etc/passwd")
	require.False(t, badOK)
}

func TestEstimateImageOutputTokens(t *testing.T) {
	require.Equal(t, 747, EstimateImageOutputTokens(512, 512, 0))
	require.Equal(t, 1120, EstimateImageOutputTokens(1024, 1024, 0))
	require.Equal(t, 1680, EstimateImageOutputTokens(2048, 2048, 0))
	require.Equal(t, 2520, EstimateImageOutputTokens(4096, 4096, 0))

	// Byte-size fallback when dimensions are unavailable
	require.Equal(t, 747, EstimateImageOutputTokens(0, 0, 120*1024))
	require.Equal(t, 1120, EstimateImageOutputTokens(0, 0, 380*1024))
	require.Equal(t, 1680, EstimateImageOutputTokens(0, 0, 900*1024))
	require.Equal(t, 2520, EstimateImageOutputTokens(0, 0, 2*1024*1024))
}
