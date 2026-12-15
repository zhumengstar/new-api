package model

import (
	"math"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	userModelCacheTTL      = 5 * time.Minute
	userModelCacheMaxItems = 4096
	userModelCacheEMAAlpha = 0.6 // 新样本权重 0.6，快速响应缓存命中变化
	userModelCacheVarAlpha = 0.35
	cacheDiscountFactor    = 0.95
)

type userModelCacheKey struct {
	userId    int
	modelName string
}

type userModelCacheState struct {
	ratio     float64
	variance  float64
	updatedAt int64
}

var (
	userModelCacheMu    sync.RWMutex
	userModelCacheStats = make(map[userModelCacheKey]userModelCacheState)
)

// RecordUserModelCacheSample 记录某用户在某模型上的单次缓存命中比例（EMA 平滑，5 分钟有效期）。
// 若模型属于无缓存计费模型，则不记录，避免影响碳/氖/氩等无缓存模型路由。
func RecordUserModelCacheSample(userId int, modelName string, promptTokens int, cacheTokens int64) {
	if userId <= 0 || promptTokens <= 0 || modelName == "" {
		return
	}
	if common.IsNoCacheBillingModel(modelName) {
		return
	}
	sample := float64(cacheTokens) / float64(promptTokens)
	if sample < 0 {
		sample = 0
	} else if sample > 0.95 {
		sample = 0.95
	}

	now := time.Now().Unix()
	ttlSec := int64(userModelCacheTTL / time.Second)
	key := userModelCacheKey{
		userId:    userId,
		modelName: strings.ToLower(strings.TrimSpace(modelName)),
	}

	userModelCacheMu.Lock()
	if prev, ok := userModelCacheStats[key]; ok && now-prev.updatedAt <= ttlSec {
		diff := sample - prev.ratio
		nextRatio := prev.ratio*(1.0-userModelCacheEMAAlpha) + sample*userModelCacheEMAAlpha
		nextVar := prev.variance*(1.0-userModelCacheVarAlpha) + userModelCacheVarAlpha*(diff*diff)
		if nextVar > 0.25 {
			nextVar = 0.25
		}
		userModelCacheStats[key] = userModelCacheState{
			ratio:     nextRatio,
			variance:  nextVar,
			updatedAt: now,
		}
	} else {
		if len(userModelCacheStats) >= userModelCacheMaxItems {
			for k, v := range userModelCacheStats {
				if now-v.updatedAt > ttlSec {
					delete(userModelCacheStats, k)
				}
			}
		}
		userModelCacheStats[key] = userModelCacheState{
			ratio:     sample,
			variance:  0.02,
			updatedAt: now,
		}
	}
	userModelCacheMu.Unlock()
}

// GetUserModelRecentCacheRatio 返回某用户在近 5 分钟内该模型的平滑缓存命中率 [0, 0.95]。
func GetUserModelRecentCacheRatio(userId int, modelName string) float64 {
	if userId <= 0 || modelName == "" || common.IsNoCacheBillingModel(modelName) {
		return 0
	}
	key := userModelCacheKey{
		userId:    userId,
		modelName: strings.ToLower(strings.TrimSpace(modelName)),
	}
	now := time.Now().Unix()
	ttlSec := int64(userModelCacheTTL / time.Second)

	userModelCacheMu.RLock()
	st, ok := userModelCacheStats[key]
	userModelCacheMu.RUnlock()
	if !ok || now-st.updatedAt > ttlSec || st.ratio <= 0 {
		return 0
	}
	return st.ratio
}

// GetUserModelConservativeCacheRatio 返回带波动率惩罚的上置信界缓存命中率（mean + 0.85*std），
// 防止用户缓存率突然飙升导致按次渠道穿仓。
func GetUserModelConservativeCacheRatio(userId int, modelName string) float64 {
	if userId <= 0 || modelName == "" || common.IsNoCacheBillingModel(modelName) {
		return 0
	}
	key := userModelCacheKey{
		userId:    userId,
		modelName: strings.ToLower(strings.TrimSpace(modelName)),
	}
	now := time.Now().Unix()
	ttlSec := int64(userModelCacheTTL / time.Second)

	userModelCacheMu.RLock()
	st, ok := userModelCacheStats[key]
	userModelCacheMu.RUnlock()
	if !ok || now-st.updatedAt > ttlSec || st.ratio <= 0 {
		return 0
	}
	upper := st.ratio + 0.85*math.Sqrt(math.Max(0, st.variance))
	if upper > 0.98 {
		upper = 0.98
	}
	return upper
}

// EffectiveInputTokensForCacheAwareRouting 按用户近期缓存命中率折算按量计费的“有效输入 token”，
// 使路由层在不移除缓存的前提下自动避免把高缓存请求送入按次渠道导致倒挂。
func EffectiveInputTokensForCacheAwareRouting(userId int, modelName string, estimatedInputTokens int) int {
	if estimatedInputTokens <= 0 {
		return estimatedInputTokens
	}
	cacheRatio := GetUserModelRecentCacheRatio(userId, modelName)
	if cacheRatio <= 0.05 {
		return estimatedInputTokens
	}
	eff := int(float64(estimatedInputTokens) * (1.0 - cacheDiscountFactor*cacheRatio))
	if eff < 1 {
		eff = 1
	}
	return eff
}

// EffectiveInputTokensForConservativeCacheRouting 按带波动率上界的缓存命中率折算最保守的有效输入 token。
func EffectiveInputTokensForConservativeCacheRouting(userId int, modelName string, estimatedInputTokens int) int {
	if estimatedInputTokens <= 0 {
		return estimatedInputTokens
	}
	cacheRatio := GetUserModelConservativeCacheRatio(userId, modelName)
	if cacheRatio <= 0.05 {
		return estimatedInputTokens
	}
	eff := int(float64(estimatedInputTokens) * (1.0 - cacheDiscountFactor*cacheRatio))
	if eff < 1 {
		eff = 1
	}
	return eff
}

func resetUserModelCacheStatsForTest() {
	userModelCacheMu.Lock()
	userModelCacheStats = make(map[userModelCacheKey]userModelCacheState)
	userModelCacheMu.Unlock()
}
