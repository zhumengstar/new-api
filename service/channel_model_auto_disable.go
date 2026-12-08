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
	channelModelProbeInterval     = 3 * time.Minute
	channelModelFailWindow        = 10 * time.Minute
	channelModelMinFailToDisable  = 5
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
	count       int
	firstFailAt int64
	lastFailAt  int64
}

var (
	channelModelFailMu    sync.Mutex
	channelModelFailStats = make(map[autoDisableModelKey]channelModelFailState)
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

// ShouldTrackFrequentModelError 判断该错误是否应计入频繁报错滑窗统计（包括 403/429/500/502/503/504/520/524 等上游异常）
func ShouldTrackFrequentModelError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	if err.GetErrorType() == types.ErrorTypeNewAPIError && !types.IsChannelError(err) && !isHardModelFailure(err) {
		return false
	}
	return err.StatusCode >= 400 || isHardModelFailure(err)
}

// RecordChannelModelSuccess 记录单模型请求成功，清零其连续失败计数
func RecordChannelModelSuccess(channelId int, modelName string) {
	modelName = strings.TrimSpace(modelName)
	if channelId <= 0 || modelName == "" {
		return
	}
	channelModelFailMu.Lock()
	delete(channelModelFailStats, autoDisableModelKey{channelId: channelId, modelName: modelName})
	channelModelFailMu.Unlock()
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

	now := time.Now().Unix()
	key := autoDisableModelKey{channelId: channelError.ChannelId, modelName: modelName}
	shouldDisable := false
	windowSec := int64(channelModelFailWindow / time.Second)

	channelModelFailMu.Lock()
	state, exists := channelModelFailStats[key]
	if !exists || state.firstFailAt == 0 {
		state = channelModelFailState{
			count:       1,
			firstFailAt: now,
			lastFailAt:  now,
		}
	} else {
		state.count++
		state.lastFailAt = now
	}

	// 必须满足：连续无任何成功已持续 >= 10 分钟，且累计报错 >= 5 次（任意成功都会通过 RecordChannelModelSuccess 清零状态）
	if state.count >= channelModelMinFailToDisable && (now-state.firstFailAt) >= windowSec {
		shouldDisable = true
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

	probeFn := getChannelModelProbeFunc()
	if probeFn == nil {
		// 兜底：若未注册测活回调，按旧逻辑恢复
		n, _ := model.RecoverExpiredChannelModels()
		return n, 0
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
				_ = model.BumpChannelModelProbeTime(item.ChannelId, item.Model, "", time.Now().Unix()+int64(channelModelProbeInterval/time.Second))
				return
			}

			probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			probeErr := probeFn(probeCtx, item.ChannelId, item.Model)
			cancel()

			if probeErr == nil {
				if recErr := model.RecoverChannelModel(item.ChannelId, item.Model); recErr != nil {
					common.SysError(fmt.Sprintf("[ModelAutoEnable] 渠道 #%d 模型 %s 恢复失败: %v", item.ChannelId, item.Model, recErr))
					return
				}
				recovered.Add(1)
				common.SysLog(fmt.Sprintf("[ModelAutoEnable] 渠道 #%d 模型 %s 定期测活通过，已自动恢复启用", item.ChannelId, item.Model))
				return
			}

			stillFail.Add(1)
			nextAt := time.Now().Unix() + int64(channelModelProbeInterval/time.Second)
			_ = model.BumpChannelModelProbeTime(item.ChannelId, item.Model, probeErr.Error(), nextAt)
			common.SysLog(fmt.Sprintf("[ModelAutoProbeFailed] 渠道 #%d 模型 %s 测活未通过，3分钟后再次测活；原因: %s", item.ChannelId, item.Model, probeErr.Error()))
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

// StartChannelModelAutoRecovery 启动模型级自动禁用 3 分钟定期测活恢复协程（每 60 秒巡检到期项）
func StartChannelModelAutoRecovery() {
	channelModelRecoveryOnce.Do(func() {
		go func() {
			seedChannelModelFailuresFromLogs()
			_, _ = ProbeAndRecoverChannelModels(context.Background())

			ticker := time.NewTicker(60 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				_, _ = ProbeAndRecoverChannelModels(context.Background())
			}
		}()
		common.SysLog("channel model auto-recovery probe worker started (probe_interval=3m, tick=60s)")
	})
}
