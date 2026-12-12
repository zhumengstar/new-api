package model

import (
	"testing"
)

func TestCacheHitTrackerEMAAndEffectiveInput(t *testing.T) {
	resetUserModelCacheStatsForTest()

	// 无历史缓存时返回原值
	if got := EffectiveInputTokensForCacheAwareRouting(101, "gemini-4-hydrogen", 100000); got != 100000 {
		t.Fatalf("expected 100000 without history, got %d", got)
	}

	// 记录一次 80% 缓存命中
	RecordUserModelCacheSample(101, "gemini-4-hydrogen", 100000, 80000)
	ratio := GetUserModelRecentCacheRatio(101, "gemini-4-hydrogen")
	if ratio < 0.79 || ratio > 0.81 {
		t.Fatalf("expected ratio ~0.80, got %.4f", ratio)
	}
	// 有效输入 = 100000 * (1 - 0.90*0.80) = 28000
	eff := EffectiveInputTokensForCacheAwareRouting(101, "gemini-4-hydrogen", 100000)
	if eff < 27500 || eff > 28500 {
		t.Fatalf("expected eff ~28000, got %d", eff)
	}

	// 下一轮未命中缓存 (0%)，EMA = 0.8*0.4 + 0*0.6 = 0.32
	RecordUserModelCacheSample(101, "gemini-4-hydrogen", 100000, 0)
	ratio2 := GetUserModelRecentCacheRatio(101, "gemini-4-hydrogen")
	if ratio2 < 0.31 || ratio2 > 0.33 {
		t.Fatalf("expected EMA ratio ~0.32, got %.4f", ratio2)
	}

	// 无缓存计费模型不受影响
	RecordUserModelCacheSample(101, "gemini-4-neon", 100000, 90000)
	if got := GetUserModelRecentCacheRatio(101, "gemini-4-neon"); got != 0 {
		t.Fatalf("expected 0 for no-cache model gemini-4-neon, got %.4f", got)
	}
	if got := EffectiveInputTokensForCacheAwareRouting(101, "gemini-4-neon", 100000); got != 100000 {
		t.Fatalf("expected 100000 for no-cache model gemini-4-neon, got %d", got)
	}
}
