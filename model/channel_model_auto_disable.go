package model

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm/clause"
)

// ChannelModelAutoDisabled 记录模型级自动禁用及冷却自动恢复状态
type ChannelModelAutoDisabled struct {
	ChannelId   int    `json:"channel_id" gorm:"primaryKey;column:channel_id"`
	Model       string `json:"model" gorm:"primaryKey;type:varchar(191);column:model"`
	Reason      string `json:"reason" gorm:"type:text;column:reason"`
	StrikeCount int    `json:"strike_count" gorm:"column:strike_count;default:1"`
	DisabledAt  int64  `json:"disabled_at" gorm:"column:disabled_at"`
	RecoverAt   int64  `json:"recover_at" gorm:"column:recover_at;index"`
}

func (ChannelModelAutoDisabled) TableName() string {
	return "channel_model_auto_disabled"
}

var (
	channelModelAutoDisableOnce sync.Once
	channelModelAutoDisableMu   sync.Mutex
)

func ensureChannelModelAutoDisabledTable() {
	if DB == nil {
		return
	}
	channelModelAutoDisableOnce.Do(func() {
		_ = DB.AutoMigrate(&ChannelModelAutoDisabled{})
	})
}

func cooldownForModelStrike(strike int) time.Duration {
	// 金丝雀真实用户请求测活 0 额外自测费用，默认每 1 分钟放行 1 次真实请求探测，确保上游恢复后 1 分钟内立即抢回高利润流量
	return 1 * time.Minute
}

func isPermanentModelMissingReason(reason string) bool {
	lower := strings.ToLower(reason)
	// 若明确带有临时过载、限流、超时、排队或 502/503/504/429 语义（如上游 503 返回 code="model_not_found" + "temporarily overloaded or unavailable"），
	// 绝不能当成永久缺失模型，必须保留 1 分钟金丝雀测活能力。
	for _, tempMarker := range []string{
		"503",
		"502",
		"504",
		"429",
		"temporarily",
		"overloaded",
		"try again",
		"high demand",
		"exhausted",
		"rate limit",
		"service unavailable",
		"排队",
		"繁忙",
	} {
		if strings.Contains(lower, tempMarker) {
			return false
		}
	}
	return strings.Contains(lower, "404") ||
		strings.Contains(lower, "model_not_found") ||
		strings.Contains(lower, "is not supported") ||
		strings.Contains(lower, "is not available") ||
		strings.Contains(lower, "does not exist")
}

// NextProbeCooldown 根据连续失败次数、是否按次计费以及错误原因计算下一次测活退避时间。
// 当前采用 0 额外费用的真实用户请求金丝雀测活，仅对 404/不支持 等永久错误长冷却，临时爆红（429/503/502等）一律 1 分钟后金丝雀测活。
func NextProbeCooldown(strike int, isPerCall bool, reason string) time.Duration {
	if isPermanentModelMissingReason(reason) {
		if isPerCall {
			return 12 * time.Hour
		}
		return 6 * time.Hour
	}
	return cooldownForModelStrike(strike)
}

// AutoDisableChannelModel 仅自动禁用指定渠道的单个模型（不禁用整个渠道），并在冷却到期后自动恢复
func AutoDisableChannelModel(channelId int, modelName string, reason string) (time.Duration, int, bool, error) {
	modelName = strings.TrimSpace(modelName)
	if DB == nil || channelId <= 0 || modelName == "" {
		return 0, 0, false, nil
	}
	ensureChannelModelAutoDisabledTable()

	channelModelAutoDisableMu.Lock()
	defer channelModelAutoDisableMu.Unlock()

	now := time.Now().Unix()
	var existing ChannelModelAutoDisabled
	strike := 1
	if err := DB.Where("channel_id = ? AND model = ?", channelId, modelName).First(&existing).Error; err == nil {
		// 若正在冷却期内，直接幂等跳过，避免高并发下重复刷新缓存与累加 strike
		if existing.RecoverAt > now {
			return time.Duration(existing.RecoverAt-now) * time.Second, existing.StrikeCount, false, nil
		}
		// 30 分钟内再次触发则递增冷却阶梯
		if now-existing.DisabledAt <= 30*60 {
			strike = existing.StrikeCount + 1
		}
	}

	cooldown := cooldownForModelStrike(strike)
	if isPermanentModelMissingReason(reason) {
		cooldown = 30 * time.Minute
	}
	recoverAt := now + int64(cooldown/time.Second)
	shortReason := strings.TrimSpace(reason)
	if len(shortReason) > 400 {
		shortReason = shortReason[:400]
	}

	// 1. 仅禁用该渠道此模型的 abilities 记录，不影响同渠道其他模型
	res := DB.Model(&Ability{}).
		Where("channel_id = ? AND model = ? AND enabled = ?", channelId, modelName, true).
		Update("enabled", false)
	if res.Error != nil {
		return 0, 0, false, res.Error
	}

	// 2. 持久化冷却恢复记录
	rec := ChannelModelAutoDisabled{
		ChannelId:   channelId,
		Model:       modelName,
		Reason:      shortReason,
		StrikeCount: strike,
		DisabledAt:  now,
		RecoverAt:   recoverAt,
	}
	if err := DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "channel_id"}, {Name: "model"}},
		DoUpdates: clause.AssignmentColumns([]string{"reason", "strike_count", "disabled_at", "recover_at"}),
	}).Create(&rec).Error; err != nil {
		return 0, 0, false, err
	}

	// 3. 即时从内存路由切片摘除该 (channelId, modelName)，并异步去抖重建全量缓存，避免持锁阻塞高并发选路
	RemoveChannelModelFromMemoryCache(channelId, modelName)
	ScheduleInitChannelCacheRefresh()
	common.SysLog(fmt.Sprintf("[ModelAutoDisable] 渠道 #%d 模型 %s 已模型级自动禁用 %v (strike=%d)，渠道其余模型不受影响；原因: %s",
		channelId, modelName, cooldown, strike, shortReason))
	return cooldown, strike, true, nil
}

// RecoverExpiredChannelModels 扫描并自动恢复冷却到期的模型级禁用记录
func RecoverExpiredChannelModels() (int, error) {
	if DB == nil || !common.AutomaticEnableChannelEnabled {
		return 0, nil
	}
	ensureChannelModelAutoDisabledTable()

	channelModelAutoDisableMu.Lock()
	defer channelModelAutoDisableMu.Unlock()

	now := time.Now().Unix()
	var expired []ChannelModelAutoDisabled
	if err := DB.Where("recover_at <= ?", now).Find(&expired).Error; err != nil {
		return 0, err
	}
	if len(expired) == 0 {
		return 0, nil
	}

	recovered := 0
	for _, rec := range expired {
		var ch Channel
		if err := DB.Select("id, status, models").Where("id = ?", rec.ChannelId).First(&ch).Error; err != nil {
			// 渠道已删除，清理记录
			_ = DB.Delete(&rec).Error
			continue
		}
		// 仅当渠道本身仍处于启用状态 (status=1) 时才恢复其模型，绝不误启手动禁用渠道
		if ch.Status == common.ChannelStatusEnabled {
			hasModel := false
			for _, m := range strings.Split(ch.Models, ",") {
				if strings.TrimSpace(m) == rec.Model {
					hasModel = true
					break
				}
			}
			if hasModel {
				if err := DB.Model(&Ability{}).
					Where("channel_id = ? AND model = ?", rec.ChannelId, rec.Model).
					Update("enabled", true).Error; err == nil {
					recovered++
					common.SysLog(fmt.Sprintf("[ModelAutoEnable] 渠道 #%d 模型 %s 冷却到期，已自动恢复启用", rec.ChannelId, rec.Model))
				}
			}
		}
		// 冷却已到期：删除记录（若 30 分钟内再次失败由下次禁用重新写入；为避免表积压，到期即清理）
		_ = DB.Delete(&rec).Error
	}

	if recovered > 0 {
		InitChannelCache()
	}
	return recovered, nil
}

// GetChannelAutoDisabledModels 查询指定渠道当前处于自动禁用状态的模型列表
func GetChannelAutoDisabledModels(channelId int) ([]ChannelModelAutoDisabled, error) {
	if DB == nil || channelId <= 0 {
		return nil, nil
	}
	ensureChannelModelAutoDisabledTable()
	var list []ChannelModelAutoDisabled
	err := DB.Where("channel_id = ?", channelId).Order("disabled_at DESC").Find(&list).Error
	return list, err
}

// GetDueAutoDisabledChannelModels 查询到达 3 分钟测活时间的自动禁用记录
func GetDueAutoDisabledChannelModels(now int64) ([]ChannelModelAutoDisabled, error) {
	if DB == nil {
		return nil, nil
	}
	ensureChannelModelAutoDisabledTable()
	var due []ChannelModelAutoDisabled
	err := DB.Where("recover_at <= ?", now).Order("recover_at ASC").Find(&due).Error
	return due, err
}

// BumpChannelModelProbeFailed 测活失败后递增 strike_count 并按退避时间推迟下一次测活
func BumpChannelModelProbeFailed(channelId int, modelName string, reason string, nextStrike int, nextRecoverAt int64) error {
	if DB == nil || channelId <= 0 || strings.TrimSpace(modelName) == "" {
		return nil
	}
	ensureChannelModelAutoDisabledTable()
	shortReason := strings.TrimSpace(reason)
	if len(shortReason) > 400 {
		shortReason = shortReason[:400]
	}
	if nextStrike < 1 {
		nextStrike = 1
	}
	updates := map[string]any{
		"recover_at":   nextRecoverAt,
		"strike_count": nextStrike,
	}
	if shortReason != "" {
		updates["reason"] = shortReason
	}
	return DB.Model(&ChannelModelAutoDisabled{}).
		Where("channel_id = ? AND model = ?", channelId, strings.TrimSpace(modelName)).
		Updates(updates).Error
}

// CountRecentRealChannelModelSuccess 统计最近 windowSeconds 内该渠道模型的真实用户成功次数（排除模型测试），
// 用于避免对明明有正常流量的模型发起无意义自测。
func CountRecentRealChannelModelSuccess(channelId int, modelName string, windowSeconds int64) int64 {
	if LOG_DB == nil || channelId <= 0 || strings.TrimSpace(modelName) == "" || windowSeconds <= 0 {
		return 0
	}
	since := time.Now().Unix() - windowSeconds
	var cnt int64
	_ = LOG_DB.Table("logs").
		Where("created_at >= ? AND channel_id = ? AND model_name = ? AND type = ? AND token_name != ?",
			since, channelId, strings.TrimSpace(modelName), LogTypeConsume, "模型测试").
		Count(&cnt).Error
	return cnt
}

// RecoverChannelModel 测活成功后恢复渠道模型的启用状态并清理禁用记录
func RecoverChannelModel(channelId int, modelName string) error {
	modelName = strings.TrimSpace(modelName)
	if DB == nil || channelId <= 0 || modelName == "" {
		return nil
	}
	ensureChannelModelAutoDisabledTable()

	channelModelAutoDisableMu.Lock()
	defer channelModelAutoDisableMu.Unlock()

	var ch Channel
	channelEnabled := false
	hasModel := false
	if err := DB.Select("id, status, models").Where("id = ?", channelId).First(&ch).Error; err == nil {
		channelEnabled = ch.Status == common.ChannelStatusEnabled
		for _, m := range strings.Split(ch.Models, ",") {
			if strings.TrimSpace(m) == modelName {
				hasModel = true
				break
			}
		}
	}

	if channelEnabled && hasModel {
		if err := DB.Model(&Ability{}).
			Where("channel_id = ? AND model = ?", channelId, modelName).
			Update("enabled", true).Error; err != nil {
			return err
		}
		InitChannelCache()
	}
	return DB.Where("channel_id = ? AND model = ?", channelId, modelName).Delete(&ChannelModelAutoDisabled{}).Error
}

// DeleteChannelModelAutoDisabledRecord 移除单条自动禁用记录（渠道被删除或人工清理时使用）
func DeleteChannelModelAutoDisabledRecord(channelId int, modelName string) error {
	if DB == nil || channelId <= 0 || strings.TrimSpace(modelName) == "" {
		return nil
	}
	ensureChannelModelAutoDisabledTable()
	return DB.Where("channel_id = ? AND model = ?", channelId, strings.TrimSpace(modelName)).Delete(&ChannelModelAutoDisabled{}).Error
}

// RecentChannelModelFailSummary 最近窗口内单渠道单模型的成功/失败汇总
type RecentChannelModelFailSummary struct {
	ChannelId   int    `gorm:"column:channel_id"`
	ModelName   string `gorm:"column:model_name"`
	OkCount     int64  `gorm:"column:ok_count"`
	ErrCount    int64  `gorm:"column:err_count"`
	FirstErrAt  int64  `gorm:"column:first_err_at"`
	LastErrAt   int64  `gorm:"column:last_err_at"`
	LastOkAt    int64  `gorm:"column:last_ok_at"`
}

// QueryRecentChannelModelFailSummaries 查询过去 windowSeconds 内各 (channel_id, model_name) 的成败统计（用于重启恢复 10 分钟连续报错状态）
func QueryRecentChannelModelFailSummaries(windowSeconds int64) ([]RecentChannelModelFailSummary, error) {
	if LOG_DB == nil || DB == nil || windowSeconds <= 0 {
		return nil, nil
	}
	since := time.Now().Unix() - windowSeconds
	var rows []RecentChannelModelFailSummary
	err := LOG_DB.Table("logs").
		Select("channel_id, model_name, "+
			"COALESCE(SUM(CASE WHEN type = ? THEN 1 ELSE 0 END), 0) AS ok_count, "+
			"COALESCE(SUM(CASE WHEN type = ? THEN 1 ELSE 0 END), 0) AS err_count, "+
			"COALESCE(MIN(CASE WHEN type = ? THEN created_at ELSE NULL END), 0) AS first_err_at, "+
			"COALESCE(MAX(CASE WHEN type = ? THEN created_at ELSE NULL END), 0) AS last_err_at, "+
			"COALESCE(MAX(CASE WHEN type = ? THEN created_at ELSE NULL END), 0) AS last_ok_at",
			LogTypeConsume, LogTypeError, LogTypeError, LogTypeError, LogTypeConsume).
		Where("created_at >= ? AND channel_id > 0 AND model_name != '' AND type IN (?)", since, []int{LogTypeConsume, LogTypeError}).
		Group("channel_id, model_name").
		Having("COALESCE(SUM(CASE WHEN type = ? THEN 1 ELSE 0 END), 0) > 0", LogTypeError).
		Scan(&rows).Error
	return rows, err
}
