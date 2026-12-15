package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

func TestWriteTinyPromptProbeResponseFormats(t *testing.T) {
	gin.SetMode(gin.TestMode)

	formats := []struct {
		name   string
		format types.RelayFormat
		stream bool
	}{
		{"openai_nonstream", types.RelayFormatOpenAI, false},
		{"openai_stream", types.RelayFormatOpenAI, true},
		{"gemini_nonstream", types.RelayFormatGemini, false},
		{"gemini_stream", types.RelayFormatGemini, true},
		{"claude_nonstream", types.RelayFormatClaude, false},
		{"claude_stream", types.RelayFormatClaude, true},
	}

	for _, tc := range formats {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

		info := &relaycommon.RelayInfo{
			RelayFormat: tc.format,
			RequestMeta: relaycommon.RequestMeta{
				OriginModelName: "gemini-4-neon",
				IsStream:        tc.stream,
			},
		}
		usage := writeTinyPromptProbeResponse(c, info, 3)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", tc.name, w.Code)
		}
		if !strings.Contains(w.Body.String(), tinyPromptProbeReplyText) {
			t.Fatalf("%s: body missing reply text, got: %s", tc.name, w.Body.String())
		}
		if usage == nil || usage.PromptTokens != 3 || usage.CompletionTokens <= 0 {
			t.Fatalf("%s: unexpected usage %+v", tc.name, usage)
		}
	}
}
