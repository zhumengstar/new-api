package model

import (
	"math"
	"strings"
	"sync"
	"time"
)

// EstimateTieredUserRevenueUSDHook 由上层（relay/helper）在 init() 中注入，
// 使路由层也能在不产生循环依赖的前提下直接调用 tiered_expr 精确计算用户营收。
var EstimateTieredUserRevenueUSDHook func(modelName string, rawIn int, cacheRatio float64, outTokens int, groupRatio float64) (float64, bool)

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
	// 动态分位数 z_p（由二阶元控制器按近期亏损率与拦截率自适应微调，默认 P25: -0.6745）
	quantileZ, _, _ := GetDynamicPolicyParams(modelName)
	ebLogQ := muHat + quantileZ*sigmaHat

	// 融合 Pinball 条件分位数回归（根据 tools/thinking/stream/input 结构动态调节）
	condWeight := 0.25
	if pinballSamples >= 20 {
		condWeight = 0.45
	}
	blendedLog := (1.0-condWeight)*ebLogQ + condWeight*pinballPred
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
	alpha            float64
	beta             float64
	consecutiveFails int
	updatedAt        int64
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
	betaDecayNormalGamma = 0.992
	betaDecayBurstGamma  = 0.880 // 连续报错 >=2 次时加速遗忘旧成功历史，秒级让出流量
	betaPriorAlpha       = 4.0
	betaPriorBeta        = 1.0
)

// ObserveChannelModelOutcome 记录 (channelId, modelName) 单次上游成败，采用自适应遗忘因子更新 Beta 后验。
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
	if success {
		st.consecutiveFails = 0
	} else {
		st.consecutiveFails++
	}
	gamma := betaDecayNormalGamma
	if st.consecutiveFails >= 2 {
		gamma = betaDecayBurstGamma
	}
	st.alpha *= gamma
	st.beta *= gamma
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

	chModelLatencyMu.Lock()
	chModelLatencyMap = make(map[channelModelKey]*channelModelLatencyState)
	chModelLatencyMu.Unlock()

	policyMetaMu.Lock()
	policyMetaMap = make(map[string]*policyMetaState)
	policyMetaMu.Unlock()
}

// ============================================================================
// 第 6 层：二阶自适应利润最大化元控制器（动态微调分位点 z、安全垫、CVaR 权重）
// ============================================================================

type policyMetaState struct {
	ewmaLossRate  float64 // EWMA 亏损请求比例
	ewmaBlockRate float64 // EWMA 防亏拦截比例
	samples       int64
	updatedAt     int64
}

var (
	policyMetaMu  sync.RWMutex
	policyMetaMap = make(map[string]*policyMetaState)
)

// ObserveSettledProfitOutcome 根据每笔真实结算的营收与成本，动态反馈调节该模型族的风险因子。
func ObserveSettledProfitOutcome(modelName string, revUSD float64, costUSD float64) {
	if modelName == "" || costUSD <= 0 {
		return
	}
	family := normalizeModelFamily(modelName)
	lossIndicator := 0.0
	if revUSD < costUSD {
		lossIndicator = 1.0
	}
	now := time.Now().Unix()

	policyMetaMu.Lock()
	defer policyMetaMu.Unlock()

	st, ok := policyMetaMap[family]
	if !ok {
		st = &policyMetaState{}
		policyMetaMap[family] = st
	}
	const alphaLoss = 0.06
	st.ewmaLossRate = (1.0-alphaLoss)*st.ewmaLossRate + alphaLoss*lossIndicator
	st.ewmaBlockRate = (1.0 - 0.03) * st.ewmaBlockRate
	st.samples++
	st.updatedAt = now
}

// ObserveCostGuardBlock 记录一次防亏拦截事件，用于评估门禁是否过紧。
func ObserveCostGuardBlock(modelName string) {
	if modelName == "" {
		return
	}
	family := normalizeModelFamily(modelName)
	now := time.Now().Unix()

	policyMetaMu.Lock()
	defer policyMetaMu.Unlock()

	st, ok := policyMetaMap[family]
	if !ok {
		st = &policyMetaState{}
		policyMetaMap[family] = st
	}
	st.ewmaBlockRate = (1.0-0.05)*st.ewmaBlockRate + 0.05*1.0
	st.updatedAt = now
}

// GetDynamicPolicyParams 返回该模型族当前自适应调整后的 (quantileZ, safetyMargin, cvarWeight)：
// - 近期出现亏损时自动收紧分位数（向 P10）、抬高安全垫与 CVaR 尾部惩罚；
// - 零亏损且拦截率较高时适度放宽分位（最高 P33）与安全垫，释放更多利润订单。
func GetDynamicPolicyParams(modelName string) (quantileZ float64, safetyMargin float64, cvarWeight float64) {
	family := normalizeModelFamily(modelName)

	policyMetaMu.RLock()
	st, ok := policyMetaMap[family]
	var lossRate, blockRate float64
	if ok {
		lossRate = st.ewmaLossRate
		blockRate = st.ewmaBlockRate
	}
	policyMetaMu.RUnlock()

	// 1. 输出分位点 z_p：默认 -0.6745 (P25)，亏损时收紧至 -1.2816 (P10)，零亏损高拦截时放宽至 -0.45 (P33)
	quantileZ = -0.6745 - 12.0*lossRate + 0.35*math.Max(0, blockRate-0.10)*(1.0-math.Min(1.0, lossRate*50.0))
	if quantileZ < -1.2816 {
		quantileZ = -1.2816
	} else if quantileZ > -0.45 {
		quantileZ = -0.45
	}

	// 2. 正毛利安全垫：默认 1.03，亏损时最高升至 1.12，零亏损高拦截时最低放宽至 1.015
	safetyMargin = 1.03 + 2.5*lossRate - 0.02*math.Max(0, blockRate-0.15)*(1.0-math.Min(1.0, lossRate*50.0))
	if safetyMargin < 1.015 {
		safetyMargin = 1.015
	} else if safetyMargin > 1.12 {
		safetyMargin = 1.12
	}

	// 3. CVaR 尾部风险权重：默认 0.35，亏损时最高升至 0.85
	cvarWeight = 0.35 + 10.0*lossRate
	if cvarWeight < 0.25 {
		cvarWeight = 0.25
	} else if cvarWeight > 0.85 {
		cvarWeight = 0.85
	}
	return quantileZ, safetyMargin, cvarWeight
}

// ============================================================================
// 第 5 层：(渠道, 模型) 粒度延迟分布 + 启动 DB 2 小时冷启动预热
// ============================================================================

type channelModelLatencyState struct {
	emaMs        float64
	samples      int64
	slowTimeouts int
	updatedAt    int64
}

var (
	chModelLatencyMu  sync.RWMutex
	chModelLatencyMap = make(map[channelModelKey]*channelModelLatencyState)
)

// ObserveChannelModelLatency 记录 (channelId, modelName) 粒度的实际耗时与慢超时事件。
func ObserveChannelModelLatency(channelId int, modelName string, durationMs int64, isSlowTimeout bool) {
	if channelId <= 0 || modelName == "" || durationMs <= 0 {
		return
	}
	family := normalizeModelFamily(modelName)
	key := channelModelKey{channelId: channelId, family: family}
	now := time.Now().Unix()

	chModelLatencyMu.Lock()
	defer chModelLatencyMu.Unlock()

	st, ok := chModelLatencyMap[key]
	if !ok {
		st = &channelModelLatencyState{emaMs: float64(durationMs)}
		chModelLatencyMap[key] = st
	} else {
		st.emaMs = st.emaMs*0.80 + float64(durationMs)*0.20
	}
	st.samples++
	if isSlowTimeout {
		st.slowTimeouts++
	} else if st.slowTimeouts > 0 && durationMs < 25000 {
		st.slowTimeouts--
	}
	st.updatedAt = now
}

// GetChannelModelLatencyPenaltyUSD 返回 (channelId, modelName) 粒度的延迟机会成本（USD）：
// 基准 12s 以内 0 惩罚；超过 12s 每慢 10s 惩罚 $0.0015（上限 $0.015），样本不足时回退渠道级延迟。
func GetChannelModelLatencyPenaltyUSD(channelId int, modelName string) float64 {
	if channelId <= 0 {
		return 0
	}
	family := normalizeModelFamily(modelName)
	key := channelModelKey{channelId: channelId, family: family}

	chModelLatencyMu.RLock()
	st, ok := chModelLatencyMap[key]
	var emaMs float64
	var samples int64
	var timeouts int
	if ok {
		emaMs = st.emaMs
		samples = st.samples
		timeouts = st.slowTimeouts
	}
	chModelLatencyMu.RUnlock()

	if !ok || samples < 3 {
		return GetChannelLatencyPenaltyUSD(channelId)
	}
	penalty := 0.0
	if emaMs > 12000 {
		penalty = ((emaMs - 12000.0) / 10000.0) * 0.0015
		if penalty > 0.015 {
			penalty = 0.015
		}
	}
	if timeouts > 0 {
		penalty += float64(timeouts) * 0.0025
		if penalty > 0.025 {
			penalty = 0.025
		}
	}
	return penalty
}

var warmupEstimatorsOnce sync.Once

// WarmupAdaptiveEstimatorsFromDB 启动时异步从近 2 小时生产日志预热数学预估器，消除蓝绿发布后的冷启动盲区。
func WarmupAdaptiveEstimatorsFromDB() {
	if LOG_DB == nil {
		return
	}
	warmupEstimatorsOnce.Do(func() {
		go func() {
			cutoff := time.Now().Unix() - 2*3600

			// 1. 预热 (user, model) 与全局模型对数正态输出先验
			type outRow struct {
				UserId    int     `gorm:"column:user_id"`
				ModelName string  `gorm:"column:model_name"`
				Cnt       int64   `gorm:"column:cnt"`
				LogMean   float64 `gorm:"column:log_mean"`
			}
			var outRows []outRow
			_ = LOG_DB.Table("logs").
				Select("user_id, model_name, COUNT(*) AS cnt, AVG(LN(GREATEST(completion_tokens, 1))) AS log_mean").
				Where("type = ? AND completion_tokens > 0 AND created_at >= ?", LogTypeConsume, cutoff).
				Group("user_id, model_name").
				Having("COUNT(*) >= 3").
				Scan(&outRows).Error
			if len(outRows) > 0 {
				now := time.Now().Unix()
				outputPredictorMu.Lock()
				for _, r := range outRows {
					fam := normalizeModelFamily(r.ModelName)
					uk := logOutKey{userId: r.UserId, family: fam}
					if _, exists := userModelLogOutStats[uk]; !exists {
						userModelLogOutStats[uk] = &userModelLogOutState{
							logMean: r.LogMean, logVar: 0.55, samples: r.Cnt, updatedAt: now,
						}
					}
					if _, exists := globalLogOutStats[fam]; !exists {
						globalLogOutStats[fam] = &userModelLogOutState{
							logMean: r.LogMean, logVar: 0.55, samples: r.Cnt, updatedAt: now,
						}
					}
				}
				outputPredictorMu.Unlock()
			}

			// 2. 预热 (channel, model) Beta 成功率后验与延迟均值
			type chRow struct {
				ChannelId int     `gorm:"column:channel_id"`
				ModelName string  `gorm:"column:model_name"`
				OkCnt     int64   `gorm:"column:ok_cnt"`
				ErrCnt    int64   `gorm:"column:err_cnt"`
				AvgSec    float64 `gorm:"column:avg_sec"`
			}
			var chRows []chRow
			_ = LOG_DB.Table("logs").
				Select("channel_id, model_name, "+
					"SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS ok_cnt, "+
					"SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS err_cnt, "+
					"COALESCE(AVG(CASE WHEN type = ? AND use_time > 0 THEN use_time ELSE NULL END), 0) AS avg_sec",
					LogTypeConsume, LogTypeError, LogTypeConsume).
				Where("channel_id > 0 AND model_name != '' AND type IN (?) AND created_at >= ?", []int{LogTypeConsume, LogTypeError}, cutoff).
				Group("channel_id, model_name").
				Scan(&chRows).Error
			if len(chRows) > 0 {
				now := time.Now().Unix()
				betaHealthMu.Lock()
				chModelLatencyMu.Lock()
				for _, r := range chRows {
					fam := normalizeModelFamily(r.ModelName)
					key := channelModelKey{channelId: r.ChannelId, family: fam}
					tot := float64(r.OkCnt + r.ErrCnt)
					scale := 1.0
					if tot > 40.0 {
						scale = 40.0 / tot
					}
					a := betaPriorAlpha + float64(r.OkCnt)*scale
					b := betaPriorBeta + float64(r.ErrCnt)*scale
					if _, exists := betaHealthMap[key]; !exists {
						betaHealthMap[key] = &betaHealthState{alpha: a, beta: b, updatedAt: now}
					}
					if r.OkCnt > 0 && r.AvgSec > 0 {
						if _, exists := chModelLatencyMap[key]; !exists {
							chModelLatencyMap[key] = &channelModelLatencyState{
								emaMs: r.AvgSec * 1000.0, samples: r.OkCnt, updatedAt: now,
							}
						}
					}
				}
				chModelLatencyMu.Unlock()
				betaHealthMu.Unlock()
			}
		}()
	})
}
