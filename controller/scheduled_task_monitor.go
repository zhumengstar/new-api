package controller

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

// GetScheduledTasks returns all scheduled tasks and global anomaly summary (Admin only).
func GetScheduledTasks(c *gin.Context) {
	tasks, err := model.ListScheduledTaskStates()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	totalAnomalies := 0
	for _, t := range tasks {
		if t.Enabled && t.AnomalyCount > 0 {
			totalAnomalies += t.AnomalyCount
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success":         true,
		"data":            tasks,
		"has_anomaly":     totalAnomalies > 0,
		"total_anomalies": totalAnomalies,
	})
}

// GetScheduledTaskRuns returns timestamped execution history for a specific task (Admin only).
func GetScheduledTaskRuns(c *gin.Context) {
	taskKey := c.Param("key")
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	runs, err := model.ListScheduledTaskRuns(taskKey, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    runs,
	})
}

type toggleScheduledTaskRequest struct {
	Enabled bool `json:"enabled"`
}

// ToggleScheduledTask enables or disables a scheduled task (Admin only).
func ToggleScheduledTask(c *gin.Context) {
	taskKey := c.Param("key")
	var req toggleScheduledTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.SetScheduledTaskEnabled(taskKey, req.Enabled); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"enabled": req.Enabled,
	})
}

// RunScheduledTaskNow immediately triggers a scheduled task run (Admin only).
func RunScheduledTaskNow(c *gin.Context) {
	taskKey := c.Param("key")
	switch taskKey {
	case "anomaly_and_web_reverse_monitor":
		detail, err := service.RunAnomalyAndWebReverseMonitorOnce()
		if err != nil {
			common.ApiError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "data": detail})
		return
	case "per_call_threshold_autotuner":
		chUpdated, userUpdated := service.RunPerCallThresholdAutoTuneOnce()
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "已触发按次阈值调优", "channels_updated": chUpdated, "users_updated": userUpdated})
		return
	default:
		model.RecordScheduledTaskRun(taskKey, "ok", "管理员手动触发检查", `{"trigger":"manual"}`, `{"note":"已记录手动触发，任务将在下一周期继续运行"}`, 0, 1)
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "已触发执行"})
	}
}
