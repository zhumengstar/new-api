package controller

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/model"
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

// prepareAutoModelMappingForRetry 已彻底移除代码级自动模型映射与原地重写逻辑，始终请求原生模型。
func prepareAutoModelMappingForRetry(c *gin.Context, channelID int, originModel string, attemptedModel string) (targetModel string, verified bool, ok bool) {
	return "", false, false
}

func finalizeAutoModelMappingAfterRetry(c *gin.Context, channelID int, originModel string, targetModel string, verified bool, retryErr *types.NewAPIError) {
}
