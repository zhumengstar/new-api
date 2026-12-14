package service

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

const (
	perCallAutoTuneInterval      = 15 * time.Minute
	perCallAutoTuneInitialDelay  = 90 * time.Second
	perCallAutoTuneWindowSec     = 2 * 60 * 60 // 近 2 小时交互数据
	perCallAutoTuneBucketSize    = 5000        // 5K token 分桶
	perCallAutoTuneMinReqs       = 25          // 渠道模型至少 25 笔样本
	perCallAutoTuneMinUserReqs   = 20          // 用户模型至少 20 笔样本
	perCallAutoTuneMinBucketReqs = 3           // 单个分桶至少 3 笔才用于判定翻转
	perCallAutoTuneMinStepDelta  = 5000        // 变化幅度 >= 5K 才写回，避免频繁抖动
	perCallAutoTuneAbsMin        = 10000       // 全局绝对下限
	perCallAutoTuneAbsMax        = 250000      // 全局绝对上限
	perCallAutoTuneUserRatio     = 0.30        // 典型用户倍率（用于比较按量收益）
	perCallAutoTuneBaseCostRatio = 0.20        // 按量基准成本倍率
)

var (
	perCallAutoTuneOnce    sync.Once
	perCallAutoTuneRunning atomic.Bool
)

// StartPerCallThresholdAutoTuner 每 15 分钟基于近 2 小时真实消费日志，
// 自动监控负利润请求并结合缓存命中率与用户平均输出动态调优渠道 strict_min_input 与用户 user_per_call_thresholds。
func StartPerCallThresholdAutoTuner() {
	perCallAutoTuneOnce.Do(func() {
		go func() {
			time.Sleep(perCallAutoTuneInitialDelay)
			if model.IsScheduledTaskEnabled("per_call_threshold_autotuner") {
				runAndRecordPerCallAutoTuner()
			}

			ticker := time.NewTicker(perCallAutoTuneInterval)
			defer ticker.Stop()
			for range ticker.C {
				if !model.IsScheduledTaskEnabled("per_call_threshold_autotuner") {
					continue
				}
				runAndRecordPerCallAutoTuner()
			}
		}()
		common.SysLog("per-call threshold auto-tuner started (window=2h, interval=15m, bucket=5K)")
	})
}

type LossAutoHealItem struct {
	UserId      int     `json:"user_id"`
	Username    string  `json:"username"`
	ModelName   string  `json:"model_name"`
	OldMin      int     `json:"old_min"`
	NewMin      int     `json:"new_min"`
	LossCount   int     `json:"loss_count"`
	LossUSD     float64 `json:"loss_usd"`
	MaxCostUSD  float64 `json:"max_cost_usd"`
	AvgOut      int     `json:"avg_out"`
	CacheHitPct float64 `json:"cache_hit_pct"`
}

var lastLossAutoHealMu sync.Mutex
var lastLossAutoHealItems []LossAutoHealItem

func runAndRecordPerCallAutoTuner() {
	t0 := time.Now()
	chU, usrU := RunPerCallThresholdAutoTuneOnce()
	lastLossAutoHealMu.Lock()
	healed := append([]LossAutoHealItem(nil), lastLossAutoHealItems...)
	lastLossAutoHealMu.Unlock()

	status := "ok"
	if len(healed) > 0 {
		status = "warn"
	}
	summary := fmt.Sprintf("亏损自愈 %d 条，调整渠道规则 %d 条，用户阈值 %d 条", len(healed), chU, usrU)
	keyInfoBytes, _ := json.Marshal(map[string]any{
		"loss_healed":      len(healed),
		"channels_updated": chU,
		"users_updated":    usrU,
	})
	detailBytes, _ := json.Marshal(map[string]any{
		"loss_healed":      len(healed),
		"channels_updated": chU,
		"users_updated":    usrU,
		"heal_items":       healed,
	})
	model.RecordScheduledTaskRun("per_call_threshold_autotuner", status, summary, string(keyInfoBytes), string(detailBytes), len(healed), time.Since(t0).Milliseconds())
}

type autoTuneBucketSample struct {
	bucket   int
	reqs     int
	sumRev   float64
	lossReqs int
}

// ComputeOptimalPerCallThreshold 根据分桶营收样本计算“按次利润 > 按量利润”的数学临界最小输入 token。
// net_gain(b) = sum_{i in b} ((rev_i - price) - rev_i * (1 - baseCostRatio/userRatio))
//             = sum_{i in b} (rev_i * (baseCostRatio/userRatio) - price)
func ComputeOptimalPerCallThreshold(samples []autoTuneBucketSample, perCallPrice float64, currentThreshold int, minSamples int) (int, bool, float64) {
	if perCallPrice <= 0 || len(samples) == 0 {
		return currentThreshold, false, 0
	}
	totalReqs := 0
	for _, s := range samples {
		totalReqs += s.reqs
	}
	if totalReqs < minSamples {
		return currentThreshold, false, 0
	}

	sort.Slice(samples, func(i, j int) bool {
		return samples[i].bucket < samples[j].bucket
	})

	costShare := perCallAutoTuneBaseCostRatio / perCallAutoTuneUserRatio // 0.20 / 0.30 = 2/3
	optBucket := 0
	found := false
	totalPositiveGain := 0.0

	for _, s := range samples {
		if s.bucket < perCallAutoTuneAbsMin || s.bucket > perCallAutoTuneAbsMax {
			continue
		}
		if s.reqs < perCallAutoTuneMinBucketReqs || s.lossReqs > 0 {
			continue
		}
		bucketGain := s.sumRev*costShare - perCallPrice*float64(s.reqs)
		if !found && bucketGain > 0 {
			optBucket = s.bucket
			found = true
		}
		if found {
			totalPositiveGain += bucketGain
		}
	}
	if !found {
		return currentThreshold, false, 0
	}

	// 安全护栏：相对当前值单次最大调整幅度不超过 ±50%（且限制在 [10K, 250K]）
	if currentThreshold > 0 {
		lowBound := int(math.Floor(float64(currentThreshold)*0.5/perCallAutoTuneBucketSize)) * perCallAutoTuneBucketSize
		highBound := int(math.Ceil(float64(currentThreshold)*1.5/perCallAutoTuneBucketSize)) * perCallAutoTuneBucketSize
		if lowBound < perCallAutoTuneAbsMin {
			lowBound = perCallAutoTuneAbsMin
		}
		if highBound > perCallAutoTuneAbsMax {
			highBound = perCallAutoTuneAbsMax
		}
		if optBucket < lowBound {
			optBucket = lowBound
		} else if optBucket > highBound {
			optBucket = highBound
		}
	}
	if optBucket < perCallAutoTuneAbsMin {
		optBucket = perCallAutoTuneAbsMin
	} else if optBucket > perCallAutoTuneAbsMax {
		optBucket = perCallAutoTuneAbsMax
	}

	diff := optBucket - currentThreshold
	if diff < 0 {
		diff = -diff
	}
	if diff < perCallAutoTuneMinStepDelta {
		return currentThreshold, false, totalPositiveGain
	}
	return optBucket, true, totalPositiveGain
}

// RunPerCallThresholdAutoTuneOnce 执行一次近 2 小时按次阈值自动计算与写回（渠道规则 + 已配置的用户阈值）。
func RunPerCallThresholdAutoTuneOnce() (int, int) {
	if !perCallAutoTuneRunning.CompareAndSwap(false, true) {
		return 0, 0
	}
	defer perCallAutoTuneRunning.Store(false)

	if model.DB == nil || model.LOG_DB == nil {
		return 0, 0
	}

	since := time.Now().Unix() - perCallAutoTuneWindowSec

	// 1. 拉取近 2 小时按模型分桶的真实营收样本
	type modelBucketRow struct {
		ModelName string  `gorm:"column:model_name"`
		Bucket    int     `gorm:"column:bucket"`
		Reqs      int     `gorm:"column:reqs"`
		SumRev    float64 `gorm:"column:sum_rev"`
	}
	var mRows []modelBucketRow
	err := model.LOG_DB.Raw(`
		SELECT
			model_name,
			(floor(prompt_tokens / 5000.0) * 5000)::int AS bucket,
			count(*)::int AS reqs,
			sum(quota) / 500000.0 AS sum_rev
		FROM logs
		WHERE created_at >= ?
		  AND type = ?
		  AND quota > 0
		  AND prompt_tokens BETWEEN 10000 AND 250000
		GROUP BY model_name, bucket
		ORDER BY model_name, bucket
	`, since, model.LogTypeConsume).Scan(&mRows).Error
	if err != nil {
		common.SysError("[PerCallAutoTune] query model buckets failed: " + err.Error())
		return 0, 0
	}
	samplesByModel := make(map[string][]autoTuneBucketSample)
	for _, r := range mRows {
		samplesByModel[r.ModelName] = append(samplesByModel[r.ModelName], autoTuneBucketSample{
			bucket: r.Bucket,
			reqs:   r.Reqs,
			sumRev: r.SumRev,
		})
	}

	// 2. 更新 upstream_sources 中各 ch#<id> 的 strict_min_input 按次阈值，同时记录每个模型的最低按次单价供用户级调优使用
	var sources []model.UpstreamSource
	if err := model.DB.Where("model_cost_rules <> '' AND model_cost_rules IS NOT NULL").Find(&sources).Error; err != nil {
		common.SysError("[PerCallAutoTune] load upstream_sources failed: " + err.Error())
		return 0, 0
	}

	minPriceByModel := make(map[string]float64)
	channelUpdated := 0

	for _, src := range sources {
		raw := strings.TrimSpace(src.ModelCostRulesJSON)
		if raw == "" {
			continue
		}
		var rules []map[string]any
		if err := json.Unmarshal([]byte(raw), &rules); err != nil {
			continue
		}
		changed := false
		for i := range rules {
			r := rules[i]
			mode, _ := r["mode"].(string)
			grp, _ := r["group"].(string)
			if mode != "per_call" || !strings.HasPrefix(grp, "ch#") {
				continue
			}
			price, ok := r["price"].(float64)
			if !ok || price <= 0 {
				continue
			}
			strict, _ := r["strict_min_input"].(bool)
			curMinF, _ := r["min_input_tokens"].(float64)
			curMin := int(curMinF)

			rawModels, _ := r["models"].([]any)
			if len(rawModels) == 0 {
				continue
			}
			for _, rm := range rawModels {
				if mn, ok := rm.(string); ok && mn != "" {
					if prev, exists := minPriceByModel[mn]; !exists || price < prev {
						minPriceByModel[mn] = price
					}
				}
			}
			if !strict || curMin <= 0 {
				continue
			}
			// 仅对单模型规则或同组模型合并样本做精准调优
			var combined []autoTuneBucketSample
			for _, rm := range rawModels {
				if mn, ok := rm.(string); ok && mn != "" {
					combined = append(combined, samplesByModel[mn]...)
				}
			}
			if len(combined) == 0 {
				continue
			}
			newMin, shouldUpdate, gain := ComputeOptimalPerCallThreshold(combined, price, curMin, perCallAutoTuneMinReqs)
			if shouldUpdate {
				r["min_input_tokens"] = newMin
				r["strict_min_input"] = true
				rules[i] = r
				changed = true
				channelUpdated++
				common.SysLog(fmt.Sprintf("[PerCallAutoTune] %s %v (price=$%.4f): %d -> %d (est_gain=+$%.2f)", grp, rawModels, price, curMin, newMin, gain))
			}
		}
		if changed {
			newJSON, err := json.Marshal(rules)
			if err == nil {
				if err := model.DB.Model(&model.UpstreamSource{}).Where("id = ?", src.Id).Updates(map[string]any{
					"model_cost_rules": string(newJSON),
					"updated_at":       time.Now().Unix(),
				}).Error; err == nil {
					model.InvalidateUpstreamSourceProfilesCache()
				}
			}
		}
	}

	// 3. 优先执行全站亏损监控与阈值自愈（参考真实缓存命中率、用户平均输出、实际费率与渠道单次成本）
	healItems := autoHealLosingUserThresholds()
	lastLossAutoHealMu.Lock()
	lastLossAutoHealItems = healItems
	lastLossAutoHealMu.Unlock()

	// 4. 对已经显式配置了 user_per_call_thresholds 的用户，按该用户近 2h 真实请求单独计算临界值并微调
	userUpdated := tuneExplicitUserPerCallThresholds(since, minPriceByModel) + len(healItems)
	return channelUpdated, userUpdated
}

func autoHealLosingUserThresholds() []LossAutoHealItem {
	if model.DB == nil || model.LOG_DB == nil {
		return nil
	}
	lossSince := time.Now().Unix() - 3600 // 近 60 分钟亏损监控
	type lossAggRow struct {
		UserId     int     `gorm:"column:user_id"`
		Username   string  `gorm:"column:username"`
		ModelName  string  `gorm:"column:model_name"`
		LossCount  int     `gorm:"column:loss_count"`
		LossUSD    float64 `gorm:"column:loss_usd"`
		MaxCostUSD float64 `gorm:"column:max_cost_usd"`
	}
	var lossRows []lossAggRow
	err := model.LOG_DB.Raw(`
		SELECT
			user_id,
			MAX(username) AS username,
			model_name,
			COUNT(*)::int AS loss_count,
			SUM(profit_quota) / 500000.0 AS loss_usd,
			MAX((quota - profit_quota) / 500000.0) AS max_cost_usd
		FROM logs
		WHERE created_at >= ?
		  AND type = ?
		  AND profit_quota < 0
		  AND quota > 0
		  AND prompt_tokens > 0
		  AND (other IS NULL OR other NOT LIKE '%"model_price":%')
		GROUP BY user_id, model_name
		HAVING COUNT(*) >= 2 AND MAX((quota - profit_quota) / 500000.0) > 0
		ORDER BY SUM(profit_quota) ASC
		LIMIT 30
	`, lossSince, model.LogTypeConsume).Scan(&lossRows).Error
	if err != nil || len(lossRows) == 0 {
		return nil
	}

	var healed []LossAutoHealItem
	statSince := time.Now().Unix() - perCallAutoTuneWindowSec
	for _, lr := range lossRows {
		u, uErr := model.GetUserById(lr.UserId, false)
		if uErr != nil || u == nil {
			continue
		}
		type userModelStats struct {
			AvgPrompt float64 `gorm:"column:avg_prompt"`
			AvgOut    float64 `gorm:"column:avg_out"`
			AvgRev    float64 `gorm:"column:avg_rev"`
			SumPrompt float64 `gorm:"column:sum_prompt"`
			SumCache  float64 `gorm:"column:sum_cache"`
		}
		var st userModelStats
		_ = model.LOG_DB.Raw(`
			SELECT
				COALESCE(AVG(prompt_tokens), 0) AS avg_prompt,
				COALESCE(AVG(completion_tokens), 0) AS avg_out,
				COALESCE(AVG(quota / 500000.0), 0) AS avg_rev,
				COALESCE(SUM(prompt_tokens), 0) AS sum_prompt,
				COALESCE(SUM(
					CASE
						WHEN other LIKE '%cache_read_tokens%' THEN COALESCE(NULLIF((other::jsonb->'admin_info'->'upstream_usage'->>'cache_read_tokens'), '')::float8, 0)
						ELSE 0
					END
				), 0) AS sum_cache
			FROM logs
			WHERE created_at >= ? AND type = ? AND user_id = ? AND model_name = ? AND quota > 0 AND prompt_tokens > 0
		`, statSince, model.LogTypeConsume, lr.UserId, lr.ModelName).Scan(&st).Error

		if st.AvgPrompt <= 0 || st.AvgRev <= 0 {
			continue
		}
		modelRatio, _, _ := ratio_setting.GetModelRatio(lr.ModelName)
		compRatio := ratio_setting.GetCompletionRatio(lr.ModelName)
		userSetting := u.GetSetting()
		userRatio := 0.30
		if userSetting.UserGroupRatios != nil {
			for _, r := range userSetting.UserGroupRatios {
				if r > 0 {
					userRatio = r
					break
				}
			}
		}
		outUSDPerToken := modelRatio * compRatio * 2.0 * userRatio / 1_000_000.0
		// 取用户实际平均输出的 50% 作为保守输出收益保底
		conservativeOut := st.AvgOut * 0.5
		if conservativeOut < 200 {
			conservativeOut = 200
		} else if conservativeOut > 2000 {
			conservativeOut = 2000
		}
		conservativeOutRevUSD := conservativeOut * outUSDPerToken

		// 从实际日志反推（含缓存折扣后的）有效每输入 token 收入
		actualOutRevAvg := st.AvgOut * outUSDPerToken
		actualInputRevAvg := st.AvgRev - actualOutRevAvg
		effInputUSDPerToken := 0.0
		if actualInputRevAvg > 0 && st.AvgPrompt > 0 {
			effInputUSDPerToken = actualInputRevAvg / st.AvgPrompt
		}
		cacheHitPct := 0.0
		if st.SumPrompt > 0 && st.SumCache > 0 {
			cacheHitPct = (st.SumCache / st.SumPrompt) * 100.0
			if cacheHitPct > 95 {
				cacheHitPct = 95
			}
		}
		if effInputUSDPerToken <= 0 && modelRatio > 0 {
			cacheFactor := 1.0 - (cacheHitPct/100.0)*0.75
			effInputUSDPerToken = modelRatio * 2.0 * userRatio * cacheFactor / 1_000_000.0
		}
		if effInputUSDPerToken <= 0 {
			continue
		}

		remainingCostToCover := lr.MaxCostUSD*1.10 - conservativeOutRevUSD
		if remainingCostToCover < lr.MaxCostUSD*0.50 {
			remainingCostToCover = lr.MaxCostUSD * 0.50
		}
		needed := int(math.Ceil((remainingCostToCover/effInputUSDPerToken)/perCallAutoTuneBucketSize)) * perCallAutoTuneBucketSize
		if needed < perCallAutoTuneAbsMin {
			needed = perCallAutoTuneAbsMin
		} else if needed > perCallAutoTuneAbsMax {
			needed = perCallAutoTuneAbsMax
		}

		// 查找用户当前是否已有该模型阈值，仅向上提升
		oldMin := 0
		matchedIdx := -1
		for idx, rule := range userSetting.UserPerCallThresholds {
			if len(rule.Models) == 1 && strings.EqualFold(strings.TrimSpace(rule.Models[0]), lr.ModelName) {
				oldMin = rule.MinInputTokens
				matchedIdx = idx
				break
			}
		}
		if oldMin >= needed {
			continue
		}
		if matchedIdx >= 0 {
			userSetting.UserPerCallThresholds[matchedIdx].MinInputTokens = needed
		} else {
			userSetting.UserPerCallThresholds = append(userSetting.UserPerCallThresholds, dto.UserPerCallThresholdRule{
				Models:         []string{lr.ModelName},
				MinInputTokens: needed,
			})
		}
		settingBytes, mErr := json.Marshal(userSetting)
		if mErr != nil {
			continue
		}
		if uErr := model.DB.Model(&model.User{}).Where("id = ?", u.Id).Update("setting", string(settingBytes)).Error; uErr == nil {
			_ = model.UpdateUserSettingCache(u.Id, string(settingBytes))
			common.SysLog(fmt.Sprintf("[LossAutoHeal] user=%s(#%d) model=%s min_input: %d -> %d (losses=%d $%.4f, max_cost=$%.4f, avg_out=%.0f, cache=%.1f%%)",
				lr.Username, lr.UserId, lr.ModelName, oldMin, needed, lr.LossCount, lr.LossUSD, lr.MaxCostUSD, st.AvgOut, cacheHitPct))
			healed = append(healed, LossAutoHealItem{
				UserId:      lr.UserId,
				Username:    lr.Username,
				ModelName:   lr.ModelName,
				OldMin:      oldMin,
				NewMin:      needed,
				LossCount:   lr.LossCount,
				LossUSD:     lr.LossUSD,
				MaxCostUSD:  lr.MaxCostUSD,
				AvgOut:      int(math.Round(st.AvgOut)),
				CacheHitPct: math.Round(cacheHitPct*10) / 10,
			})
		}
	}
	return healed
}

func tuneExplicitUserPerCallThresholds(since int64, minPriceByModel map[string]float64) int {
	if len(minPriceByModel) == 0 {
		return 0
	}
	var users []model.User
	if err := model.DB.Where("setting LIKE '%user_per_call_thresholds%'").Find(&users).Error; err != nil {
		return 0
	}
	updated := 0
	for _, u := range users {
		setting := u.GetSetting()
		if len(setting.UserPerCallThresholds) == 0 {
			continue
		}
		type userBucketRow struct {
			ModelName string  `gorm:"column:model_name"`
			Bucket    int     `gorm:"column:bucket"`
			Reqs      int     `gorm:"column:reqs"`
			SumRev    float64 `gorm:"column:sum_rev"`
			LossReqs  int     `gorm:"column:loss_reqs"`
		}
		var uRows []userBucketRow
		err := model.LOG_DB.Raw(`
			SELECT
				model_name,
				(floor(prompt_tokens / 5000.0) * 5000)::int AS bucket,
				count(*)::int AS reqs,
				sum(quota) / 500000.0 AS sum_rev,
				count(*) FILTER (WHERE profit_quota < 0)::int AS loss_reqs
			FROM logs
			WHERE created_at >= ?
			  AND type = ?
			  AND user_id = ?
			  AND quota > 0
			  AND prompt_tokens BETWEEN 10000 AND 250000
			GROUP BY model_name, bucket
		`, since, model.LogTypeConsume, u.Id).Scan(&uRows).Error
		if err != nil || len(uRows) == 0 {
			continue
		}
		byModel := make(map[string][]autoTuneBucketSample)
		for _, r := range uRows {
			byModel[r.ModelName] = append(byModel[r.ModelName], autoTuneBucketSample{
				bucket:   r.Bucket,
				reqs:     r.Reqs,
				sumRev:   r.SumRev,
				lossReqs: r.LossReqs,
			})
		}
		changed := false
		for i := range setting.UserPerCallThresholds {
			rule := setting.UserPerCallThresholds[i]
			if rule.MinInputTokens <= 0 || len(rule.Models) != 1 {
				continue
			}
			mn := strings.TrimSpace(rule.Models[0])
			if mn == "" || mn == "*" {
				continue
			}
			price, ok := minPriceByModel[mn]
			if !ok || price <= 0 {
				continue
			}
			newMin, shouldUpdate, gain := ComputeOptimalPerCallThreshold(byModel[mn], price, rule.MinInputTokens, perCallAutoTuneMinUserReqs)
			if shouldUpdate {
				oldMin := rule.MinInputTokens
				setting.UserPerCallThresholds[i].MinInputTokens = newMin
				changed = true
				updated++
				common.SysLog(fmt.Sprintf("[PerCallAutoTune] user#%d %s (min_price=$%.4f): %d -> %d (est_gain=+$%.2f)", u.Id, mn, price, oldMin, newMin, gain))
			}
		}
		if changed {
			settingBytes, err := json.Marshal(setting)
			if err == nil {
				_ = model.DB.Model(&model.User{}).Where("id = ?", u.Id).Update("setting", string(settingBytes)).Error
				_ = model.UpdateUserSettingCache(u.Id, string(settingBytes))
			}
		}
	}
	return updated
}
