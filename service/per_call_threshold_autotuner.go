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
)

const (
	perCallAutoTuneInterval      = 30 * time.Minute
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

// StartPerCallThresholdAutoTuner 每 30 分钟基于近 2 小时真实消费日志，
// 自动计算按次 vs 按量的数学利润临界值，并安全微调渠道 strict_min_input 与用户 user_per_call_thresholds。
func StartPerCallThresholdAutoTuner() {
	perCallAutoTuneOnce.Do(func() {
		go func() {
			time.Sleep(perCallAutoTuneInitialDelay)
			if model.IsScheduledTaskEnabled("per_call_threshold_autotuner") {
				t0 := time.Now()
				chU, usrU := RunPerCallThresholdAutoTuneOnce()
				model.RecordScheduledTaskRun("per_call_threshold_autotuner", "ok", fmt.Sprintf("调整渠道规则 %d 条，用户阈值 %d 条", chU, usrU), fmt.Sprintf(`{"channels_updated":%d,"users_updated":%d}`, chU, usrU), fmt.Sprintf(`{"channels_updated":%d,"users_updated":%d}`, chU, usrU), 0, time.Since(t0).Milliseconds())
			}

			ticker := time.NewTicker(perCallAutoTuneInterval)
			defer ticker.Stop()
			for range ticker.C {
				if !model.IsScheduledTaskEnabled("per_call_threshold_autotuner") {
					continue
				}
				t0 := time.Now()
				chU, usrU := RunPerCallThresholdAutoTuneOnce()
				model.RecordScheduledTaskRun("per_call_threshold_autotuner", "ok", fmt.Sprintf("调整渠道规则 %d 条，用户阈值 %d 条", chU, usrU), fmt.Sprintf(`{"channels_updated":%d,"users_updated":%d}`, chU, usrU), fmt.Sprintf(`{"channels_updated":%d,"users_updated":%d}`, chU, usrU), 0, time.Since(t0).Milliseconds())
			}
		}()
		common.SysLog("per-call threshold auto-tuner started (window=2h, interval=30m, bucket=5K)")
	})
}

type autoTuneBucketSample struct {
	bucket int
	reqs   int
	sumRev float64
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
		if s.reqs < perCallAutoTuneMinBucketReqs {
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

	// 3. 对已经显式配置了 user_per_call_thresholds 的用户，按该用户近 2h 真实请求单独计算临界值并微调
	userUpdated := tuneExplicitUserPerCallThresholds(since, minPriceByModel)
	return channelUpdated, userUpdated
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
		}
		var uRows []userBucketRow
		err := model.LOG_DB.Raw(`
			SELECT
				model_name,
				(floor(prompt_tokens / 5000.0) * 5000)::int AS bucket,
				count(*)::int AS reqs,
				sum(quota) / 500000.0 AS sum_rev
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
				bucket: r.Bucket,
				reqs:   r.Reqs,
				sumRev: r.SumRev,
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
