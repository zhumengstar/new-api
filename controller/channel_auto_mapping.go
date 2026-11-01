package controller

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

type cachedUpstreamModelsEntry struct {
	models    []string
	expiresAt int64
}

var (
	upstreamModelsCacheMu sync.RWMutex
	upstreamModelsCache   = make(map[int]cachedUpstreamModelsEntry)
)

const upstreamModelsCacheTTLSeconds = 600

func isUpstreamModelNotFoundError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if err.StatusCode == http.StatusNotFound {
		return true
	}
	for _, marker := range []string{
		"not supported by any configured account",
		"404_not_found",
		"requested entity was not found",
		"the requested resource was not found",
		"was not found or your project",
		"model_not_found",
		"does not exist",
		"is not available",
		"model not found",
		"invalid model",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func getCachedChannelUpstreamModels(channelID int) []string {
	if channelID <= 0 {
		return nil
	}
	now := time.Now().Unix()
	upstreamModelsCacheMu.RLock()
	if entry, ok := upstreamModelsCache[channelID]; ok && entry.expiresAt > now {
		upstreamModelsCacheMu.RUnlock()
		return entry.models
	}
	upstreamModelsCacheMu.RUnlock()

	fullCh, err := model.CacheGetChannel(channelID)
	if err != nil || fullCh == nil || strings.TrimSpace(fullCh.Key) == "" {
		fullCh, err = model.GetChannelById(channelID, true)
		if err != nil || fullCh == nil {
			return nil
		}
	}

	models, fetchErr := fetchChannelUpstreamModelIDs(fullCh)
	if fetchErr != nil || len(models) == 0 {
		// 失败时短缓存 60s，避免频繁请求不支持 /v1/models 的上游
		upstreamModelsCacheMu.Lock()
		upstreamModelsCache[channelID] = cachedUpstreamModelsEntry{
			models:    nil,
			expiresAt: now + 60,
		}
		upstreamModelsCacheMu.Unlock()
		return nil
	}

	upstreamModelsCacheMu.Lock()
	upstreamModelsCache[channelID] = cachedUpstreamModelsEntry{
		models:    models,
		expiresAt: now + upstreamModelsCacheTTLSeconds,
	}
	upstreamModelsCacheMu.Unlock()
	return models
}

// prepareAutoModelMappingForRetry 当渠道因未配置模型映射触发 404/不支持报错时，
// 自动拉取或匹配该渠道真实支持的模型名，并注入上下文以供原地重试。
func prepareAutoModelMappingForRetry(c *gin.Context, channelID int, originModel string, attemptedModel string) (targetModel string, verified bool, ok bool) {
	if channelID <= 0 || originModel == "" {
		return "", false, false
	}
	retryKey := fmt.Sprintf("auto_model_map_retried_%d", channelID)
	if c.GetBool(retryKey) {
		return "", false, false
	}
	c.Set(retryKey, true)

	upstreamModels := getCachedChannelUpstreamModels(channelID)
	targetModel, verified = model.MatchBestUpstreamModel(originModel, attemptedModel, upstreamModels)
	if targetModel == "" || strings.EqualFold(targetModel, attemptedModel) {
		return "", false, false
	}

	// 将临时映射注入当前请求上下文
	existingRaw := c.GetString("model_mapping")
	modelMap := make(map[string]string)
	if existingRaw != "" && existingRaw != "{}" {
		_ = common.Unmarshal([]byte(existingRaw), &modelMap)
	}
	modelMap[originModel] = targetModel
	if encoded, err := common.Marshal(modelMap); err == nil {
		common.SetContextKey(c, constant.ContextKeyChannelModelMapping, string(encoded))
	}

	// 若已从上游 /v1/models 列表中验证存在，立即持久化到渠道配置
	if verified {
		model.SaveAutoDiscoveredModelMapping(channelID, originModel, targetModel)
	}

	logger.LogInfo(c, fmt.Sprintf("渠道 #%d 未配置模型映射或模型 %s 报 404，已自动识别映射为 %s (verified=%v)，正在原地重试...", channelID, attemptedModel, targetModel, verified))
	return targetModel, verified, true
}

func finalizeAutoModelMappingAfterRetry(c *gin.Context, channelID int, originModel string, targetModel string, verified bool, retryErr *types.NewAPIError) {
	if verified || channelID <= 0 || originModel == "" || targetModel == "" {
		return
	}
	// 若未通过 /v1/models 预先验证，但原地重试未再报 404 模型不存在错误，说明自动映射命中有效，持久化保存
	if !isUpstreamModelNotFoundError(retryErr) {
		model.SaveAutoDiscoveredModelMapping(channelID, originModel, targetModel)
	}
	_ = helper.ModelMappedHelper
}
