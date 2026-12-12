package common

import "testing"

func TestShouldNoCacheForRequest(t *testing.T) {
	// 其他所有模型：100% 无缓存
	for _, m := range []string{"gemini-4-carbon", "gemini-4-neon", "gemini-4-argon", "gemini-3.8-flash", "gemini-3.1-pro-preview", "gemini-3.7-flash"} {
		if !ShouldNoCacheForRequest(m, "req-0") {
			t.Fatalf("expected %s to be 100%% no-cache", m)
		}
	}

	// gemini-4-hydrogen：约 20% 概率保留缓存（ShouldNoCacheForRequest == false）
	keepCache := 0
	total := 1000
	for i := 0; i < total; i++ {
		reqID := "req-test-" + string(rune('a'+(i%26))) + "-" + string(rune('0'+(i/26)%10)) + "-" + string(rune('A'+(i/260)%26))
		if !ShouldNoCacheForRequest("gemini-4-hydrogen", reqID) {
			keepCache++
		}
	}
	if keepCache < 140 || keepCache > 260 {
		t.Fatalf("expected ~20%% (~200/%d) cache keep for gemini-4-hydrogen, got %d", total, keepCache)
	}

	// 同一 requestID 多次调用必须一致
	first := ShouldNoCacheForRequest("gemini-4-hydrogen", "fixed-req-id-123")
	if ShouldNoCacheForRequest("gemini-4-hydrogen", "fixed-req-id-123") != first {
		t.Fatalf("expected deterministic decision for same requestID")
	}
}
