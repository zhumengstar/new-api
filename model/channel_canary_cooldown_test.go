package model

import (
	"testing"
	"time"
)

func TestNextProbeCooldownCanaryOneMinute(t *testing.T) {
	if got := NextProbeCooldown(1, true, "status_code=429, request failed"); got != 1*time.Minute {
		t.Fatalf("per-call 429 cooldown = %v, want 1m", got)
	}
	if got := NextProbeCooldown(3, true, "status_code=503, no available Gemini account"); got != 1*time.Minute {
		t.Fatalf("per-call 503 cooldown = %v, want 1m", got)
	}
	if got := NextProbeCooldown(1, true, "status_code=404, model_not_found"); got != 12*time.Hour {
		t.Fatalf("per-call 404 cooldown = %v, want 12h", got)
	}
	if got := NextProbeCooldown(1, false, "status_code=404, model_not_found"); got != 6*time.Hour {
		t.Fatalf("normal 404 cooldown = %v, want 6h", got)
	}
	if got := NextProbeCooldown(1, true, `bad response status code 503, body: {"error":{"code":"model_not_found","message":"The model is temporarily overloaded or unavailable. Please try again later."}}`); got != 1*time.Minute {
		t.Fatalf("503 temporarily overloaded with code model_not_found cooldown = %v, want 1m", got)
	}
	if got := NextProbeCooldown(1, false, `status_code=503, The model is temporarily overloaded or unavailable.`); got != 1*time.Minute {
		t.Fatalf("503 unavailable cooldown = %v, want 1m", got)
	}
}

func TestChannelRelayCanaryHalfOpenOneMinute(t *testing.T) {
	const testChannelId = 999988
	channelRelayHealthMu.Lock()
	delete(channelRelayHealthMap, testChannelId)
	channelRelayHealthMu.Unlock()
	defer func() {
		channelRelayHealthMu.Lock()
		delete(channelRelayHealthMap, testChannelId)
		channelRelayHealthMu.Unlock()
	}()

	for i := 0; i < 4; i++ {
		RecordChannelRelayOutcome(testChannelId, false)
		if IsChannelTemporarilyDemoted(testChannelId) {
			t.Fatalf("should not be demoted after %d failures", i+1)
		}
	}
	RecordChannelRelayOutcome(testChannelId, false)
	if !IsChannelTemporarilyDemoted(testChannelId) {
		t.Fatalf("should be demoted after 5 consecutive failures")
	}

	// 模拟 60 秒冷却到期：半开态仅放行 1 笔金丝雀请求
	channelRelayHealthMu.Lock()
	channelRelayHealthMap[testChannelId].demotedUntil = time.Now().Unix() - 1
	channelRelayHealthMu.Unlock()

	if IsChannelTemporarilyDemoted(testChannelId) {
		t.Fatalf("first call after 60s cooldown should be released as canary")
	}
	if !IsChannelTemporarilyDemoted(testChannelId) {
		t.Fatalf("concurrent second call should stay demoted while canary is in flight")
	}

	// 金丝雀请求成功后立即全量恢复
	RecordChannelRelayOutcome(testChannelId, true)
	if IsChannelTemporarilyDemoted(testChannelId) {
		t.Fatalf("should recover immediately after canary success")
	}
}

func TestChannelSiteRateLimitImmediateDemotion(t *testing.T) {
	const testChannelId = 999987
	channelRelayHealthMu.Lock()
	delete(channelRelayHealthMap, testChannelId)
	channelRelayHealthMu.Unlock()
	defer func() {
		channelRelayHealthMu.Lock()
		delete(channelRelayHealthMap, testChannelId)
		channelRelayHealthMu.Unlock()
	}()

	if !RecordChannelSiteRateLimited(testChannelId, "status_code=503, You have reached the total request limit: maximum 1200 requests in 1 minutes") {
		t.Fatalf("expected site rate limit message to trigger immediate demotion")
	}
	if !IsChannelTemporarilyDemoted(testChannelId) {
		t.Fatalf("expected channel to be immediately demoted for 30s")
	}
	if RecordChannelSiteRateLimited(testChannelId, "status_code=500, normal transient error") {
		t.Fatalf("did not expect normal error to trigger site rate limit demotion")
	}
}
