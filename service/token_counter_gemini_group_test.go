package service

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

func TestIsGroupRequiringTokenCountIncludesGeminiGroups(t *testing.T) {
	if !IsGroupRequiringTokenCount(&relaycommon.RelayInfo{UsingGroup: "Gemini组"}) {
		t.Fatalf("expected Gemini组 to require token counting")
	}
	if !IsGroupRequiringTokenCount(&relaycommon.RelayInfo{UsingGroup: "Gemini4按次组"}) {
		t.Fatalf("expected Gemini4按次组 to require token counting")
	}
	if IsGroupRequiringTokenCount(&relaycommon.RelayInfo{UsingGroup: "default"}) {
		t.Fatalf("did not expect default group to force token counting")
	}
}

func TestEstimateRequestTokenForGeminiGroupWhenCountTokenDisabled(t *testing.T) {
	prev := constant.CountToken
	constant.CountToken = false
	defer func() { constant.CountToken = prev }()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(string(constant.ContextKeyOriginalModel), "gemini-4-neon")

	longText := strings.Repeat("hello world context token test ", 500)
	req := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{
				Role:  "user",
				Parts: []dto.GeminiPart{{Text: longText}},
			},
		},
	}
	info := &relaycommon.RelayInfo{
		UsingGroup:      "Gemini组",
		OriginModelName: "gemini-4-neon",
	}

	tokens, err := EstimateRequestToken(c, req.GetTokenCountMeta(), info)
	if err != nil {
		t.Fatalf("EstimateRequestToken failed: %v", err)
	}
	if tokens < 1000 {
		t.Fatalf("expected estimated prompt tokens >= 1000 for long Gemini request, got %d", tokens)
	}
}

func TestEstimateRequestTokenIncludesGeminiSystemToolsAndFunctionCalls(t *testing.T) {
	prev := constant.CountToken
	constant.CountToken = false
	defer func() { constant.CountToken = prev }()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(string(constant.ContextKeyOriginalModel), "gemini-4-neon")

	sysText := strings.Repeat("system worldbook context instruction ", 400)
	toolResp := strings.Repeat("tool output payload data ", 300)
	req := &dto.GeminiChatRequest{
		SystemInstructions: &dto.GeminiChatContent{
			Parts: []dto.GeminiPart{{Text: sysText}},
		},
		Tools: json.RawMessage(`[{"functionDeclarations":[{"name":"read_file","description":"` + strings.Repeat("desc ", 200) + `"}]}]`),
		Contents: []dto.GeminiChatContent{
			{
				Role: "user",
				Parts: []dto.GeminiPart{
					{Text: "continue"},
					{FunctionResponse: &dto.GeminiFunctionResponse{
						Name:     "read_file",
						Response: map[string]any{"content": toolResp},
					}},
				},
			},
		},
	}
	info := &relaycommon.RelayInfo{
		UsingGroup:      "Gemini组",
		OriginModelName: "gemini-4-neon",
	}

	tokens, err := EstimateRequestToken(c, req.GetTokenCountMeta(), info)
	if err != nil {
		t.Fatalf("EstimateRequestToken failed: %v", err)
	}
	if tokens < 2000 {
		t.Fatalf("expected >= 2000 tokens from systemInstruction+tools+functionResponse, got %d", tokens)
	}
}
