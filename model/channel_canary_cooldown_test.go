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

func TestChannelSiteRateLimitAIMDMultiProbe(t *testing.T) {
	const testChannelId = 999986
	channelRelayHealthMu.Lock()
	delete(channelRelayHealthMap, testChannelId)
	channelRelayHealthMu.Unlock()
	defer func() {
		channelRelayHealthMu.Lock()
		delete(channelRelayHealthMap, testChannelId)
		channelRelayHealthMu.Unlock()
	}()

	if !RecordChannelSiteRateLimited(testChannelId, "maximum 1200 requests in 1 minutes, including failed attempts") {
		t.Fatalf("expected site rate limit activation")
	}
	// 初始 10s 排水期内硬拦截
	if !ShouldSkipSiteRateLimitedChannel(testChannelId, "gemini-3-flash-preview") {
		t.Fatalf("expected skip during initial 10s drain")
	}

	// 模拟进入第一个 15s 探测窗口：允许放行 K=4 笔多样本探测，第 5 笔开始拦截
	now := time.Now().Unix()
	channelRelayHealthMu.Lock()
	st := channelRelayHealthMap[testChannelId]
	st.siteLimitPausedUntil = now - 1
	st.siteLimitWindowStart = now
	channelRelayHealthMu.Unlock()

	released := 0
	for i := 0; i < 10; i++ {
		if !ShouldSkipSiteRateLimitedChannel(testChannelId, "gemini-3-flash-preview") {
			released++
		}
	}
	if released != 4 {
		t.Fatalf("expected 4 probes released in first window, got %d", released)
	}

	// 模拟 4 笔探测里成功 3 笔 (75% >= 60%)，窗口结束应 AIMD 倍增配额至 8
	for i := 0; i < 3; i++ {
		RecordChannelRelayOutcome(testChannelId, true)
	}
	RecordChannelRelayOutcome(testChannelId, false)

	channelRelayHealthMu.Lock()
	st.siteLimitWindowStart = now - 16
	channelRelayHealthMu.Unlock()

	released2 := 0
	for i := 0; i < 15; i++ {
		if !ShouldSkipSiteRateLimitedChannel(testChannelId, "gemini-3-flash-preview") {
			released2++
		}
	}
	if released2 != 8 {
		t.Fatalf("expected AIMD ramp-up to 8 probes in next window, got %d", released2)
	}
}
