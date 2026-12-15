package channel

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

func TestResolveGemini4NeonFirstByteTimeout(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		chId     int
		retry    int
		elapsed  time.Duration
		model    string
		wantDur  time.Duration
		wantBool bool
	}{
		{578, 0, 0, "gemini-4-neon", 90 * time.Second, true},
		{578, 1, 45 * time.Second, "gemini-4-neon", 0, false}, // 已耗 45s，加 90s 无剩余重试时间，继续等待到最后
		{585, 0, 0, "gemini-4-neon", 85 * time.Second, true},
		{588, 0, 0, "gemini-4-neon", 80 * time.Second, true},
		{574, 0, 0, "gemini-4-neon", 45 * time.Second, true},
		{574, 1, 10 * time.Second, "gemini-4-neon", 0, false}, // 兜底按量等待到最后
		{451, 0, 0, "gemini-4-neon", 55 * time.Second, true},
		{451, 1, 10 * time.Second, "gemini-4-neon", 0, false}, // 兜底按量等待到最后
		{578, 0, 0, "gemini-3.8-flash", 0, false},
	}

	for _, tc := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/"+tc.model+":streamGenerateContent", nil)
		c.Set("retry_count", tc.retry)
		if tc.elapsed > 0 {
			c.Set("relay_loop_started_at", time.Now().Add(-tc.elapsed))
		}

		info := &relaycommon.RelayInfo{
			OriginModelName: tc.model,
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId: tc.chId,
			},
		}

		gotDur, gotBool := resolveGemini4NeonFirstByteTimeout(c, info)
		if gotBool != tc.wantBool || gotDur != tc.wantDur {
			t.Fatalf("ch=%d retry=%d elapsed=%v model=%s => (%v, %v), want (%v, %v)", tc.chId, tc.retry, tc.elapsed, tc.model, gotDur, gotBool, tc.wantDur, tc.wantBool)
		}
	}
}
