package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type WebReverseAnomalyItem struct {
	ChannelID        int      `json:"channel_id"`
	ChannelName      string   `json:"channel_name"`
	ModelName        string   `json:"model_name"`
	MappedModel      string   `json:"mapped_model"`
	IsWebReverse     bool     `json:"is_web_reverse"`
	TotalCount       int64    `json:"total_count"`
	ShortCount       int64    `json:"short_count"`
	ShortRatePct     float64  `json:"short_rate_pct"`
	AvgOutTokens     int64    `json:"avg_out_tokens"`
	SampleRequestIDs []string `json:"sample_request_ids"`
}

type ModelMismatchAnomalyItem struct {
	ChannelID             int      `json:"channel_id"`
	ChannelName           string   `json:"channel_name"`
	RequestedModel        string   `json:"requested_model"`
	UpstreamResponseModel string   `json:"upstream_response_model"`
	MismatchReason        string   `json:"mismatch_reason"`
	Count                 int64    `json:"count"`
	SampleRequestIDs      []string `json:"sample_request_ids"`
}

type ErrorSpikeItem struct {
	ChannelID int     `json:"channel_id"`
	ModelName string  `json:"model_name"`
	ErrorText string  `json:"error_text"`
	Count     int64   `json:"count"`
	AvgSec    float64 `json:"avg_sec"`
}

type AnomalyMonitorDetail struct {
	WindowMinutes          int                        `json:"window_minutes"`
	OkCount                int64                      `json:"ok_count"`
	ErrCount               int64                      `json:"err_count"`
	SuccessRatePct         float64                    `json:"success_rate_pct"`
	ProfitUSD              float64                    `json:"profit_usd"`
	LossCount              int64                      `json:"loss_count"`
	LossUSD                float64                    `json:"loss_usd"`
	HungTimeoutCount       int64                      `json:"hung_timeout_count"`
	WebReverseAnomalies    []WebReverseAnomalyItem    `json:"web_reverse_anomalies"`
	ModelMismatchAnomalies []ModelMismatchAnomalyItem `json:"model_mismatch_anomalies"`
	ErrorSpikes            []ErrorSpikeItem           `json:"error_spikes"`
}

const anomalyMonitorTaskKey = "anomaly_and_web_reverse_monitor"

// StartAnomalyAndWebReverseMonitor launches the 5-minute periodic anomaly and
// web-reverse ([官逆]/short refusal) scanner.
func StartAnomalyAndWebReverseMonitor() {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				common.SysError(fmt.Sprintf("anomaly monitor panic recovered: %v", r))
			}
		}()

		time.Sleep(20 * time.Second)
		if model.IsScheduledTaskEnabled(anomalyMonitorTaskKey) {
			_, _ = RunAnomalyAndWebReverseMonitorOnce()
		}

		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			if !model.IsScheduledTaskEnabled(anomalyMonitorTaskKey) {
				continue
			}
			_, _ = RunAnomalyAndWebReverseMonitorOnce()
		}
	}()
}

// RunAnomalyAndWebReverseMonitorOnce inspects the last 30 minutes of logs for
// web-reverse policy refusals ([官逆]/short outputs), error spikes, and deficits.
func RunAnomalyAndWebReverseMonitorOnce() (AnomalyMonitorDetail, error) {
	start := time.Now()
	detail := AnomalyMonitorDetail{WindowMinutes: 30}
	if model.DB == nil {
		return detail, fmt.Errorf("database not initialized")
	}

	cutoff := common.GetTimestamp() - 1800

	type overallRow struct {
		OkCnt   int64
		ErrCnt  int64
		ProfitQ int64
		LossCnt int64
		LossQ   int64
		HungCnt int64
	}
	var ov overallRow
	err := model.DB.Raw(`
		SELECT
			COUNT(*) FILTER (WHERE type = 2) AS ok_cnt,
			COUNT(*) FILTER (WHERE type = 5) AS err_cnt,
			COALESCE(SUM(profit_quota) FILTER (WHERE type = 2), 0) AS profit_q,
			COUNT(*) FILTER (WHERE type = 2 AND profit_quota < 0) AS loss_cnt,
			COALESCE(SUM(profit_quota) FILTER (WHERE type = 2 AND profit_quota < 0), 0) AS loss_q,
			COUNT(*) FILTER (WHERE type = 2 AND use_time >= 120) AS hung_cnt
		FROM logs
		WHERE created_at >= ?
	`, cutoff).Scan(&ov).Error
	if err != nil {
		model.RecordScheduledTaskRun(anomalyMonitorTaskKey, "error", fmt.Sprintf("巡检查询失败: %v", err), "{}", "{}", 1, time.Since(start).Milliseconds())
		return detail, err
	}

	detail.OkCount = ov.OkCnt
	detail.ErrCount = ov.ErrCnt
	if total := ov.OkCnt + ov.ErrCnt; total > 0 {
		detail.SuccessRatePct = float64(ov.OkCnt) / float64(total) * 100.0
	}
	detail.ProfitUSD = float64(ov.ProfitQ) / 500000.0
	detail.LossCount = ov.LossCnt
	detail.LossUSD = float64(ov.LossQ) / 500000.0
	detail.HungTimeoutCount = ov.HungCnt

	// 1. Detect web-reverse / [官逆] / high short-refusal anomalies on prompt_tokens >= 500
	type shortGroupRow struct {
		ChannelId  int
		ModelName  string
		TotalCount int64
		ShortCount int64
		AvgOut     int64
	}
	var shortRows []shortGroupRow
	_ = model.DB.Raw(`
		SELECT
			channel_id,
			model_name,
			COUNT(*) AS total_count,
			COUNT(*) FILTER (WHERE completion_tokens < 60) AS short_count,
			COALESCE(ROUND(AVG(completion_tokens))::bigint, 0) AS avg_out
		FROM logs
		WHERE type = 2 AND created_at >= ? AND prompt_tokens >= 500
		GROUP BY channel_id, model_name
		HAVING COUNT(*) >= 10
		   AND COUNT(*) FILTER (WHERE completion_tokens < 60) >= 5
		   AND (COUNT(*) FILTER (WHERE completion_tokens < 60)::float / COUNT(*)::float) >= 0.15
		ORDER BY short_count DESC
		LIMIT 15
	`, cutoff).Scan(&shortRows).Error

	for _, r := range shortRows {
		chName := fmt.Sprintf("channel#%d", r.ChannelId)
		mappedModel := r.ModelName
		if ch, chErr := model.CacheGetChannel(r.ChannelId); chErr == nil && ch != nil {
			chName = ch.Name
			if rawMap := ch.GetModelMapping(); rawMap != "" {
				var m map[string]string
				if json.Unmarshal([]byte(rawMap), &m) == nil {
					if mapped, ok := m[r.ModelName]; ok && mapped != "" {
						mappedModel = mapped
					}
				}
			}
		}
		lowerMapped := strings.ToLower(mappedModel + " " + chName)
		isWebRev := strings.Contains(lowerMapped, "官逆") ||
			strings.Contains(lowerMapped, "vt逆") ||
			strings.Contains(lowerMapped, "count-[官]") ||
			strings.Contains(lowerMapped, "web")

		var sampleIDs []string
		_ = model.DB.Raw(`
			SELECT request_id
			FROM logs
			WHERE type = 2 AND created_at >= ? AND channel_id = ? AND model_name = ?
			  AND prompt_tokens >= 500 AND completion_tokens < 60 AND request_id <> ''
			ORDER BY id DESC
			LIMIT 5
		`, cutoff, r.ChannelId, r.ModelName).Scan(&sampleIDs).Error

		ratePct := 0.0
		if r.TotalCount > 0 {
			ratePct = float64(r.ShortCount) / float64(r.TotalCount) * 100.0
		}
		detail.WebReverseAnomalies = append(detail.WebReverseAnomalies, WebReverseAnomalyItem{
			ChannelID:        r.ChannelId,
			ChannelName:      chName,
			ModelName:        r.ModelName,
			MappedModel:      mappedModel,
			IsWebReverse:     isWebRev,
			TotalCount:       r.TotalCount,
			ShortCount:       r.ShortCount,
			ShortRatePct:     ratePct,
			AvgOutTokens:     r.AvgOut,
			SampleRequestIDs: sampleIDs,
		})
	}

	// 2. Detect high error spikes (type=5, cnt >= 10 in last 30 mins)
	type errRow struct {
		ChannelId int
		ModelName string
		ErrorText string
		Count     int64
		AvgSec    float64
	}
	var errRows []errRow
	_ = model.DB.Raw(`
		SELECT
			channel_id,
			model_name,
			LEFT(content, 120) AS error_text,
			COUNT(*) AS count,
			COALESCE(ROUND(AVG(use_time)::numeric, 1)::float, 0) AS avg_sec
		FROM logs
		WHERE type = 5 AND created_at >= ?
		GROUP BY channel_id, model_name, LEFT(content, 120)
		HAVING COUNT(*) >= 10
		ORDER BY count DESC
		LIMIT 15
	`, cutoff).Scan(&errRows).Error

	for _, er := range errRows {
		detail.ErrorSpikes = append(detail.ErrorSpikes, ErrorSpikeItem{
			ChannelID: er.ChannelId,
			ModelName: er.ModelName,
			ErrorText: er.ErrorText,
			Count:     er.Count,
			AvgSec:    er.AvgSec,
		})
	}

	// 3. Detect upstream response model mismatch (user still got OriginModelName cleanly)
	type mismatchRow struct {
		ChannelId             int
		ModelName             string
		UpstreamResponseModel string
		MismatchReason        string
		Count                 int64
	}
	var mismatchRows []mismatchRow
	_ = model.DB.Raw(`
		SELECT
			channel_id,
			model_name,
			COALESCE(other::json->'admin_info'->>'upstream_response_model', '') AS upstream_response_model,
			COALESCE(other::json->'admin_info'->>'upstream_model_mismatch', '') AS mismatch_reason,
			COUNT(*) AS count
		FROM logs
		WHERE type = 2 AND created_at >= ? AND other LIKE '%upstream_model_mismatch%'
		GROUP BY channel_id, model_name, other::json->'admin_info'->>'upstream_response_model', other::json->'admin_info'->>'upstream_model_mismatch'
		HAVING COUNT(*) >= 1
		ORDER BY count DESC
		LIMIT 15
	`, cutoff).Scan(&mismatchRows).Error

	for _, mr := range mismatchRows {
		if mr.MismatchReason == "" {
			continue
		}
		chName := fmt.Sprintf("channel#%d", mr.ChannelId)
		if ch, chErr := model.CacheGetChannel(mr.ChannelId); chErr == nil && ch != nil {
			chName = ch.Name
		}
		var sampleIDs []string
		_ = model.DB.Raw(`
			SELECT request_id
			FROM logs
			WHERE type = 2 AND created_at >= ? AND channel_id = ? AND model_name = ?
			  AND other LIKE '%upstream_model_mismatch%' AND request_id <> ''
			ORDER BY id DESC
			LIMIT 5
		`, cutoff, mr.ChannelId, mr.ModelName).Scan(&sampleIDs).Error

		detail.ModelMismatchAnomalies = append(detail.ModelMismatchAnomalies, ModelMismatchAnomalyItem{
			ChannelID:             mr.ChannelId,
			ChannelName:           chName,
			RequestedModel:        mr.ModelName,
			UpstreamResponseModel: mr.UpstreamResponseModel,
			MismatchReason:        mr.MismatchReason,
			Count:                 mr.Count,
			SampleRequestIDs:      sampleIDs,
		})
	}

	anomalyCount := len(detail.WebReverseAnomalies) + len(detail.ModelMismatchAnomalies) + len(detail.ErrorSpikes)
	if detail.LossUSD <= -0.5 {
		anomalyCount++
	}

	status := "ok"
	if anomalyCount > 0 {
		status = "warn"
	}

	summary := fmt.Sprintf("30m 成功率 %.1f%% (%d/%d), 净利 $%.2f, 亏损 %d 笔($%.2f), 模型不一致 %d 项, 官逆/短拒答 %d 项, 报错峰值 %d 项",
		detail.SuccessRatePct, detail.OkCount, detail.OkCount+detail.ErrCount,
		detail.ProfitUSD, detail.LossCount, detail.LossUSD,
		len(detail.ModelMismatchAnomalies), len(detail.WebReverseAnomalies), len(detail.ErrorSpikes))

	keyInfoBytes, _ := json.Marshal(map[string]any{
		"success_rate_pct":     fmt.Sprintf("%.1f%%", detail.SuccessRatePct),
		"profit_usd":           fmt.Sprintf("$%.2f", detail.ProfitUSD),
		"loss_usd":             fmt.Sprintf("$%.2f", detail.LossUSD),
		"model_mismatches":     len(detail.ModelMismatchAnomalies),
		"web_reverse_warnings": len(detail.WebReverseAnomalies),
		"error_spikes":         len(detail.ErrorSpikes),
		"hung_timeouts":        detail.HungTimeoutCount,
	})
	detailBytes, _ := json.Marshal(detail)

	model.RecordScheduledTaskRun(
		anomalyMonitorTaskKey,
		status,
		summary,
		string(keyInfoBytes),
		string(detailBytes),
		anomalyCount,
		time.Since(start).Milliseconds(),
	)
	return detail, nil
}
