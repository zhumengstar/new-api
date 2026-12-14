package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
)

const (
	channelModelProbeInterval         = 3 * time.Minute
	channelModelFailWindow            = 10 * time.Minute
	channelModelMinFailToDisable      = 5
	channelModelBurstWindow           = 5 * time.Minute
	channelModelConsecutiveToDisable  = 8
	channelModelMinSamplesForFailRate = 15
	channelModelFailRateThreshold     = 0.65
)

var (
	channelModelRecoveryOnce sync.Once
	channelModelProbeRunning atomic.Bool
	channelModelProbeMu      sync.RWMutex
	channelModelProbeFunc    func(ctx context.Context, channelId int, modelName string) error
)

type autoDisableModelKey struct {
	channelId int
	modelName string
}

type channelModelFailState struct {
	count            int
	consecutiveCount int
	okCount          int
	firstFailAt      int64
	windowStartAt    int64
	lastFailAt       int64
}

var (
	channelModelFailMu    sync.Mutex
	channelModelFailStats = make(map[autoDisableModelKey]channelModelFailState)
	channelModelCanarySet = make(map[autoDisableModelKey]int64) // 半开金丝雀探测态：放行真实用户请求测活
)

// RegisterChannelModelProbeFunc 注册渠道单模型测活回调，供 3 分钟定期测活恢复协程调用
func RegisterChannelModelProbeFunc(fn func(ctx context.Context, channelId int, modelName string) error) {
	channelModelProbeMu.Lock()
	channelModelProbeFunc = fn
	channelModelProbeMu.Unlock()
}

func getChannelModelProbeFunc() func(ctx context.Context, channelId int, modelName string) error {
	channelModelProbeMu.RLock()
	fn := channelModelProbeFunc
	channelModelProbeMu.RUnlock()
	return fn
}

// IsWholeChannelFatalError 判断该错误是否属于整渠道彻底失效（如 Key 无效、账户封禁、明确整账户余额耗尽）。
// 只有整渠道致命错误才禁用整个渠道；其余错误按频繁报错阈值降级为模型级自动禁用，避免误杀同渠道其他正常模型。
func IsWholeChannelFatalError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	if err.StatusCode == 401 || err.StatusCode == 402 {
		return true
	}
	if err.GetErrorCode() == types.ErrorCodeChannelInvalidKey {
		return true
	}
	lower := strings.ToLower(err.Error())
	for _, marker := range []string{
		"invalid api key",
		"invalid_api_key",
		"invalid token",
		"authentication failed",
		"unauthorized",
		"the security token included in the request is invalid",
		"your credit balance is too low",
		"insufficient balance",
		"insufficient user quota",
		"余额不足",
		"额度不足",
		"用户额度不足",
		"this organization has been disabled",
		"organization has been disabled",
		"account has been disabled",
		"account is suspended",
		"api key 所属专属分组不再允许",
		"无权访问",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isHardModelFailure(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	if err.StatusCode == 403 || err.StatusCode == 404 {
		return true
	}
	lower := strings.ToLower(err.Error())
	for _, marker := range []string{
		"insufficient account balance",
		"insufficient balance",
		"no available gemini accounts",
		"no available accounts",
		"missing project_id",
		"quota exceeded",
		"permission denied",
		"model not found",
		"model_not_found",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// isRequestSpecificReason 判断错误原因是否属于单个请求本身的问题（超长上下文、内容拦截、参数错误、用户额度/取消等），
// 而非渠道模型本身不可用。这类错误绝不能触发模型自动禁用或自测。
func isRequestSpecificReason(reason string) bool {
	lower := strings.ToLower(strings.TrimSpace(reason))
	if lower == "" {
		return false
	}
	for _, marker := range []string{
		"exceeds the maximum number of tokens",
		"input token count exceeds",
		"maximum context length",
		"context length exceeded",
		"context_length_exceeded",
		"prompt is too long",
		"request too large",
		"payload too large",
		"too many tokens",
		"content guard",
		"zero_width_obfuscation",
		"content_filter",
		"moderation",
		"safety",
		"invalid request",
		"invalid_request",
		"invalid argument",
		"malformed",
		"context canceled",
		"client disconnected",
		"not enough quota to pre-consume",
		"insufficient user quota",
		"用户额度不足",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isRequestSpecificError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	if err.StatusCode == 400 || err.StatusCode == 413 || err.StatusCode == 422 {
		return true
	}
	return isRequestSpecificReason(err.Error())
}

// isChannelModelPerCall 判断渠道的指定模型是否属于按次计费（per_call），按次模型每次测活都会产生真实成本。
func isChannelModelPerCall(ch *model.Channel, modelName string) bool {
	if ch == nil || strings.TrimSpace(modelName) == "" {
		return false
	}
	groups := strings.Split(ch.Group, ",")
	for _, g := range groups {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if rule := model.ResolveChannelModelCostRule(ch, g, modelName); rule != nil && strings.EqualFold(strings.TrimSpace(rule.Mode), "per_call") {
			return true
		}
	}
	if rule := model.ResolveChannelModelCostRule(ch, "", modelName); rule != nil && strings.EqualFold(strings.TrimSpace(rule.Mode), "per_call") {
		return true
	}
	return false
}

// ShouldTrackFrequentModelError 判断该错误是否应计入频繁报错滑窗统计（排除请求级错误，仅跟踪真正的上游模型异常）
func ShouldTrackFrequentModelError(err *types.NewAPIError) bool {
	if err == nil || isRequestSpecificError(err) {
		return false
	}
	if err.GetErrorType() == types.ErrorTypeNewAPIError && !types.IsChannelError(err) && !isHardModelFailure(err) {
		return false
	}
	return err.StatusCode >= 400 || isHardModelFailure(err)
}

// RecordChannelModelSuccess 记录单模型请求成功：清零连续失败计数、解除金丝雀探测态并累计滑窗成功数
func RecordChannelModelSuccess(channelId int, modelName string) {
	modelName = strings.TrimSpace(modelName)
	if channelId <= 0 || modelName == "" {
		return
	}
	now := time.Now().Unix()
	key := autoDisableModelKey{channelId: channelId, modelName: modelName}
	burstSec := int64(channelModelBurstWindow / time.Second)

	channelModelFailMu.Lock()
	delete(channelModelCanarySet, key)
	state, exists := channelModelFailStats[key]
	if !exists || state.windowStartAt == 0 || (now-state.windowStartAt) > burstSec {
		delete(channelModelFailStats, key)
	} else {
		state.consecutiveCount = 0
		state.firstFailAt = 0
		state.count = 0
		state.okCount++
		channelModelFailStats[key] = state
	}
	channelModelFailMu.Unlock()
	channelModelHungMu.Lock()
	delete(channelModelHungStats, key)
	channelModelHungMu.Unlock()
}

// AutoDisableChannelOrModel 根据错误级别与 10 分钟全报错无成功规则自动禁用整渠道或单模型（不删模型配置，3分钟定期测活恢复）
func AutoDisableChannelOrModel(channelError types.ChannelError, modelName string, err *types.NewAPIError) {
	if err == nil {
		return
	}
	reason := err.ErrorWithStatusCode()
	modelName = strings.TrimSpace(modelName)
	if IsWholeChannelFatalError(err) || modelName == "" {
		if channelError.AutoBan {
			DisableChannel(channelError, reason)
		}
		return
	}
	// 请求级错误（如输入超长 2.26M token、内容风控、参数非法、客户端断开）不计入模型故障，避免误禁用触发付费自测
	if isRequestSpecificError(err) {
		return
	}

	now := time.Now().Unix()
	key := autoDisableModelKey{channelId: channelError.ChannelId, modelName: modelName}
	shouldDisable := false
	disableTag := ""
	windowSec := int64(channelModelFailWindow / time.Second)
	burstSec := int64(channelModelBurstWindow / time.Second)

	channelModelFailMu.Lock()
	// 1. 半开金丝雀探测态：放行后的真实用户请求若再次失败，立即重新红色禁用
	if canaryAt, inCanary := channelModelCanarySet[key]; inCanary {
		delete(channelModelCanarySet, key)
		if now-canaryAt <= int64((15*time.Minute)/time.Second) {
			shouldDisable = true
			disableTag = "金丝雀真实请求测活失败，重新红色禁用"
		}
	}

	state, exists := channelModelFailStats[key]
	if !exists || (state.windowStartAt == 0) || (now-state.windowStartAt) > burstSec {
		// 重置 5 分钟滑窗统计，同时保留原有 10 分钟连续无成功状态
		prevFirstFail := int64(0)
		prevCount := 0
		prevConsec := 0
		if exists {
			prevFirstFail = state.firstFailAt
			prevCount = state.count
			prevConsec = state.consecutiveCount
		}
		state = channelModelFailState{
			count:            prevCount + 1,
			consecutiveCount: prevConsec + 1,
			okCount:          0,
			firstFailAt:      prevFirstFail,
			windowStartAt:    now,
			lastFailAt:       now,
		}
		if state.firstFailAt == 0 {
			state.firstFailAt = now
		}
	} else {
		state.count++
		state.consecutiveCount++
		if state.firstFailAt == 0 {
			state.firstFailAt = now
		}
		state.lastFailAt = now
	}

	if !shouldDisable {
		total := state.consecutiveCount + state.okCount
		failRate := float64(state.consecutiveCount) / float64(max(total, 1))
		switch {
		case state.consecutiveCount >= channelModelConsecutiveToDisable:
			shouldDisable = true
			disableTag = fmt.Sprintf("连续报错 %d 次触发红色禁用", state.consecutiveCount)
		case total >= channelModelMinSamplesForFailRate && failRate >= channelModelFailRateThreshold:
			shouldDisable = true
			disableTag = fmt.Sprintf("5分钟滑窗高失败率 %.0f%% (%d/%d) 触发红色禁用", failRate*100, state.consecutiveCount, total)
		case state.count >= channelModelMinFailToDisable && (now-state.firstFailAt) >= windowSec:
			shouldDisable = true
			disableTag = "连续10分钟以上全报错无成功触发红色禁用"
		}
	}

	if shouldDisable {
		delete(channelModelFailStats, key)
	} else {
		if len(channelModelFailStats) > 8192 {
			for k, v := range channelModelFailStats {
				if now-v.lastFailAt > windowSec*3 {
					delete(channelModelFailStats, k)
				}
			}
		}
		channelModelFailStats[key] = state
	}
	channelModelFailMu.Unlock()

	if !shouldDisable {
		return
	}

	if disableTag != "" {
		reason = disableTag + ": " + reason
	}
	if _, _, _, disableErr := model.AutoDisableChannelModel(channelError.ChannelId, modelName, reason); disableErr != nil {
		common.SysError(fmt.Sprintf("[ModelAutoDisable] channel #%d model %s failed: %v", channelError.ChannelId, modelName, disableErr))
	}
}

// ProbeAndRecoverChannelModels 对到达 3 分钟冷却的自动禁用模型逐一测活，通过则恢复，失败则顺延 3 分钟再测
func ProbeAndRecoverChannelModels(ctx context.Context) (int, int) {
	if !channelModelProbeRunning.CompareAndSwap(false, true) {
		return 0, 0
	}
	defer channelModelProbeRunning.Store(false)

	now := time.Now().Unix()
	due, err := model.GetDueAutoDisabledChannelModels(now)
	if err != nil {
		common.SysError("query due auto-disabled channel models failed: " + err.Error())
		return 0, 0
	}
	if len(due) == 0 {
		return 0, 0
	}

	var (
		recovered atomic.Int32
		stillFail atomic.Int32
		wg        sync.WaitGroup
		sem       = make(chan struct{}, 5)
	)

	for _, rec := range due {
		item := rec
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()

			ch, chErr := model.GetChannelById(item.ChannelId, false)
			if chErr != nil || ch == nil {
				_ = model.DeleteChannelModelAutoDisabledRecord(item.ChannelId, item.Model)
				return
			}
			if ch.Status != common.ChannelStatusEnabled {
				nextAt := time.Now().Unix() + int64((30*time.Minute)/time.Second)
				_ = model.BumpChannelModelProbeFailed(item.ChannelId, item.Model, "", item.StrikeCount, nextAt)
				return
			}

			// 1. 历史原因属于纯请求级错误（如输入超长、内容风控、用户额度不足），免测直接恢复，0 成本
			if isRequestSpecificReason(item.Reason) {
				if recErr := model.RecoverChannelModel(item.ChannelId, item.Model); recErr == nil {
					recovered.Add(1)
					common.SysLog(fmt.Sprintf("[ModelAutoEnable] 渠道 #%d 模型 %s 原因为请求级错误，已免测直接恢复启用", item.ChannelId, item.Model))
				}
				return
			}

			// 2. 最近 10 分钟内已有真实用户成功请求（非模型测试），说明模型健康，免测直接恢复，0 成本
			if model.CountRecentRealChannelModelSuccess(item.ChannelId, item.Model, 10*60) > 0 {
				if recErr := model.RecoverChannelModel(item.ChannelId, item.Model); recErr == nil {
					recovered.Add(1)
					common.SysLog(fmt.Sprintf("[ModelAutoEnable] 渠道 #%d 模型 %s 近期已有真实成功流量，已免测直接恢复启用", item.ChannelId, item.Model))
				}
				return
			}

			// 3. 定时到期后不再发起花钱的假请求自测，而是直接放行真实用户请求做金丝雀测活（0 额外测试费用）：
			//    - 若下一笔真实请求成功 → RecordChannelModelSuccess 彻底恢复正常
			//    - 若下一笔真实请求失败 → AutoDisableChannelOrModel 立即再次红色禁用并指数退避
			if recErr := model.RecoverChannelModel(item.ChannelId, item.Model); recErr != nil {
				common.SysError(fmt.Sprintf("[ModelAutoEnable] 渠道 #%d 模型 %s 金丝雀放行失败: %v", item.ChannelId, item.Model, recErr))
				return
			}
			channelModelFailMu.Lock()
			channelModelCanarySet[autoDisableModelKey{channelId: item.ChannelId, modelName: item.Model}] = time.Now().Unix()
			channelModelFailMu.Unlock()
			recovered.Add(1)
			common.SysLog(fmt.Sprintf("[ModelAutoEnable] 渠道 #%d 模型 %s 冷却到期，已放行真实用户请求做金丝雀测活（0自测费）", item.ChannelId, item.Model))
		}()
	}

	wg.Wait()
	return int(recovered.Load()), int(stillFail.Load())
}

// seedChannelModelFailuresFromLogs 启动时从最近 20 分钟日志回溯全失败模型，避免重启/发布丢失 10 分钟滑窗状态
func seedChannelModelFailuresFromLogs() {
	rows, err := model.QueryRecentChannelModelFailSummaries(20 * 60)
	if err != nil {
		common.SysError("seed channel model failures from logs failed: " + err.Error())
		return
	}
	now := time.Now().Unix()
	windowSec := int64(channelModelFailWindow / time.Second)
	for _, r := range rows {
		if r.ChannelId <= 0 || strings.TrimSpace(r.ModelName) == "" || r.ErrCount == 0 {
			continue
		}
		// 最近 20 分钟内有过成功，且最后一次成功在最后一次报错之后或 10 分钟内有成功，不视为连续不可用
		if r.OkCount > 0 && (now-r.LastOkAt) < windowSec {
			continue
		}
		effectiveFirstErr := r.FirstErrAt
		if r.LastOkAt > 0 && r.LastOkAt > effectiveFirstErr {
			effectiveFirstErr = r.LastOkAt
		}
		if effectiveFirstErr <= 0 {
			continue
		}
		if r.OkCount == 0 && r.ErrCount >= int64(channelModelMinFailToDisable) && (now-effectiveFirstErr) >= windowSec {
			ch, chErr := model.GetChannelById(r.ChannelId, false)
			if chErr == nil && ch != nil && ch.Status == common.ChannelStatusEnabled {
				_, _, _, _ = model.AutoDisableChannelModel(r.ChannelId, r.ModelName, "连续10分钟以上全报错无成功（日志回溯识别）")
			}
			continue
		}
		key := autoDisableModelKey{channelId: r.ChannelId, modelName: r.ModelName}
		channelModelFailMu.Lock()
		if _, exists := channelModelFailStats[key]; !exists {
			channelModelFailStats[key] = channelModelFailState{
				count:       int(r.ErrCount),
				firstFailAt: effectiveFirstErr,
				lastFailAt:  r.LastErrAt,
			}
		}
		channelModelFailMu.Unlock()
	}
}

// RecordChannelModelHungTimeout 记录单模型长期挂起/空输出超时（completion_tokens=0 且耗时>=60s）：
// 仅当 15 分钟内连续 >= 3 次出现空输出超时 (>=60s) 时才触发模型级爆红禁用并交由定时金丝雀复活，避免偶发性误杀。
var (
	channelModelHungMu    sync.Mutex
	channelModelHungStats = make(map[autoDisableModelKey][]int64)
)

const (
	channelModelHungMinSec     = 60
	channelModelHungWindowSec  = 15 * 60
	channelModelHungConsecNeed = 3
)

func RecordChannelModelHungTimeout(channelId int, modelName string, useTimeSeconds int) {
	if channelId <= 0 || strings.TrimSpace(modelName) == "" || useTimeSeconds < channelModelHungMinSec {
		return
	}
	now := time.Now().Unix()
	key := autoDisableModelKey{channelId: channelId, modelName: modelName}
	shouldDisable := false
	reason := ""

	channelModelHungMu.Lock()
	prev := channelModelHungStats[key]
	kept := prev[:0]
	for _, ts := range prev {
		if now-ts <= channelModelHungWindowSec {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	if len(kept) >= channelModelHungConsecNeed {
		shouldDisable = true
		reason = fmt.Sprintf("15分钟内连续 %d 次空输出超时(>=%ds)触发红色禁用: 最新耗时 %ds", len(kept), channelModelHungMinSec, useTimeSeconds)
		delete(channelModelHungStats, key)
	} else {
		channelModelHungStats[key] = kept
	}
	channelModelHungMu.Unlock()

	if !shouldDisable {
		return
	}
	if _, _, _, err := model.AutoDisableChannelModel(channelId, modelName, reason); err != nil {
		common.SysError(fmt.Sprintf("[ModelAutoDisable] hung timeout channel #%d model %s failed: %v", channelId, modelName, err))
	}
}

// StartChannelModelAutoRecovery 启动模型级自动禁用 3 分钟定期测活恢复协程（每 60 秒巡检到期项）
func StartChannelModelAutoRecovery() {
	channelModelRecoveryOnce.Do(func() {
		go func() {
			seedChannelModelFailuresFromLogs()
			if model.IsScheduledTaskEnabled("channel_model_auto_disable") {
				t0 := time.Now()
				p, rec := ProbeAndRecoverChannelModels(context.Background())
				if p > 0 || rec > 0 {
					model.RecordScheduledTaskRun("channel_model_auto_disable", "ok", fmt.Sprintf("模型探针探测 %d 项，恢复 %d 项", p, rec), fmt.Sprintf(`{"probed":%d,"recovered":%d}`, p, rec), fmt.Sprintf(`{"probed":%d,"recovered":%d}`, p, rec), 0, time.Since(t0).Milliseconds())
				}
			}

			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if !model.IsScheduledTaskEnabled("channel_model_auto_disable") {
					continue
				}
				t0 := time.Now()
				p, rec := ProbeAndRecoverChannelModels(context.Background())
				if p > 0 || rec > 0 {
					model.RecordScheduledTaskRun("channel_model_auto_disable", "ok", fmt.Sprintf("模型探针探测 %d 项，恢复 %d 项", p, rec), fmt.Sprintf(`{"probed":%d,"recovered":%d}`, p, rec), fmt.Sprintf(`{"probed":%d,"recovered":%d}`, p, rec), 0, time.Since(t0).Milliseconds())
				}
			}
		}()
		common.SysLog("channel model auto-recovery canary worker started (canary_real_traffic, interval=1m, tick=30s)")
	})
}
