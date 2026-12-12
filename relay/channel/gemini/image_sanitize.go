package gemini

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

var geminiInlineMimeAliases = map[string]string{
	"image/jpg":   "image/jpeg",
	"image/pjpeg": "image/jpeg",
	"image/x-png": "image/png",
}

func normalizeInlineMime(mime string) string {
	m := strings.ToLower(strings.TrimSpace(mime))
	if idx := strings.IndexByte(m, ';'); idx >= 0 {
		m = strings.TrimSpace(m[:idx])
	}
	if alias, ok := geminiInlineMimeAliases[m]; ok {
		return alias
	}
	return m
}

func decodeFlexibleBase64(data string) ([]byte, bool, error) {
	dirty := false
	trimmed := strings.TrimSpace(data)
	if len(trimmed) != len(data) {
		dirty = true
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "data:") {
		if comma := strings.IndexByte(trimmed, ','); comma >= 0 {
			trimmed = trimmed[comma+1:]
			dirty = true
		}
	}
	if strings.ContainsAny(trimmed, " \r\n\t") {
		var sb strings.Builder
		sb.Grow(len(trimmed))
		for i := 0; i < len(trimmed); i++ {
			switch trimmed[i] {
			case ' ', '\r', '\n', '\t':
				dirty = true
			default:
				sb.WriteByte(trimmed[i])
			}
		}
		trimmed = sb.String()
	}
	if trimmed == "" {
		return nil, dirty, errors.New("empty base64 data")
	}

	if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
		return b, dirty, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(trimmed); err == nil {
		return b, true, nil
	}
	if b, err := base64.URLEncoding.DecodeString(trimmed); err == nil {
		return b, true, nil
	}
	if b, err := base64.RawURLEncoding.DecodeString(trimmed); err == nil {
		return b, true, nil
	}
	return nil, dirty, errors.New("invalid base64 encoding")
}

func detectMagicImageMime(data []byte) string {
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		brand := strings.ToLower(string(data[8:12]))
		switch brand {
		case "heic", "heix", "hevc", "hevx":
			return "image/heic"
		case "mif1", "msf1", "heif":
			return "image/heif"
		}
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "image/jpeg"
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return "image/gif"
	}
	if len(data) >= 2 && data[0] == 'B' && data[1] == 'M' {
		return "image/bmp"
	}
	if len(data) >= 4 && (bytes.Equal(data[:4], []byte{'I', 'I', '*', 0}) || bytes.Equal(data[:4], []byte{'M', 'M', 0, '*'})) {
		return "image/tiff"
	}
	return http.DetectContentType(data)
}

func sanitizeGeminiInlineData(c *gin.Context, inlineData *dto.GeminiInlineData) error {
	if inlineData == nil || strings.TrimSpace(inlineData.Data) == "" {
		return nil
	}

	rawInput := strings.TrimSpace(inlineData.Data)
	// Extract MIME from data URI if MimeType is empty or generic
	declaredMime := normalizeInlineMime(inlineData.MimeType)
	if strings.HasPrefix(strings.ToLower(rawInput), "data:") {
		if comma := strings.IndexByte(rawInput, ','); comma >= 0 {
			header := rawInput[5:comma]
			if semi := strings.IndexByte(header, ';'); semi >= 0 {
				header = header[:semi]
			}
			headerMime := normalizeInlineMime(header)
			if headerMime != "" && (declaredMime == "" || declaredMime == "application/octet-stream") {
				declaredMime = headerMime
			}
		}
	}

	rawBytes, dirtyB64, err := decodeFlexibleBase64(inlineData.Data)
	if err != nil {
		if strings.HasPrefix(declaredMime, "image/") {
			return fmt.Errorf("invalid input image: %w", err)
		}
		return nil
	}

	magicMime := normalizeInlineMime(detectMagicImageMime(rawBytes))
	isImageDeclared := strings.HasPrefix(declaredMime, "image/") || declaredMime == "" || declaredMime == "application/octet-stream"
	isImageMagic := strings.HasPrefix(magicMime, "image/")

	if !isImageDeclared && !isImageMagic {
		if declaredMime != "" {
			inlineData.MimeType = declaredMime
		}
		if dirtyB64 {
			inlineData.Data = base64.StdEncoding.EncodeToString(rawBytes)
		}
		return nil
	}

	switch magicMime {
	case "image/jpeg", "image/png", "image/webp", "image/heic", "image/heif":
		inlineData.MimeType = magicMime
		if dirtyB64 {
			inlineData.Data = base64.StdEncoding.EncodeToString(rawBytes)
		}
		return nil

	case "image/gif", "image/bmp", "image/tiff":
		img, _, decErr := image.Decode(bytes.NewReader(rawBytes))
		if decErr != nil {
			if c != nil {
				common.SysLog(fmt.Sprintf("sanitizeGeminiInlineData decode %s failed: %v", magicMime, decErr))
			}
			return fmt.Errorf("unable to decode input image (%s): %w", magicMime, decErr)
		}
		var buf bytes.Buffer
		if encErr := png.Encode(&buf, img); encErr != nil {
			return fmt.Errorf("unable to re-encode input image (%s): %w", magicMime, encErr)
		}
		inlineData.MimeType = "image/png"
		inlineData.Data = base64.StdEncoding.EncodeToString(buf.Bytes())
		return nil

	default:
		if strings.HasPrefix(declaredMime, "image/") {
			if c != nil {
				common.SysLog(fmt.Sprintf("sanitizeGeminiInlineData rejected non-image payload: declared=%s detected=%s size=%d", declaredMime, magicMime, len(rawBytes)))
			}
			return fmt.Errorf("invalid input image data: declared %s but detected %s", declaredMime, magicMime)
		}
		if declaredMime != "" {
			inlineData.MimeType = declaredMime
		}
		if dirtyB64 {
			inlineData.Data = base64.StdEncoding.EncodeToString(rawBytes)
		}
		return nil
	}
}

func sanitizeGeminiRequestImages(c *gin.Context, request *dto.GeminiChatRequest) error {
	if request == nil || len(request.Contents) == 0 {
		return nil
	}
	for i := range request.Contents {
		for j := range request.Contents[i].Parts {
			if request.Contents[i].Parts[j].InlineData != nil {
				if err := sanitizeGeminiInlineData(c, request.Contents[i].Parts[j].InlineData); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
