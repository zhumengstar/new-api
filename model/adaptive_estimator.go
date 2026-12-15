package model

import (
	"math"
	"strings"
	"sync"
	"time"
)

// RequestOutputFeatures 描述单次请求影响输出长度和成本的结构特征。
type RequestOutputFeatures struct {
	HasTools       bool
	HasThinking    bool
	IsStream       bool
	MaxTokens      int
	EstimatedInput int
}

// ============================================================================
// 第 1 层：一维卡尔曼滤波（Kalman Filter）校准本地分词器与上游真实 Token 偏差
// ============================================================================

type kalmanRatioState struct {
	alpha     float64 // 缩放比 E[upstream_prompt / local_estimate]
	variance  float64 // 估计不确定度方差 P
	samples   int64
	updatedAt int64
}

var (
	kalmanMu     sync.RWMutex
	kalmanStates = make(map[string]*kalmanRatioState)
)

const (
	kalmanProcessNoiseQ = 0.0005
	kalmanMeasNoiseR    = 0.0100
)

func normalizeModelFamily(modelName string) string {
	m := strings.ToLower(strings.TrimSpace(modelName))
	if m == "" {
		return "default"
	}
	for _, prefix := range []string{
		"gemini-4-neon",
		"gemini-4-carbon",
		"gemini-4-argon",
		"gemini-4-hydrogen",
		"gemini-3.8-flash",
		"gemini-3.7-flash",
		"gemini-3.6-flash",
		"gemini-3.5-flash",
		"gemini-3-flash",
		"gemini-3.1-pro",
		"gemini-2.5-flash",
		"gemini-2.5-pro",
		"claude-opus",
		"claude-sonnet",
		"claude-haiku",
	} {
		if strings.Contains(m, prefix) {
			return prefix
		}
	}
	if strings.Contains(m, "gemini") {
		return "gemini-other"
	}
	if strings.Contains(m, "claude") {
		return "claude-other"
	}
	return "default"
}

func defaultKalmanPrior(family string) (float64, float64) {
	if strings.HasPrefix(family, "gemini") {
		// Gemini SentencePiece 通常比 tiktoken 少约 10%
		return 0.90, 0.025
	}
	return 1.00, 0.020
}

// ObserveTokenizerCalibration 用非漏报的真实上游 prompt_tokens 更新该模型族的一维卡尔曼滤波状态。
func ObserveTokenizerCalibration(originModel string, upstreamModel string, localEstimate int, upstreamPrompt int) {
	if localEstimate < 200 || upstreamPrompt < 100 {
		return
	}
	upLower := strings.ToLower(upstreamModel)
	if strings.Contains(upLower, "[官") || strings.Contains(upLower, "[vt") || strings.Contains(upLower, "count-[") {
		return
	}
	meas := float64(upstreamPrompt) / float64(localEstimate)
	// 过滤极端异常值（如图片多模态/漏报）
	if meas < 0.45 || meas > 1.45 {
		return
	}

	family := normalizeModelFamily(originModel)
	now := time.Now().Unix()

	kalmanMu.Lock()
	defer kalmanMu.Unlock()

	st, ok := kalmanStates[family]
	if !ok {
		a0, p0 := defaultKalmanPrior(family)
		st = &kalmanRatioState{alpha: a0, variance: p0}
		kalmanStates[family] = st
	}
	pPred := st.variance + kalmanProcessNoiseQ
	kGain := pPred / (pPred + kalmanMeasNoiseR)
	st.alpha = st.alpha + kGain*(meas-st.alpha)
	st.variance = (1.0 - kGain) * pPred
	if st.variance < 0.001 {
		st.variance = 0.001
	}
	st.samples++
	st.updatedAt = now
}

// CalibrateEstimatedInputTokens 返回经卡尔曼滤波与下置信界（z=1.0）校准后的保守输入 Token 数。
func CalibrateEstimatedInputTokens(originModel string, localEstimate int) int {
	if localEstimate <= 0 {
		return 0
	}
	family := normalizeModelFamily(originModel)
	kalmanMu.RLock()
	st, ok := kalmanStates[family]
	var alpha, variance float64
	if ok {
		alpha = st.alpha
		variance = st.variance
	} else {
		alpha, variance = defaultKalmanPrior(family)
	}
	kalmanMu.RUnlock()

	safeRatio := alpha - 0.85*math.Sqrt(variance)
	if safeRatio < 0.72 {
		safeRatio = 0.72
	} else if safeRatio > 1.05 {
		safeRatio = 1.05
	}
	calibrated := int(float64(localEstimate) * safeRatio)
	if calibrated < 1 {
		calibrated = 1
	}
	return calibrated
}

// ============================================================================
// 第 3 层：对数正态经验贝叶斯收缩 + Pinball Loss 在线分位数回归（q=0.25）
// ============================================================================

type userModelLogOutState struct {
	logMean   float64
	logVar    float64
	samples   int64
	updatedAt int64
}

type pinballModelState struct {
	weights   [6]float64
	samples   int64
	updatedAt int64
}

type logOutKey struct {
	userId int
	family string
}

var (
	outputPredictorMu    sync.RWMutex
	userModelLogOutStats = make(map[logOutKey]*userModelLogOutState)
	globalLogOutStats    = make(map[string]*userModelLogOutState)
	pinballModelStates   = make(map[string]*pinballModelState)
)

const (
	pinballQuantile    = 0.25
	pinballLearningLR  = 0.025
	logOutEMAAlphaMean = 0.25
	logOutEMAAlphaVar  = 0.20
	logOutMaxEntries   = 8192
)

func buildPinballFeatureVector(feat RequestOutputFeatures) [6]float64 {
	inFeat := math.Log1p(float64(maxInt(0, feat.EstimatedInput))) / 12.0
	if inFeat > 1.2 {
		inFeat = 1.2
	}
	maxFeat := 0.5
	if feat.MaxTokens > 0 {
		maxFeat = math.Log1p(float64(feat.MaxTokens)) / 10.0
		if maxFeat > 1.2 {
			maxFeat = 1.2
		}
	}
	tools := 0.0
	if feat.HasTools {
		tools = 1.0
	}
	thinking := 0.0
	if feat.HasThinking {
		thinking = 1.0
	}
	stream := 0.0
	if feat.IsStream {
		stream = 1.0
	}
	return [6]float64{1.0, inFeat, tools, thinking, stream, maxFeat}
}

func defaultPinballWeights() [6]float64 {
	// 先验权重（log 空间）：thinking 显著拉高输出，tools 往往压低输出（短参数调用）
	return [6]float64{5.20, 0.20, -0.35, 0.70, 0.10, 0.25}
}

func dot6(w, x [6]float64) float64 {
	return w[0]*x[0] + w[1]*x[1] + w[2]*x[2] + w[3]*x[3] + w[4]*x[4] + w[5]*x[5]
}

// ObserveOutputTokensSample 用真实 completion_tokens 更新用户/全局对数正态统计及 Pinball 分位数回归权重。
func ObserveOutputTokensSample(userId int, modelName string, actualOut int, feat RequestOutputFeatures) {
	if actualOut <= 0 || modelName == "" {
		return
	}
	family := normalizeModelFamily(modelName)
	logY := math.Log(float64(actualOut))
	now := time.Now().Unix()
	x := buildPinballFeatureVector(feat)

	outputPredictorMu.Lock()
	defer outputPredictorMu.Unlock()

	// 1. 更新全局模型先验
	g, ok := globalLogOutStats[family]
	if !ok {
		globalLogOutStats[family] = &userModelLogOutState{logMean: logY, logVar: 0.64, samples: 1, updatedAt: now}
	} else {
		diff := logY - g.logMean
		g.logMean = (1.0-logOutEMAAlphaMean)*g.logMean + logOutEMAAlphaMean*logY
		g.logVar = (1.0-logOutEMAAlphaVar)*g.logVar + logOutEMAAlphaVar*(diff*diff)
		if g.logVar < 0.12 {
			g.logVar = 0.12
		} else if g.logVar > 1.60 {
			g.logVar = 1.60
		}
		g.samples++
		g.updatedAt = now
	}

	// 2. 更新用户级对数输出分布
	if userId > 0 {
		if len(userModelLogOutStats) >= logOutMaxEntries {
			cutoff := now - 7*86400
			for k, v := range userModelLogOutStats {
				if v.updatedAt < cutoff {
					delete(userModelLogOutStats, k)
				}
			}
		}
		uk := logOutKey{userId: userId, family: family}
		u, ok := userModelLogOutStats[uk]
		if !ok {
			userModelLogOutStats[uk] = &userModelLogOutState{logMean: logY, logVar: 0.64, samples: 1, updatedAt: now}
		} else {
			diff := logY - u.logMean
			u.logMean = (1.0-logOutEMAAlphaMean)*u.logMean + logOutEMAAlphaMean*logY
			u.logVar = (1.0-logOutEMAAlphaVar)*u.logVar + logOutEMAAlphaVar*(diff*diff)
			if u.logVar < 0.12 {
				u.logVar = 0.12
			} else if u.logVar > 1.60 {
				u.logVar = 1.60
			}
			u.samples++
			u.updatedAt = now
		}
	}

	// 3. Pinball Loss 在线梯度更新 (q=0.25)
	pm, ok := pinballModelStates[family]
	if !ok {
		pm = &pinballModelState{weights: defaultPinballWeights()}
		pinballModelStates[family] = pm
	}
	pred := dot6(pm.weights, x)
	gradSign := pinballQuantile - 1.0 // y < pred -> 往下拉
	if logY >= pred {
		gradSign = pinballQuantile // y >= pred -> 往上推
	}
	for i := 0; i < 6; i++ {
		pm.weights[i] += pinballLearningLR * gradSign * x[i]
	}
	// 参数安全边界钳位，防止极端样本污染
	if pm.weights[0] < 2.5 {
		pm.weights[0] = 2.5
	} else if pm.weights[0] > 8.5 {
		pm.weights[0] = 8.5
	}
	pm.samples++
	pm.updatedAt = now
}

// PredictConservativeOutputTokens 综合 LogNormal 经验贝叶斯收缩（P25 分位）与 Pinball 条件分位数回归，
// 返回千人千面、结构感知的保守输出 Token 预测。
func PredictConservativeOutputTokens(userId int, modelName string, feat RequestOutputFeatures) int {
	family := normalizeModelFamily(modelName)
	x := buildPinballFeatureVector(feat)

	// 先获取 7 天 DB 均值作为冷启动锚点
	dbAvg := GetUserOrModelAvgOutputTokens(userId, modelName)
	priorLogMean := math.Log(float64(maxInt(120, dbAvg)))
	priorVar := 0.55

	outputPredictorMu.RLock()
	if g, ok := globalLogOutStats[family]; ok && g.samples >= 5 {
		priorLogMean = 0.5*priorLogMean + 0.5*g.logMean
		priorVar = g.logVar
	}
	var userMean, userVar float64
	var n int64
	if userId > 0 {
		if u, ok := userModelLogOutStats[logOutKey{userId: userId, family: family}]; ok && u.samples > 0 {
			userMean = u.logMean
			userVar = u.logVar
			n = u.samples
		}
	}
	var pinballPred float64
	var pinballSamples int64
	if pm, ok := pinballModelStates[family]; ok {
		pinballPred = dot6(pm.weights, x)
		pinballSamples = pm.samples
	} else {
		pinballPred = dot6(defaultPinballWeights(), x)
	}
	outputPredictorMu.RUnlock()

	// 经验贝叶斯收缩：小样本平滑向先验收缩，大样本充分信任用户自身对数输出特征
	muHat := priorLogMean
	sigmaHat := math.Sqrt(priorVar)
	if n > 0 {
		obsVar := userVar
		if obsVar < 0.16 {
			obsVar = 0.16
		}
		nf := float64(n)
		muHat = (nf*userMean/obsVar + priorLogMean/priorVar) / (nf/obsVar + 1.0/priorVar)
		w := nf / (nf + 5.0)
		sigmaHat = math.Sqrt(w*obsVar + (1.0-w)*priorVar)
	}
	// LogNormal 第 25 百分位（z_0.25 = -0.6745）
	ebLogQ25 := muHat - 0.6745*sigmaHat

	// 融合 Pinball 条件分位数回归（根据 tools/thinking/stream/input 结构动态调节）
	condWeight := 0.25
	if pinballSamples >= 20 {
		condWeight = 0.45
	}
	blendedLog := (1.0-condWeight)*ebLogQ25 + condWeight*pinballPred
	pred := int(math.Exp(blendedLog))

	if feat.MaxTokens > 0 && pred > feat.MaxTokens {
		pred = feat.MaxTokens
	}
	if pred < 80 {
		pred = 80
	} else if pred > 1500 {
		pred = 1500
	}
	return pred
}

// ============================================================================
// 第 4 层：衰减 Beta-Thompson Sampling 渠道可靠性后验估计
// ============================================================================

type betaHealthState struct {
	alpha     float64
	beta      float64
	updatedAt int64
}

type channelModelKey struct {
	channelId int
	family    string
}

var (
	betaHealthMu  sync.RWMutex
	betaHealthMap = make(map[channelModelKey]*betaHealthState)
)

const (
	betaDecayGamma = 0.992
	betaPriorAlpha = 4.0
	betaPriorBeta  = 1.0
)

// ObserveChannelModelOutcome 记录 (channelId, modelName) 单次上游成败，衰减更新 Beta 后验。
func ObserveChannelModelOutcome(channelId int, modelName string, success bool) {
	if channelId <= 0 || modelName == "" {
		return
	}
	family := normalizeModelFamily(modelName)
	key := channelModelKey{channelId: channelId, family: family}
	now := time.Now().Unix()

	betaHealthMu.Lock()
	defer betaHealthMu.Unlock()

	st, ok := betaHealthMap[key]
	if !ok {
		st = &betaHealthState{alpha: betaPriorAlpha, beta: betaPriorBeta}
		betaHealthMap[key] = st
	}
	st.alpha *= betaDecayGamma
	st.beta *= betaDecayGamma
	if st.alpha < 0.5 {
		st.alpha = 0.5
	}
	if st.beta < 0.5 {
		st.beta = 0.5
	}
	if success {
		st.alpha += 1.0
	} else {
		st.beta += 1.0
	}
	st.updatedAt = now
}

// ChannelSuccessProbabilityPosterior 返回带不确定度风险折扣（Mean - 0.5*Std）的渠道成功率后验。
func ChannelSuccessProbabilityPosterior(channelId int, modelName string) float64 {
	if channelId <= 0 {
		return 0.80
	}
	family := normalizeModelFamily(modelName)
	key := channelModelKey{channelId: channelId, family: family}

	betaHealthMu.RLock()
	st, ok := betaHealthMap[key]
	var a, b float64
	if ok {
		a = st.alpha
		b = st.beta
	} else {
		a = betaPriorAlpha
		b = betaPriorBeta
	}
	betaHealthMu.RUnlock()

	sum := a + b
	if sum <= 0 {
		return 0.80
	}
	mean := a / sum
	std := math.Sqrt((a * b) / (sum * sum * (sum + 1.0)))
	prob := mean - 0.50*std
	if prob < 0.05 {
		return 0.05
	}
	if prob > 0.99 {
		return 0.99
	}
	return prob
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func resetAdaptiveEstimatorsForTest() {
	kalmanMu.Lock()
	kalmanStates = make(map[string]*kalmanRatioState)
	kalmanMu.Unlock()

	outputPredictorMu.Lock()
	userModelLogOutStats = make(map[logOutKey]*userModelLogOutState)
	globalLogOutStats = make(map[string]*userModelLogOutState)
	pinballModelStates = make(map[string]*pinballModelState)
	outputPredictorMu.Unlock()

	betaHealthMu.Lock()
	betaHealthMap = make(map[channelModelKey]*betaHealthState)
	betaHealthMu.Unlock()
}
