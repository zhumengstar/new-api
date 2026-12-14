package model

import (
	"sync"

	"github.com/QuantumNous/new-api/common"
)

// ScheduledTaskState stores persistent enable/disable state and latest run snapshot
// for every background scheduled task and anomaly monitor.
type ScheduledTaskState struct {
	TaskKey        string `json:"task_key" gorm:"primaryKey;size:64"`
	Name           string `json:"name" gorm:"size:128"`
	Category       string `json:"category" gorm:"size:32"`
	IntervalDesc   string `json:"interval_desc" gorm:"size:64"`
	Description    string `json:"description" gorm:"type:text"`
	Enabled        bool   `json:"enabled" gorm:"default:true"`
	LastStatus     string `json:"last_status" gorm:"size:16"`
	LastSummary    string `json:"last_summary" gorm:"type:text"`
	LastKeyInfo    string `json:"last_key_info" gorm:"type:text"`
	LastRunAt      int64  `json:"last_run_at"`
	LastDurationMs int64  `json:"last_duration_ms"`
	AnomalyCount   int    `json:"anomaly_count"`
	UpdatedAt      int64  `json:"updated_at"`
}

func (ScheduledTaskState) TableName() string {
	return "scheduled_task_states"
}

// ScheduledTaskRun stores per-execution timestamped history for clickable timeline inspection.
type ScheduledTaskRun struct {
	Id           uint   `json:"id" gorm:"primaryKey;autoIncrement"`
	TaskKey      string `json:"task_key" gorm:"index;size:64"`
	StartedAt    int64  `json:"started_at" gorm:"index"`
	DurationMs   int64  `json:"duration_ms"`
	Status       string `json:"status" gorm:"size:16"`
	Summary      string `json:"summary" gorm:"type:text"`
	KeyInfo      string `json:"key_info" gorm:"type:text"`
	Detail       string `json:"detail" gorm:"type:text"`
	AnomalyCount int    `json:"anomaly_count"`
}

func (ScheduledTaskRun) TableName() string {
	return "scheduled_task_runs"
}

var (
	scheduledTaskEnabledMu  sync.RWMutex
	scheduledTaskEnabledMap = map[string]bool{}
	scheduledTaskSeedOnce   sync.Once
)

func defaultScheduledTasks() []ScheduledTaskState {
	now := common.GetTimestamp()
	return []ScheduledTaskState{
		{
			TaskKey:      "anomaly_and_web_reverse_monitor",
			Name:         "全站异常与官逆/网页版拒答巡检",
			Category:     "anomaly",
			IntervalDesc: "每 5 分钟",
			Description:  "扫描近30分钟官逆/网页版短拒答率、502/503/限流报错峰值、负利润与长耗时超时异常，并记录示例请求号",
			Enabled:      true,
			LastStatus:   "ok",
			LastSummary:  "等待首次巡检",
			UpdatedAt:    now,
		},
		{
			TaskKey:      "channel_no_balance_probe",
			Name:         "爆红渠道金丝雀测活",
			Category:     "routing",
			IntervalDesc: "每 1 分钟",
			Description:  "每分钟对标记为无余额/爆红的启用渠道发起最小探测请求，恢复后自动重新加入调度",
			Enabled:      true,
			LastStatus:   "ok",
			LastSummary:  "运行中",
			UpdatedAt:    now,
		},
		{
			TaskKey:      "channel_model_auto_disable",
			Name:         "模型长超时/高报错熔断与复活",
			Category:     "routing",
			IntervalDesc: "每 30 秒",
			Description:  "检测连续超时/高报错模型并局部熔断冷却，到期后通过金丝雀探针自动恢复",
			Enabled:      true,
			LastStatus:   "ok",
			LastSummary:  "运行中",
			UpdatedAt:    now,
		},
		{
			TaskKey:      "per_call_threshold_autotuner",
			Name:         "按次输入阈值动态调优",
			Category:     "routing",
			IntervalDesc: "每 30 分钟",
			Description:  "根据近2小时交互Token分布动态计算并微调按次通道的最小输入阈值，最大化利润",
			Enabled:      true,
			LastStatus:   "ok",
			LastSummary:  "运行中",
			UpdatedAt:    now,
		},
		{
			TaskKey:      "upstream_source_balance_refresh",
			Name:         "上游来源成本与状态同步",
			Category:     "maintenance",
			IntervalDesc: "每 30 分钟",
			Description:  "同步上游来源站点信息与平台状态（已禁止覆盖手动渠道余额）",
			Enabled:      true,
			LastStatus:   "ok",
			LastSummary:  "运行中",
			UpdatedAt:    now,
		},
		{
			TaskKey:      "codex_credential_refresh",
			Name:         "Codex 凭据自动续期",
			Category:     "maintenance",
			IntervalDesc: "每 10 分钟",
			Description:  "定期检查即将过期的 Codex OAuth 凭据并自动刷新",
			Enabled:      true,
			LastStatus:   "ok",
			LastSummary:  "运行中",
			UpdatedAt:    now,
		},
		{
			TaskKey:      "subscription_quota_reset",
			Name:         "订阅周期额度重置",
			Category:     "maintenance",
			IntervalDesc: "每 1 分钟",
			Description:  "按日/周/月订阅周期自动重置用户订阅额度",
			Enabled:      true,
			LastStatus:   "ok",
			LastSummary:  "运行中",
			UpdatedAt:    now,
		},
	}
}

// EnsureScheduledTaskDefaults seeds default task definitions and hydrates the
// in-memory enablement map from DB.
func EnsureScheduledTaskDefaults() {
	if DB == nil {
		return
	}
	scheduledTaskSeedOnce.Do(func() {
		for _, def := range defaultScheduledTasks() {
			var existing ScheduledTaskState
			if err := DB.Where("task_key = ?", def.TaskKey).First(&existing).Error; err != nil {
				_ = DB.Create(&def).Error
			}
		}
		RefreshScheduledTaskEnabledCache()
	})
}

// RefreshScheduledTaskEnabledCache reloads enabled flags from DB into memory.
func RefreshScheduledTaskEnabledCache() {
	if DB == nil {
		return
	}
	var rows []ScheduledTaskState
	if err := DB.Select("task_key", "enabled").Find(&rows).Error; err != nil {
		return
	}
	scheduledTaskEnabledMu.Lock()
	for _, r := range rows {
		scheduledTaskEnabledMap[r.TaskKey] = r.Enabled
	}
	scheduledTaskEnabledMu.Unlock()
}

// IsScheduledTaskEnabled returns true unless the admin explicitly disabled taskKey.
func IsScheduledTaskEnabled(taskKey string) bool {
	if DB != nil {
		EnsureScheduledTaskDefaults()
	}
	scheduledTaskEnabledMu.RLock()
	enabled, ok := scheduledTaskEnabledMap[taskKey]
	scheduledTaskEnabledMu.RUnlock()
	if !ok {
		return true
	}
	return enabled
}

// SetScheduledTaskEnabled persists enable/disable state and updates the in-memory flag.
func SetScheduledTaskEnabled(taskKey string, enabled bool) error {
	EnsureScheduledTaskDefaults()
	now := common.GetTimestamp()
	updates := map[string]any{
		"enabled":    enabled,
		"updated_at": now,
	}
	if !enabled {
		updates["last_status"] = "stopped"
	}
	if DB != nil {
		if err := DB.Model(&ScheduledTaskState{}).Where("task_key = ?", taskKey).Updates(updates).Error; err != nil {
			return err
		}
	}
	scheduledTaskEnabledMu.Lock()
	scheduledTaskEnabledMap[taskKey] = enabled
	scheduledTaskEnabledMu.Unlock()
	return nil
}

// RecordScheduledTaskRun records a timestamped run and updates the task's latest snapshot.
func RecordScheduledTaskRun(taskKey, status, summary, keyInfoJSON, detailJSON string, anomalyCount int, durationMs int64) {
	if DB == nil || taskKey == "" {
		return
	}
	EnsureScheduledTaskDefaults()
	now := common.GetTimestamp()
	run := &ScheduledTaskRun{
		TaskKey:      taskKey,
		StartedAt:    now,
		DurationMs:   durationMs,
		Status:       status,
		Summary:      summary,
		KeyInfo:      keyInfoJSON,
		Detail:       detailJSON,
		AnomalyCount: anomalyCount,
	}
	_ = DB.Create(run).Error

	_ = DB.Model(&ScheduledTaskState{}).Where("task_key = ?", taskKey).Updates(map[string]any{
		"last_status":      status,
		"last_summary":     summary,
		"last_key_info":    keyInfoJSON,
		"last_run_at":      now,
		"last_duration_ms": durationMs,
		"anomaly_count":    anomalyCount,
		"updated_at":       now,
	}).Error

	// Keep at most 120 recent runs per task to keep the table lightweight.
	var cutoffID uint
	err := DB.Model(&ScheduledTaskRun{}).
		Select("id").
		Where("task_key = ?", taskKey).
		Order("id DESC").
		Offset(120).
		Limit(1).
		Scan(&cutoffID).Error
	if err == nil && cutoffID > 0 {
		_ = DB.Where("task_key = ? AND id <= ?", taskKey, cutoffID).Delete(&ScheduledTaskRun{}).Error
	}
}

// ListScheduledTaskStates returns all scheduled task states ordered by category & key.
func ListScheduledTaskStates() ([]ScheduledTaskState, error) {
	EnsureScheduledTaskDefaults()
	var rows []ScheduledTaskState
	err := DB.Order("CASE WHEN category = 'anomaly' THEN 0 WHEN category = 'routing' THEN 1 ELSE 2 END, task_key ASC").Find(&rows).Error
	return rows, err
}

// ListScheduledTaskRuns returns recent timestamped runs for a given task.
func ListScheduledTaskRuns(taskKey string, limit int) ([]ScheduledTaskRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var rows []ScheduledTaskRun
	err := DB.Where("task_key = ?", taskKey).Order("started_at DESC, id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}
