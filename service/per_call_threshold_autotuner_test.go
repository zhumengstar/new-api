package service

import "testing"

func TestComputeOptimalPerCallThreshold(t *testing.T) {
	// 模拟 gemini-4-argon ($0.04/次)：25K 为负，30K 翻正，35K 为正
	samples := []autoTuneBucketSample{
		{bucket: 20000, reqs: 10, sumRev: 0.45}, // 0.45*(2/3) - 0.40 = -0.10
		{bucket: 25000, reqs: 10, sumRev: 0.56}, // 0.56*(2/3) - 0.40 = -0.026
		{bucket: 30000, reqs: 10, sumRev: 0.78}, // 0.78*(2/3) - 0.40 = +0.12
		{bucket: 35000, reqs: 10, sumRev: 0.85}, // 0.85*(2/3) - 0.40 = +0.166
	}
	got, changed, gain := ComputeOptimalPerCallThreshold(samples, 0.04, 45000, 25)
	if !changed || got != 30000 || gain <= 0 {
		t.Fatalf("expected (30000, true, >0), got (%d, %v, %.4f)", got, changed, gain)
	}

	// 当前值已等于最优值时不抖动更新
	got2, changed2, _ := ComputeOptimalPerCallThreshold(samples, 0.04, 30000, 25)
	if changed2 || got2 != 30000 {
		t.Fatalf("expected no change at 30000, got (%d, %v)", got2, changed2)
	}

	// 样本不足时不调整
	small := []autoTuneBucketSample{{bucket: 30000, reqs: 5, sumRev: 0.50}}
	got3, changed3, _ := ComputeOptimalPerCallThreshold(small, 0.04, 45000, 25)
	if changed3 || got3 != 45000 {
		t.Fatalf("expected no change with small sample, got (%d, %v)", got3, changed3)
	}
}
