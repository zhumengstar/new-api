package common

import "testing"

func TestShouldNoCacheForRequest(t *testing.T) {
	// carbon / neon / argon：100% 无缓存
	for _, m := range []string{"gemini-4-carbon", "gemini-4-neon", "gemini-4-argon"} {
		if !ShouldNoCacheForRequest(m, "req-0") {
			t.Fatalf("expected %s to be 100%% no-cache", m)
		}
	}

	// 其他模型：完全不影响，正常缓存计费
	for _, m := range []string{"gemini-3.8-flash", "gemini-3.1-pro-preview", "gemini-3.7-flash", "claude-sonnet-4-6", "gpt-4o"} {
		if ShouldNoCacheForRequest(m, "req-0") {
			t.Fatalf("expected %s to keep normal cache billing", m)
		}
	}

	// gemini-4-hydrogen：上游真实命中率仅 ~9.4% (<20%)，放行真实缓存（ShouldNoCacheForRequest == false）
	if ShouldNoCacheForRequest("gemini-4-hydrogen", "req-0") {
		t.Fatalf("expected gemini-4-hydrogen to allow real upstream cache hits while rate < 20%%")
	}
}
