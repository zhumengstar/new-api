package service

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
)

var channelModelRecoveryOnce sync.Once

// IsWholeChannelFatalError 判断该错误是否属于整渠道彻底失效（如 Key 无效、账户封禁、明确整账户余额耗尽）。
// 只有整渠道致命错误才禁用整个渠道；其余错误（如单模型 RESOURCE_EXHAUSTED、missing project_id、单模型限流/无权限）
// 降级为模型级自动禁用，避免误杀同渠道其他正常模型。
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

// AutoDisableChannelOrModel 根据错误级别自动决定整渠道禁用还是模型级自动禁用（带冷却自动恢复）
func AutoDisableChannelOrModel(channelError types.ChannelError, modelName string, err *types.NewAPIError) {
	if err == nil {
		return
	}
	reason := err.ErrorWithStatusCode()
	modelName = strings.TrimSpace(modelName)
	if IsWholeChannelFatalError(err) || modelName == "" {
		DisableChannel(channelError, reason)
		return
	}
	if _, _, _, disableErr := model.AutoDisableChannelModel(channelError.ChannelId, modelName, reason); disableErr != nil {
		common.SysError(fmt.Sprintf("[ModelAutoDisable] channel #%d model %s failed: %v", channelError.ChannelId, modelName, disableErr))
	}
}

// StartChannelModelAutoRecovery 启动模型级自动禁用冷却恢复协程（每 60 秒巡检一次）
func StartChannelModelAutoRecovery() {
	channelModelRecoveryOnce.Do(func() {
		go func() {
			// 启动后先检查一次，避免重启前已到期的模型长期滞留禁用
			if n, err := model.RecoverExpiredChannelModels(); err != nil {
				common.SysError("recover expired channel models on startup failed: " + err.Error())
			} else if n > 0 {
				common.SysLog(fmt.Sprintf("[ModelAutoEnable] 启动时已自动恢复 %d 个冷却到期模型", n))
			}

			ticker := time.NewTicker(60 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if _, err := model.RecoverExpiredChannelModels(); err != nil {
					common.SysError("recover expired channel models failed: " + err.Error())
				}
			}
		}()
		common.SysLog("channel model auto-recovery worker started (interval=60s)")
	})
}
