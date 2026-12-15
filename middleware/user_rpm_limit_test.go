package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

func TestCheckUserPerMinuteRateLimitMemory(t *testing.T) {
	prevRedis := common.RedisEnabled
	common.RedisEnabled = false
	defer func() { common.RedisEnabled = prevRedis }()

	gin.SetMode(gin.TestMode)
	const testUserId = 888999

	for i := 0; i < 3; i++ {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		if !checkUserPerMinuteRateLimit(c, testUserId, 3) {
			t.Fatalf("request %d within 3 RPM limit should pass", i+1)
		}
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	if checkUserPerMinuteRateLimit(c, testUserId, 3) {
		t.Fatalf("4th request exceeding 3 RPM limit should be blocked")
	}
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected HTTP 429, got %d", w.Code)
	}
}

func TestIsBlockedLiteModel(t *testing.T) {
	for _, m := range []string{"gemini-2.5-flash-lite", "gemini-3.5-flash-lite", "gemini-3.1-flash-lite-preview", "lite"} {
		if !isBlockedLiteModel(m) {
			t.Fatalf("expected %q to be blocked as lite model", m)
		}
	}
	for _, m := range []string{"gemini-4-neon", "gemini-4-carbon", "gemini-3.8-flash"} {
		if isBlockedLiteModel(m) {
			t.Fatalf("did not expect %q to be blocked as lite model", m)
		}
	}
}
