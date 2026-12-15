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
