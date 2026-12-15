package model

import (
	"testing"
)

func TestKalmanTokenizerCalibrationIgnoresWebReverseOutliers(t *testing.T) {
	resetAdaptiveEstimatorsForTest()

	// 初始先验对 gemini 为 ~0.90 下界略低于 0.90
	initCal := CalibrateEstimatedInputTokens("gemini-4-neon", 10000)
	if initCal < 7200 || initCal > 9200 {
		t.Fatalf("unexpected initial calibrated tokens: %d", initCal)
	}

	// 喂入正常样本：真实上游始终比本地少 15% (ratio = 0.85)
	for i := 0; i < 20; i++ {
		ObserveTokenizerCalibration("gemini-4-neon", "gemini-4-neon", 10000, 8500)
	}
	afterNormal := CalibrateEstimatedInputTokens("gemini-4-neon", 10000)
	if afterNormal < 7900 || afterNormal > 8600 {
		t.Fatalf("expected calibrated tokens ~8000-8500 after 0.85 convergence, got %d", afterNormal)
	}

	// 喂入官逆漏报异常样本（344 vs 25000）：必须被忽略，不能污染卡尔曼状态
	for i := 0; i < 10; i++ {
		ObserveTokenizerCalibration("gemini-4-neon", "Count-[官]gemini-4-carbon", 25000, 344)
	}
	afterOutlier := CalibrateEstimatedInputTokens("gemini-4-neon", 10000)
	if afterOutlier != afterNormal {
		t.Fatalf("web-reverse outlier polluted kalman filter: before=%d after=%d", afterNormal, afterOutlier)
	}
}

func TestConservativeCacheRatioTracksVolatility(t *testing.T) {
	resetUserModelCacheStatsForTest()

	// 先 0% 后突跳 90%，方差上升使保守上界明显高于普通均值
	RecordUserModelCacheSample(202, "gemini-4-hydrogen", 100000, 0)
	RecordUserModelCacheSample(202, "gemini-4-hydrogen", 100000, 90000)

	meanRatio := GetUserModelRecentCacheRatio(202, "gemini-4-hydrogen")
	consRatio := GetUserModelConservativeCacheRatio(202, "gemini-4-hydrogen")
	if consRatio <= meanRatio {
		t.Fatalf("expected conservative cache ratio (%.4f) > mean (%.4f) under high volatility", consRatio, meanRatio)
	}
}

func TestLogNormalBayesAndPinballOutputPrediction(t *testing.T) {
	resetAdaptiveEstimatorsForTest()

	shortFeat := RequestOutputFeatures{HasTools: true, HasThinking: false, IsStream: true, EstimatedInput: 10000}
	longFeat := RequestOutputFeatures{HasTools: false, HasThinking: true, IsStream: true, EstimatedInput: 40000}

	// 用户 556 高频短输出 (40 tokens)
	for i := 0; i < 25; i++ {
		ObserveOutputTokensSample(556, "gemini-4-argon", 40, shortFeat)
	}
	// 用户 777 稳定长思考输出 (2500 tokens)
	for i := 0; i < 25; i++ {
		ObserveOutputTokensSample(777, "gemini-4-argon", 2500, longFeat)
	}

	predShort := PredictConservativeOutputTokens(556, "gemini-4-argon", shortFeat)
	predLong := PredictConservativeOutputTokens(777, "gemini-4-argon", longFeat)

	if predShort >= 220 {
		t.Fatalf("expected short-output user prediction < 220, got %d", predShort)
	}
	if predLong <= predShort*3 {
		t.Fatalf("expected long-thinking user prediction (%d) >> short user (%d)", predLong, predShort)
	}
}

func TestBetaPosteriorChannelHealth(t *testing.T) {
	resetAdaptiveEstimatorsForTest()

	pInit := ChannelSuccessProbabilityPosterior(578, "gemini-4-neon")
	for i := 0; i < 15; i++ {
		ObserveChannelModelOutcome(578, "gemini-4-neon", true)
	}
	pGood := ChannelSuccessProbabilityPosterior(578, "gemini-4-neon")
	if pGood <= pInit {
		t.Fatalf("expected posterior after successes (%.4f) > initial (%.4f)", pGood, pInit)
	}

	for i := 0; i < 10; i++ {
		ObserveChannelModelOutcome(588, "gemini-4-neon", false)
	}
	pBad := ChannelSuccessProbabilityPosterior(588, "gemini-4-neon")
	if pBad >= 0.40 {
		t.Fatalf("expected posterior after 10 failures < 0.40, got %.4f", pBad)
	}
}

func TestChannelModelGranularLatencyPenalty(t *testing.T) {
	resetAdaptiveEstimatorsForTest()

	for i := 0; i < 5; i++ {
		ObserveChannelModelLatency(574, "gemini-3-flash-preview", 4000, false)
		ObserveChannelModelLatency(574, "gemini-4-neon", 82000, false)
	}
	penFlash := GetChannelModelLatencyPenaltyUSD(574, "gemini-3-flash-preview")
	penNeon := GetChannelModelLatencyPenaltyUSD(574, "gemini-4-neon")
	if penFlash != 0 {
		t.Fatalf("expected 0 latency penalty for fast flash model, got %.4f", penFlash)
	}
	if penNeon <= 0.008 {
		t.Fatalf("expected >0.008 latency penalty for 82s neon model, got %.4f", penNeon)
	}
}

func TestDynamicPolicyMetaControllerAdaptsToLossesAndBlocks(t *testing.T) {
	resetAdaptiveEstimatorsForTest()

	z0, m0, c0 := GetDynamicPolicyParams("gemini-4-argon")
	// 注入亏损样本，二阶元控制器必须自动收紧分位数、抬高安全垫与 CVaR 权重
	for i := 0; i < 8; i++ {
		ObserveSettledProfitOutcome("gemini-4-argon", 0.015, 0.025)
	}
	zLoss, mLoss, cLoss := GetDynamicPolicyParams("gemini-4-argon")
	if zLoss >= z0 {
		t.Fatalf("expected tighter quantileZ after losses: z0=%.4f zLoss=%.4f", z0, zLoss)
	}
	if mLoss <= m0 || cLoss <= c0 {
		t.Fatalf("expected higher margin & cvar after losses: m=(%.4f->%.4f) c=(%.4f->%.4f)", m0, mLoss, c0, cLoss)
	}

	// 零亏损且防亏拦截率高时，应适度放宽分位与安全垫以抢回利润单
	resetAdaptiveEstimatorsForTest()
	for i := 0; i < 20; i++ {
		ObserveCostGuardBlock("gemini-4-neon")
	}
	zBlk, mBlk, _ := GetDynamicPolicyParams("gemini-4-neon")
	if zBlk <= z0 || mBlk >= m0 {
		t.Fatalf("expected relaxed params under zero loss + high block rate: z=(%.4f->%.4f) m=(%.4f->%.4f)", z0, zBlk, m0, mBlk)
	}
}

func TestBetaPosteriorAdaptiveForgettingOnConsecutiveFails(t *testing.T) {
	resetAdaptiveEstimatorsForTest()

	for i := 0; i < 20; i++ {
		ObserveChannelModelOutcome(588, "gemini-4-neon", true)
	}
	pHealthy := ChannelSuccessProbabilityPosterior(588, "gemini-4-neon")

	// 突发连续 5 次失败触发加速遗忘 (gamma=0.880)，必须迅速拉低成功率后验
	for i := 0; i < 5; i++ {
		ObserveChannelModelOutcome(588, "gemini-4-neon", false)
	}
	pBurst := ChannelSuccessProbabilityPosterior(588, "gemini-4-neon")
	if pBurst >= pHealthy-0.15 {
		t.Fatalf("expected rapid posterior drop under consecutive fails: healthy=%.4f burst=%.4f", pHealthy, pBurst)
	}
}
