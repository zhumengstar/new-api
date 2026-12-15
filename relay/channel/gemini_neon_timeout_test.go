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
		model    string
		wantDur  time.Duration
		wantBool bool
	}{
		{578, 0, "gemini-4-neon", 90 * time.Second, true},
		{585, 0, "gemini-4-neon", 85 * time.Second, true},
		{588, 0, "gemini-4-neon", 80 * time.Second, true},
		{574, 0, "gemini-4-neon", 45 * time.Second, true},
		{574, 1, "gemini-4-neon", 120 * time.Second, true},
		{451, 0, "gemini-4-neon", 55 * time.Second, true},
		{451, 1, "gemini-4-neon", 120 * time.Second, true},
		{578, 0, "gemini-3.8-flash", 0, false},
	}

	for _, tc := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/"+tc.model+":streamGenerateContent", nil)
		c.Set("retry_count", tc.retry)

		info := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:         tc.chId,
				OriginModelName:   tc.model,
				UpstreamModelName: tc.model,
			},
		}

		gotDur, gotBool := resolveGemini4NeonFirstByteTimeout(c, info)
		if gotBool != tc.wantBool || gotDur != tc.wantDur {
			t.Fatalf("ch=%d retry=%d model=%s => (%v, %v), want (%v, %v)", tc.chId, tc.retry, tc.model, gotDur, gotBool, tc.wantDur, tc.wantBool)
		}
	}
}
