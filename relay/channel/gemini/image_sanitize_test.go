package gemini

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func makeTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func makeTestJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, nil))
	return buf.Bytes()
}

func makeTestGIF(t *testing.T) []byte {
	t.Helper()
	img := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Black, color.White})
	var buf bytes.Buffer
	require.NoError(t, gif.Encode(&buf, img, nil))
	return buf.Bytes()
}

func TestSanitizeGeminiInlineData(t *testing.T) {
	pngB64 := base64.StdEncoding.EncodeToString(makeTestPNG(t))
	jpgB64 := base64.StdEncoding.EncodeToString(makeTestJPEG(t))
	gifB64 := base64.StdEncoding.EncodeToString(makeTestGIF(t))

	t.Run("fixes mismatched mimeType for png bytes", func(t *testing.T) {
		part := &dto.GeminiInlineData{
			MimeType: "image/jpeg",
			Data:     pngB64,
		}
		require.NoError(t, sanitizeGeminiInlineData(nil, part))
		require.Equal(t, "image/png", part.MimeType)
		require.Equal(t, pngB64, part.Data)
	})

	t.Run("normalizes image/jpg and strips data URI + newlines", func(t *testing.T) {
		part := &dto.GeminiInlineData{
			MimeType: "image/jpg",
			Data:     "data:image/jpg;base64," + jpgB64[:8] + "\n" + jpgB64[8:],
		}
		require.NoError(t, sanitizeGeminiInlineData(nil, part))
		require.Equal(t, "image/jpeg", part.MimeType)
		require.Equal(t, jpgB64, part.Data)
	})

	t.Run("transcodes gif to png", func(t *testing.T) {
		part := &dto.GeminiInlineData{
			MimeType: "image/gif",
			Data:     gifB64,
		}
		require.NoError(t, sanitizeGeminiInlineData(nil, part))
		require.Equal(t, "image/png", part.MimeType)
		decoded, err := base64.StdEncoding.DecodeString(part.Data)
		require.NoError(t, err)
		require.Equal(t, "image/png", detectMagicImageMime(decoded))
	})

	t.Run("rejects html payload disguised as image", func(t *testing.T) {
		part := &dto.GeminiInlineData{
			MimeType: "image/jpeg",
			Data:     base64.StdEncoding.EncodeToString([]byte("<html><body>403 Forbidden</body></html>")),
		}
		err := sanitizeGeminiInlineData(nil, part)
		require.Error(t, err)
	})

	t.Run("preserves non-image pdf payload", func(t *testing.T) {
		pdfB64 := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\n..."))
		part := &dto.GeminiInlineData{
			MimeType: "application/pdf",
			Data:     pdfB64,
		}
		require.NoError(t, sanitizeGeminiInlineData(nil, part))
		require.Equal(t, "application/pdf", part.MimeType)
		require.Equal(t, pdfB64, part.Data)
	})
}
