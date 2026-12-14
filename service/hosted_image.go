package service

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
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

// FetchAndHostUpstreamImage downloads an upstream image, stores it locally,
// extracts its pixel dimensions for token estimation, and returns our system's external URL.
func FetchAndHostUpstreamImage(c *gin.Context, info *relaycommon.RelayInfo, rawURL string) (hostedURL string, imgBytes []byte, mimeType string, width int, height int, err error) {
	if !ShouldHostUpstreamImage(info, rawURL) {
		return rawURL, nil, "", 0, 0, nil
	}
	startHostedImageCleanupLoop()

	req, reqErr := http.NewRequest(http.MethodGet, rawURL, nil)
	if reqErr != nil {
		return "", nil, "", 0, 0, reqErr
	}
	resp, doErr := hostedImageHTTPClient.Do(req)
	if doErr != nil {
		return "", nil, "", 0, 0, doErr
	}
	defer CloseResponseBodyGracefully(resp)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, "", 0, 0, fmt.Errorf("upstream image fetch failed with status %d", resp.StatusCode)
	}

	limited := io.LimitReader(resp.Body, hostedImageMaxBytes+1)
	imgBytes, readErr := io.ReadAll(limited)
	if readErr != nil {
		return "", nil, "", 0, 0, readErr
	}
	if len(imgBytes) == 0 {
		return "", nil, "", 0, 0, fmt.Errorf("upstream image body is empty")
	}
	if len(imgBytes) > hostedImageMaxBytes {
		return "", nil, "", 0, 0, fmt.Errorf("upstream image exceeds max size %d", hostedImageMaxBytes)
	}

	if cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(imgBytes)); cfgErr == nil {
		width = cfg.Width
		height = cfg.Height
	}

	ext, mimeType := extAndMimeForImage(resp.Header.Get("Content-Type"), imgBytes, rawURL)
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	filename := fmt.Sprintf("%d_%s%s", time.Now().UnixMilli(), hex.EncodeToString(rnd[:]), ext)

	dir := HostedImagesDir()
	if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
		return "", nil, "", 0, 0, mkErr
	}
	targetPath := filepath.Join(dir, filename)
	if wErr := os.WriteFile(targetPath, imgBytes, 0o644); wErr != nil {
		return "", nil, "", 0, 0, wErr
	}

	baseURL := ResolveSystemExternalBaseURL(c)
	if baseURL != "" {
		hostedURL = baseURL + hostedImageRoutePrefix + filename
	} else {
		hostedURL = hostedImageRoutePrefix + filename
	}
	return hostedURL, imgBytes, mimeType, width, height, nil
}

// EstimateImageOutputTokens returns Google's official image output token tier
// (747 / 1120 / 1680 / 2520) from actual pixel dimensions, falling back to
// actual image byte size if dimensions cannot be decoded.
func EstimateImageOutputTokens(width, height, byteLen int) int {
	if width > 0 && height > 0 {
		maxDim := width
		if height > maxDim {
			maxDim = height
		}
		switch {
		case maxDim <= 640:
			return 747
		case maxDim <= 1536:
			return 1120
		case maxDim <= 3072:
			return 1680
		default:
			return 2520
		}
	}
	if byteLen <= 0 {
		return 0
	}
	switch {
	case byteLen <= 250*1024:
		return 747
	case byteLen <= 600*1024:
		return 1120
	case byteLen <= 1536*1024:
		return 1680
	default:
		return 2520
	}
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
