package model

import (
	"context"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

var (
	rankedGroupsCache    []string
	rankedGroupsQuotaMap map[string]int64
	rankedGroupsCacheMu  sync.RWMutex
	rankedGroupsCacheExp time.Time
	rankedGroupsUpdating int32

	rankedModelsCache    []string
	rankedModelsCacheMu  sync.RWMutex
	rankedModelsCacheExp time.Time
	rankedModelsUpdating int32

	realtimeGroupRatesCache    map[string]GroupRealtimeRate
	realtimeGroupRatesMu       sync.RWMutex
	realtimeGroupRatesCacheExp time.Time
	realtimeGroupRatesUpdating int32
)

const rankingUpdateInterval = 3 * time.Minute
const realtimeGroupRatesTTL = 3 * time.Second

type GroupRealtimeRate struct {
	RPM int64 `json:"rpm"`
	MPM int64 `json:"mpm"`
}

type groupRealtimeRateRow struct {
	Group string `gorm:"column:group"`
	RPM   int64  `gorm:"column:rpm"`
	MPM   int64  `gorm:"column:mpm"`
}

type groupQuotaRow struct {
	Group string `gorm:"column:group"`
	Quota int64  `gorm:"column:total_quota"`
}

type modelCountRow struct {
	Model string `gorm:"column:model_name"`
	Count int64  `gorm:"column:request_count"`
}

// SortGroupsSliceByQuotaAndRatio 优先按当天消费额降序，其次按分组倍率降序，最后按名称升序
func SortGroupsSliceByQuotaAndRatio(groups []string, quotaMap map[string]int64, ratioMap map[string]float64) {
	sort.Slice(groups, func(i, j int) bool {
		gI, gJ := groups[i], groups[j]
		var qI, qJ int64
		if quotaMap != nil {
			qI = quotaMap[gI]
			qJ = quotaMap[gJ]
		}
		if qI != qJ {
			return qI > qJ
		}
		if ratioMap != nil {
			rI, hasI := ratioMap[gI]
			rJ, hasJ := ratioMap[gJ]
			if hasI && hasJ && rI != rJ {
				return rI > rJ
			}
			if hasI != hasJ {
				return hasI
			}
		}
		return gI < gJ
	})
}

func addGroupQuotaToMap(target map[string]int64, rawGroup string, quota int64) {
	if quota <= 0 {
		return
	}
	trimmed := strings.TrimSpace(rawGroup)
	if trimmed == "" {
		return
	}
	if strings.Contains(trimmed, ",") {
		for _, part := range strings.Split(trimmed, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				target[part] += quota
			}
		}
		return
	}
	target[trimmed] += quota
}

// queryTodayGroupQuotasFromQuotaData 从小时级预聚合表 quota_data 及内存未落盘缓存 CacheQuotaData 中毫秒级（~3ms）读取今日各分组消耗
func queryTodayGroupQuotasFromQuotaData(todayStart int64) map[string]int64 {
	res := make(map[string]int64, 32)
	if DB != nil {
		var qRows []groupQuotaRow
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := DB.WithContext(ctx).Table("quota_data").
			Select("use_group AS \"group\", COALESCE(SUM(quota), 0) AS total_quota").
			Where("created_at >= ? AND use_group != ''", todayStart).
			Group("use_group").
			Having("SUM(quota) > 0").
			Scan(&qRows).Error
		cancel()
		if err == nil {
			for _, row := range qRows {
				addGroupQuotaToMap(res, row.Group, row.Quota)
			}
		}
	}
	CacheQuotaDataLock.Lock()
	for _, qd := range CacheQuotaData {
		if qd != nil && qd.CreatedAt >= todayStart && qd.Quota > 0 {
			addGroupQuotaToMap(res, qd.UseGroup, int64(qd.Quota))
		}
	}
	CacheQuotaDataLock.Unlock()
	return res
}

func calculateRankedGroups() ([]string, map[string]int64, error) {
	todayStart := shanghaiTodayStartUnix()
	configuredGroups := ratio_setting.GetGroupRatioCopy()

	// 1. 先从 quota_data + 内存缓存毫秒级（~3ms）获取今日分组消耗保底基准，确保即使高并发大表下也绝不会出现全 0
	groupQuotaMap := queryTodayGroupQuotasFromQuotaData(todayStart)

	var quotaDB *gorm.DB = LOG_DB
	if quotaDB == nil {
		quotaDB = DB
	}
	if quotaDB == nil && len(groupQuotaMap) == 0 {
		return getDefaultGroups(), map[string]int64{}, nil
	}

	if quotaDB != nil {
		var rows []groupQuotaRow
		col := logGroupCol
		if col == "" {
			col = "\"group\""
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := quotaDB.WithContext(ctx).Table("logs").
			Select(col + ", COALESCE(SUM(quota), 0) AS total_quota").
			Where("type = ? AND created_at >= ? AND "+col+" != ''", LogTypeConsume, todayStart).
			Group(col).
			Having("SUM(quota) > 0").
			Order("total_quota DESC").
			Scan(&rows).Error
		if err != nil {
			common.SysError("failed to calculate ranked groups from logs (falling back to quota_data): " + err.Error())
			if len(groupQuotaMap) == 0 {
				return getDefaultGroups(), map[string]int64{}, err
			}
		} else {
			logsQuotaMap := make(map[string]int64, len(rows)+32)
			for _, row := range rows {
				addGroupQuotaToMap(logsQuotaMap, row.Group, row.Quota)
			}
			for g, q := range logsQuotaMap {
				if q > groupQuotaMap[g] {
					groupQuotaMap[g] = q
				}
			}
		}
	}

	allGroupsSet := make(map[string]struct{}, len(configuredGroups)+len(groupQuotaMap))
	for g := range configuredGroups {
		if g != "" {
			allGroupsSet[g] = struct{}{}
		}
	}
	for g := range groupQuotaMap {
		if g != "" {
			allGroupsSet[g] = struct{}{}
		}
	}

	allGroups := make([]string, 0, len(allGroupsSet))
	for g := range allGroupsSet {
		allGroups = append(allGroups, g)
	}

	SortGroupsSliceByQuotaAndRatio(allGroups, groupQuotaMap, configuredGroups)

	return allGroups, groupQuotaMap, nil
}

func calculateRankedModels() ([]string, error) {
	todayStart := shanghaiTodayStartUnix()

	var quotaDB *gorm.DB = LOG_DB
	if quotaDB == nil {
		quotaDB = DB
	}
	if quotaDB == nil {
		return GetAllChannelModels(), nil
	}

	var rows []modelCountRow
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := quotaDB.WithContext(ctx).Table("logs").
		Select("model_name, COUNT(*) AS request_count").
		Where("type = ? AND created_at >= ? AND model_name != ''", LogTypeConsume, todayStart).
		Group("model_name").
		Having("COUNT(*) > 0").
		Order("request_count DESC").
		Scan(&rows).Error
	if err != nil && DB != nil {
		_ = DB.Table("quota_data").
			Select("model_name, COALESCE(SUM(count), 0) AS request_count").
			Where("created_at >= ? AND model_name != ''", todayStart).
			Group("model_name").
			Having("SUM(count) > 0").
			Order("request_count DESC").
			Scan(&rows).Error
	} else if err != nil {
		common.SysError("failed to calculate ranked models from logs: " + err.Error())
		return GetAllChannelModels(), err
	}

	modelCountMap := make(map[string]int64, len(rows)+32)
	for _, row := range rows {
		trimmed := strings.TrimSpace(row.Model)
		if trimmed != "" {
			modelCountMap[trimmed] += row.Count
		}
	}

	configuredModels := GetAllChannelModels()
	allModelsSet := make(map[string]struct{}, len(configuredModels)+len(modelCountMap))
	for _, m := range configuredModels {
		if m != "" {
			allModelsSet[m] = struct{}{}
		}
	}
	for m := range modelCountMap {
		if m != "" {
			allModelsSet[m] = struct{}{}
		}
	}

	allModels := make([]string, 0, len(allModelsSet))
	for m := range allModelsSet {
		allModels = append(allModels, m)
	}

	// 排序规则：
	// 1. 优先按当前请求调用量降序（调用量大的置顶）；
	// 2. 调用量相同时（包括为 0），按模型名升序，保持稳定排列。
	sort.Slice(allModels, func(i, j int) bool {
		cI := modelCountMap[allModels[i]]
		cJ := modelCountMap[allModels[j]]
		if cI != cJ {
			return cI > cJ
		}
		return allModels[i] < allModels[j]
	})

	return allModels, nil
}

func getDefaultGroups() []string {
	configuredGroups := ratio_setting.GetGroupRatioCopy()
	groups := make([]string, 0, len(configuredGroups))
	for g := range configuredGroups {
		if g != "" {
			groups = append(groups, g)
		}
	}
	SortGroupsSliceByQuotaAndRatio(groups, nil, configuredGroups)
	return groups
}

// RefreshRankedGroups 手动或定时强制刷新分组排序缓存
func RefreshRankedGroups() []string {
	ranked, quotaMap, err := calculateRankedGroups()
	if (err != nil || len(ranked) == 0) && len(quotaMap) == 0 {
		rankedGroupsCacheMu.RLock()
		prevRanked := rankedGroupsCache
		prevQuotaMap := rankedGroupsQuotaMap
		rankedGroupsCacheMu.RUnlock()
		if len(prevRanked) > 0 && len(prevQuotaMap) > 0 {
			rankedGroupsCacheMu.Lock()
			rankedGroupsCacheExp = time.Now().Add(30 * time.Second)
			rankedGroupsCacheMu.Unlock()
			return prevRanked
		}
		ranked = getDefaultGroups()
		quotaMap = map[string]int64{}
	}

	rankedGroupsCacheMu.Lock()
	rankedGroupsCache = ranked
	rankedGroupsQuotaMap = quotaMap
	rankedGroupsCacheExp = time.Now().Add(rankingUpdateInterval)
	rankedGroupsCacheMu.Unlock()

	return ranked
}

// RefreshRankedModels 手动或定时强制刷新模型排序缓存
func RefreshRankedModels() []string {
	ranked, err := calculateRankedModels()
	if err != nil || len(ranked) == 0 {
		ranked = GetAllChannelModels()
	}

	rankedModelsCacheMu.Lock()
	rankedModelsCache = ranked
	rankedModelsCacheExp = time.Now().Add(rankingUpdateInterval)
	rankedModelsCacheMu.Unlock()

	return ranked
}

// GetRankedGroupsWithQuotas 获取按照当天消费金额优先、倍率次之排序的分组列表及今日消费额度
func GetRankedGroupsWithQuotas() ([]string, map[string]int64) {
	now := time.Now()
	rankedGroupsCacheMu.RLock()
	if rankedGroupsCache != nil && now.Before(rankedGroupsCacheExp) {
		res := make([]string, len(rankedGroupsCache))
		copy(res, rankedGroupsCache)
		qMap := make(map[string]int64, len(rankedGroupsQuotaMap))
		for k, v := range rankedGroupsQuotaMap {
			qMap[k] = v
		}
		rankedGroupsCacheMu.RUnlock()
		return res, qMap
	}
	rankedGroupsCacheMu.RUnlock()

	rankedGroupsCacheMu.RLock()
	isNil := rankedGroupsCache == nil
	rankedGroupsCacheMu.RUnlock()

	if isNil {
		RefreshRankedGroups()
	} else if atomic.CompareAndSwapInt32(&rankedGroupsUpdating, 0, 1) {
		go func() {
			defer atomic.StoreInt32(&rankedGroupsUpdating, 0)
			RefreshRankedGroups()
		}()
	}

	rankedGroupsCacheMu.RLock()
	res := make([]string, len(rankedGroupsCache))
	copy(res, rankedGroupsCache)
	qMap := make(map[string]int64, len(rankedGroupsQuotaMap))
	for k, v := range rankedGroupsQuotaMap {
		qMap[k] = v
	}
	rankedGroupsCacheMu.RUnlock()
	return res, qMap
}

// GetRankedGroups 获取按照当天消费金额优先、倍率次之排序的分组列表
func GetRankedGroups() []string {
	res, _ := GetRankedGroupsWithQuotas()
	return res
}

func calculateGroupsRealtimeRates() map[string]GroupRealtimeRate {
	var quotaDB *gorm.DB = LOG_DB
	if quotaDB == nil {
		quotaDB = DB
	}
	if quotaDB == nil {
		return map[string]GroupRealtimeRate{}
	}

	col := logGroupCol
	if col == "" {
		col = "\"group\""
	}

	since := time.Now().Add(-60 * time.Second).Unix()
	var rows []groupRealtimeRateRow
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	err := quotaDB.WithContext(ctx).Table("logs").
		Select(col + ", COUNT(*) AS rpm, COALESCE(SUM(quota), 0) AS mpm").
		Where("type = ? AND created_at >= ? AND "+col+" != ''", LogTypeConsume, since).
		Group(col).
		Scan(&rows).Error
	if err != nil {
		common.SysError("failed to query realtime group rates: " + err.Error())
		return nil
	}

	rates := make(map[string]GroupRealtimeRate, len(rows)+8)
	for _, row := range rows {
		trimmed := strings.TrimSpace(row.Group)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, ",") {
			for _, part := range strings.Split(trimmed, ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				cur := rates[part]
				cur.RPM += row.RPM
				cur.MPM += row.MPM
				rates[part] = cur
			}
		} else {
			cur := rates[trimmed]
			cur.RPM += row.RPM
			cur.MPM += row.MPM
			rates[trimmed] = cur
		}
	}
	return rates
}

func RefreshGroupsRealtimeRates() map[string]GroupRealtimeRate {
	rates := calculateGroupsRealtimeRates()
	if rates == nil {
		return map[string]GroupRealtimeRate{}
	}
	realtimeGroupRatesMu.Lock()
	realtimeGroupRatesCache = rates
	realtimeGroupRatesCacheExp = time.Now().Add(realtimeGroupRatesTTL)
	realtimeGroupRatesMu.Unlock()
	return rates
}

// GetGroupsRealtimeRates 获取各分组最近60秒的实时 RPM 与 MPM（3秒内存缓存）
func GetGroupsRealtimeRates() map[string]GroupRealtimeRate {
	now := time.Now()
	realtimeGroupRatesMu.RLock()
	if realtimeGroupRatesCache != nil && now.Before(realtimeGroupRatesCacheExp) {
		res := make(map[string]GroupRealtimeRate, len(realtimeGroupRatesCache))
		for k, v := range realtimeGroupRatesCache {
			res[k] = v
		}
		realtimeGroupRatesMu.RUnlock()
		return res
	}
	isNil := realtimeGroupRatesCache == nil
	realtimeGroupRatesMu.RUnlock()

	if isNil {
		RefreshGroupsRealtimeRates()
	} else if atomic.CompareAndSwapInt32(&realtimeGroupRatesUpdating, 0, 1) {
		go func() {
			defer atomic.StoreInt32(&realtimeGroupRatesUpdating, 0)
			RefreshGroupsRealtimeRates()
		}()
	}

	realtimeGroupRatesMu.RLock()
	res := make(map[string]GroupRealtimeRate, len(realtimeGroupRatesCache))
	for k, v := range realtimeGroupRatesCache {
		res[k] = v
	}
	realtimeGroupRatesMu.RUnlock()
	return res
}

// GetRankedModels 获取按照请求量排序的模型列表（每2小时更新一次）
func GetRankedModels() []string {
	now := time.Now()
	rankedModelsCacheMu.RLock()
	if rankedModelsCache != nil && now.Before(rankedModelsCacheExp) {
		res := make([]string, len(rankedModelsCache))
		copy(res, rankedModelsCache)
		rankedModelsCacheMu.RUnlock()
		return res
	}
	rankedModelsCacheMu.RUnlock()

	rankedModelsCacheMu.RLock()
	isNil := rankedModelsCache == nil
	rankedModelsCacheMu.RUnlock()

	if isNil {
		return RefreshRankedModels()
	}

	if atomic.CompareAndSwapInt32(&rankedModelsUpdating, 0, 1) {
		go func() {
			defer atomic.StoreInt32(&rankedModelsUpdating, 0)
			RefreshRankedModels()
		}()
	}

	rankedModelsCacheMu.RLock()
	res := make([]string, len(rankedModelsCache))
	copy(res, rankedModelsCache)
	rankedModelsCacheMu.RUnlock()
	return res
}

func ensureRankingIndexes() {
	targetDB := LOG_DB
	if targetDB == nil {
		targetDB = DB
	}
	if targetDB == nil || targetDB.Dialector == nil || targetDB.Dialector.Name() != "postgres" {
		return
	}
	_ = targetDB.Exec(`CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_consume_created_cover ON logs (created_at) INCLUDE ("group", channel_id, model_name, username, quota) WHERE type = 2`).Error
	_ = targetDB.Exec(`CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_created_id_filter_cover ON logs (created_at DESC, id DESC, type, channel_id, "group", completion_tokens)`).Error
}

// InitRankingCron 启动后台定时刷新协程
func InitRankingCron() {
	go func() {
		// 启动后立即预热执行一次（无需等待 5 秒导致首屏冷启动落空）
		RefreshRankedGroups()
		RefreshRankedModels()
		go ensureRankingIndexes()

		ticker := time.NewTicker(rankingUpdateInterval)
		defer ticker.Stop()
		for range ticker.C {
			RefreshRankedGroups()
			RefreshRankedModels()
		}
	}()
}
