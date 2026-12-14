package service

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

const (
	hostedImageMaxBytes       = 25 * 1024 * 1024 // 25MB
	hostedImageFetchTimeout   = 20 * time.Second
	hostedImageRetention      = 7 * 24 * time.Hour
	hostedImageRoutePrefix    = "/api/images/hosted/"
)

var (
	hostedImageHTTPClient = &http.Client{Timeout: hostedImageFetchTimeout}
	hostedImageCleanOnce  sync.Once
	HostedImagesDirOverride string
)

// HostedImagesDir returns the persistent local directory for hosted upstream images.
func HostedImagesDir() string {
	if p := strings.TrimSpace(HostedImagesDirOverride); p != "" {
		return p
	}
	if st, err := os.Stat("/data"); err == nil && st.IsDir() {
		return "/data/hosted_images"
	}
	return filepath.Join(".", "data", "hosted_images")
}

// ShouldHostUpstreamImage returns true for channel #592 (yottsuno.online) or
// matching upstream image URLs that need local caching and system external URLs.
func ShouldHostUpstreamImage(info *relaycommon.RelayInfo, rawURL string) bool {
	u := strings.ToLower(strings.TrimSpace(rawURL))
	if u == "" || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) {
		return false
	}
	if strings.Contains(u, hostedImageRoutePrefix) {
		return false
	}
	if strings.Contains(u, "yottsuno.online") {
		return true
	}
	if info != nil {
		if info.ChannelId == 592 {
			return true
		}
		if strings.Contains(strings.ToLower(info.ChannelBaseUrl), "yottsuno.online") {
			return true
		}
	}
	return false
}

// ResolveSystemExternalBaseURL returns the system's external origin (preferring
// system_setting.ServerAddress, falling back to request Host/Scheme).
func ResolveSystemExternalBaseURL(c *gin.Context) string {
	if addr := strings.TrimRight(strings.TrimSpace(system_setting.ServerAddress), "/"); addr != "" {
		return addr
	}
	if c != nil && c.Request != nil {
		scheme := "https"
		if proto := strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")); proto != "" {
			scheme = proto
		} else if c.Request.TLS == nil && strings.HasPrefix(c.Request.Host, "127.0.0.1") {
			scheme = "http"
		}
		if host := strings.TrimSpace(c.Request.Host); host != "" {
			return scheme + "://" + host
		}
	}
	return ""
}

func startHostedImageCleanupLoop() {
	hostedImageCleanOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(6 * time.Hour)
			defer ticker.Stop()
			for range ticker.C {
				dir := HostedImagesDir()
				entries, err := os.ReadDir(dir)
				if err != nil {
					continue
				}
				cutoff := time.Now().Add(-hostedImageRetention)
				for _, entry := range entries {
					if entry.IsDir() {
						continue
					}
					info, iErr := entry.Info()
					if iErr == nil && info.ModTime().Before(cutoff) {
						_ = os.Remove(filepath.Join(dir, entry.Name()))
					}
				}
			}
		}()
	})
}

func extAndMimeForImage(headerCT string, data []byte, rawURL string) (string, string) {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(headerCT, ";")[0]))
	if !strings.HasPrefix(ct, "image/") {
		detected := strings.ToLower(http.DetectContentType(data))
		if strings.HasPrefix(detected, "image/") {
			ct = detected
		}
	}
	switch ct {
	case "image/png":
		return ".png", "image/png"
	case "image/webp":
		return ".webp", "image/webp"
	case "image/gif":
		return ".gif", "image/gif"
	case "image/jpeg", "image/jpg":
		return ".jpeg", "image/jpeg"
	}
	lowerURL := strings.ToLower(rawURL)
	switch {
	case strings.Contains(lowerURL, ".png"):
		return ".png", "image/png"
	case strings.Contains(lowerURL, ".webp"):
		return ".webp", "image/webp"
	case strings.Contains(lowerURL, ".gif"):
		return ".gif", "image/gif"
	default:
		return ".jpeg", "image/jpeg"
	}
}

// WantsHostedImageURL returns true only when the caller explicitly requests
// URL output (e.g. OpenAI response_format="url", query ?response_format=url /
// ?image_format=url / ?return_url=true, or X-Image-Format: url).
// Otherwise image responses default to Base64 (inlineData / b64_json).
func WantsHostedImageURL(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if info != nil && info.Request != nil {
		if imgReq, ok := info.Request.(*dto.ImageRequest); ok && strings.EqualFold(strings.TrimSpace(imgReq.ResponseFormat), "url") {
			return true
		}
	}
	if c == nil {
		return false
	}
	if c.GetBool("wants_hosted_image_url") {
		return true
	}
	for _, qKey := range []string{"response_format", "image_format", "output_format"} {
		if strings.EqualFold(strings.TrimSpace(c.Query(qKey)), "url") {
			return true
		}
	}
	if retURL := strings.TrimSpace(c.Query("return_url")); strings.EqualFold(retURL, "true") || retURL == "1" {
		return true
	}
	for _, hKey := range []string{"X-Image-Format", "X-Response-Format"} {
		if strings.EqualFold(strings.TrimSpace(c.GetHeader(hKey)), "url") {
			return true
		}
	}
	return false
}

// FetchUpstreamImageBytes downloads an upstream image URL with timeout and size caps.
func FetchUpstreamImageBytes(rawURL string) (imgBytes []byte, mimeType string, err error) {
	req, reqErr := http.NewRequest(http.MethodGet, rawURL, nil)
	if reqErr != nil {
		return nil, "", reqErr
	}
	resp, doErr := hostedImageHTTPClient.Do(req)
	if doErr != nil {
		return nil, "", doErr
	}
	defer CloseResponseBodyGracefully(resp)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("upstream image fetch failed with status %d", resp.StatusCode)
	}

	limited := io.LimitReader(resp.Body, hostedImageMaxBytes+1)
	imgBytes, readErr := io.ReadAll(limited)
	if readErr != nil {
		return nil, "", readErr
	}
	if len(imgBytes) == 0 {
		return nil, "", fmt.Errorf("upstream image body is empty")
	}
	if len(imgBytes) > hostedImageMaxBytes {
		return nil, "", fmt.Errorf("upstream image exceeds max size %d", hostedImageMaxBytes)
	}
	_, mimeType = extAndMimeForImage(resp.Header.Get("Content-Type"), imgBytes, rawURL)
	return imgBytes, mimeType, nil
}

// SaveHostedImageBytes persists raw image bytes locally and returns our system's external URL.
func SaveHostedImageBytes(c *gin.Context, imgBytes []byte, hintMime string, hintURL string) (hostedURL string, mimeType string, width int, height int, err error) {
	startHostedImageCleanupLoop()
	if len(imgBytes) == 0 {
		return "", "", 0, 0, fmt.Errorf("image bytes are empty")
	}
	if cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(imgBytes)); cfgErr == nil {
		width = cfg.Width
		height = cfg.Height
	}
	ext, mimeType := extAndMimeForImage(hintMime, imgBytes, hintURL)
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	filename := fmt.Sprintf("%d_%s%s", time.Now().UnixMilli(), hex.EncodeToString(rnd[:]), ext)

	dir := HostedImagesDir()
	if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
		return "", "", 0, 0, mkErr
	}
	targetPath := filepath.Join(dir, filename)
	if wErr := os.WriteFile(targetPath, imgBytes, 0o644); wErr != nil {
		return "", "", 0, 0, wErr
	}

	baseURL := ResolveSystemExternalBaseURL(c)
	if baseURL != "" {
		hostedURL = baseURL + hostedImageRoutePrefix + filename
	} else {
		hostedURL = hostedImageRoutePrefix + filename
	}
	return hostedURL, mimeType, width, height, nil
}

// AppendGeneratedImageForLog records a generated image preview entry onto gin.Context
// so DetailsDialog in usage logs can render thumbnails for any image generation
// (both Base64 and URL responses, across Gemini and OpenAI channels).
func AppendGeneratedImageForLog(c *gin.Context, item GeneratedImageInfo) {
	if c == nil || strings.TrimSpace(item.URL) == "" {
		return
	}
	var list []GeneratedImageInfo
	if raw, exists := c.Get("generated_images"); exists {
		if existing, ok := raw.([]GeneratedImageInfo); ok {
			list = existing
		}
	}
	for _, it := range list {
		if it.URL == item.URL {
			return
		}
	}
	list = append(list, item)
	c.Set("generated_images", list)
}

// HostBase64Image decodes a Base64 image, saves it locally, and returns our system's external URL.
func HostBase64Image(c *gin.Context, b64Data string, mimeType string) (hostedURL string, rawLen int, resolvedMime string, width int, height int, err error) {
	clean := strings.TrimSpace(b64Data)
	if idx := strings.Index(clean, ";base64,"); idx != -1 && strings.HasPrefix(clean, "data:") {
		if mimeType == "" {
			mimeType = strings.TrimPrefix(clean[:idx], "data:")
		}
		clean = clean[idx+len(";base64,"):]
	}
	imgBytes, decErr := base64.StdEncoding.DecodeString(clean)
	if decErr != nil {
		imgBytes, decErr = base64.RawStdEncoding.DecodeString(clean)
		if decErr != nil {
			return "", 0, "", 0, 0, decErr
		}
	}
	hostedURL, resolvedMime, width, height, saveErr := SaveHostedImageBytes(c, imgBytes, mimeType, "")
	if saveErr != nil {
		return "", 0, "", 0, 0, saveErr
	}
	return hostedURL, len(imgBytes), resolvedMime, width, height, nil
}

// FetchAndHostUpstreamImage downloads an upstream image, stores it locally,
// extracts its pixel dimensions, and returns our system's external URL.
func FetchAndHostUpstreamImage(c *gin.Context, info *relaycommon.RelayInfo, rawURL string) (hostedURL string, imgBytes []byte, mimeType string, width int, height int, err error) {
	if !ShouldHostUpstreamImage(info, rawURL) {
		return rawURL, nil, "", 0, 0, nil
	}
	imgBytes, mimeType, err = FetchUpstreamImageBytes(rawURL)
	if err != nil {
		return "", nil, "", 0, 0, err
	}
	hostedURL, mimeType, width, height, err = SaveHostedImageBytes(c, imgBytes, mimeType, rawURL)
	if err != nil {
		return "", nil, "", 0, 0, err
	}
	return hostedURL, imgBytes, mimeType, width, height, nil
}

// EstimateImageOutputTokens calculates output tokens smoothly from the actual
// image byte size using a logarithmic curve calibrated to native Gemini image
// channels (#444): ~950 tokens at 170KB, ~1560 at 600KB (2K), ~2780 at 4MB (4K).
func EstimateImageOutputTokens(byteLen int) int {
	if byteLen <= 0 {
		return 0
	}
	tokens := int(math.Round(450.0 + 520.0*math.Log2(1.0+float64(byteLen)/(180.0*1024.0))))
	if tokens < 500 {
		return 500
	}
	return tokens
}

// ResolveHostedImageFile validates a hosted filename and returns its safe disk path and MIME type.
func ResolveHostedImageFile(filename string) (string, string, bool) {
	clean := filepath.Base(strings.TrimSpace(filename))
	if clean == "" || clean == "." || clean == ".." || clean != filename {
		return "", "", false
	}
	if strings.ContainsAny(clean, `/\`) {
		return "", "", false
	}
	targetPath := filepath.Join(HostedImagesDir(), clean)
	st, err := os.Stat(targetPath)
	if err != nil || st.IsDir() {
		return "", "", false
	}
	ext := strings.ToLower(filepath.Ext(clean))
	mimeType := "application/octet-stream"
	switch ext {
	case ".jpg", ".jpeg":
		mimeType = "image/jpeg"
	case ".png":
		mimeType = "image/png"
	case ".webp":
		mimeType = "image/webp"
	case ".gif":
		mimeType = "image/gif"
	}
	return targetPath, mimeType, true
}
