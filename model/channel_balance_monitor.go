package model

import (
	"sync"
	"time"
)

const (
	channelNoBalanceCacheTTL = 15 * time.Second
	channelNoBalanceLookback = 24 * 60 * 60 // 仅评估近 24 小时日志
)

var (
	channelNoBalanceMu       sync.RWMutex
	channelNoBalanceCachedAt time.Time
	channelNoBalanceMap      = make(map[int]string)
	channelNoBalanceFetching bool
	// liveNoBalanceMap 内存实时记录上游无余额事件，即使「报错日志」DB 开关关闭也能立即爆红
	liveNoBalanceMap = make(map[int]string)
)

// RecordChannelBalanceExhausted 在请求命中上游余额不足时立即标记该渠道为无余额状态（不依赖报错日志入库开关）。
func RecordChannelBalanceExhausted(channelId int, reason string) {
	if channelId <= 0 {
		return
	}
	if len(reason) > 160 {
		reason = reason[:160]
	}
	if reason == "" {
		reason = "上游余额不足"
	}
	channelNoBalanceMu.Lock()
	liveNoBalanceMap[channelId] = reason
	channelNoBalanceMap[channelId] = reason
	channelNoBalanceMu.Unlock()
}

// ClearChannelBalanceExhausted 当某渠道有新的成功消费时，立即清除其无余额红标（充值后自动恢复）。
func ClearChannelBalanceExhausted(channelId int) {
	if channelId <= 0 {
		return
	}
	channelNoBalanceMu.Lock()
	delete(liveNoBalanceMap, channelId)
	delete(channelNoBalanceMap, channelId)
	channelNoBalanceMu.Unlock()
}

// GetChannelNoBalanceMap 合并内存实时无余额标记与近 24 小时日志动态评估（15s 缓存实时刷新）。
func GetChannelNoBalanceMap() map[int]string {
	now := time.Now()
	channelNoBalanceMu.RLock()
	fresh := !channelNoBalanceCachedAt.IsZero() && now.Sub(channelNoBalanceCachedAt) < channelNoBalanceCacheTTL
	cur := make(map[int]string, len(channelNoBalanceMap)+len(liveNoBalanceMap))
	for k, v := range channelNoBalanceMap {
		cur[k] = v
	}
	for k, v := range liveNoBalanceMap {
		cur[k] = v
	}
	channelNoBalanceMu.RUnlock()
	if fresh {
		return cur
	}

	channelNoBalanceMu.Lock()
	if !channelNoBalanceCachedAt.IsZero() && now.Sub(channelNoBalanceCachedAt) < channelNoBalanceCacheTTL {
		out := make(map[int]string, len(channelNoBalanceMap)+len(liveNoBalanceMap))
		for k, v := range channelNoBalanceMap {
			out[k] = v
		}
		for k, v := range liveNoBalanceMap {
			out[k] = v
		}
		channelNoBalanceMu.Unlock()
		return out
	}
	if channelNoBalanceFetching {
		out := make(map[int]string, len(channelNoBalanceMap)+len(liveNoBalanceMap))
		for k, v := range channelNoBalanceMap {
			out[k] = v
		}
		for k, v := range liveNoBalanceMap {
			out[k] = v
		}
		channelNoBalanceMu.Unlock()
		return out
	}
	channelNoBalanceFetching = true
	channelNoBalanceMu.Unlock()

	next := queryChannelNoBalanceFromLogs()

	channelNoBalanceMu.Lock()
	for k, v := range liveNoBalanceMap {
		next[k] = v
	}
	channelNoBalanceMap = next
	channelNoBalanceCachedAt = time.Now()
	channelNoBalanceFetching = false
	out := make(map[int]string, len(next))
	for k, v := range next {
		out[k] = v
	}
	channelNoBalanceMu.Unlock()
	return out
}

func queryChannelNoBalanceFromLogs() map[int]string {
	result := make(map[int]string)
	if LOG_DB == nil {
		return result
	}
	since := time.Now().Unix() - channelNoBalanceLookback
	type row struct {
		ChannelId int    `gorm:"column:channel_id"`
		LastErrAt int64  `gorm:"column:last_err_at"`
		SampleErr string `gorm:"column:sample_err"`
		LastOkAt  int64  `gorm:"column:last_ok_at"`
	}
	var rows []row
	sql := `
WITH bal_err AS (
  SELECT
    channel_id,
    max(created_at) AS last_err_at,
    max(left(content, 160)) AS sample_err
  FROM logs
  WHERE created_at >= ?
    AND type = ?
    AND channel_id > 0
    AND (
      content LIKE '%余额不足%'
      OR content LIKE '%额度不足%'
      OR lower(content) LIKE '%insufficient user quota%'
      OR lower(content) LIKE '%insufficient balance%'
      OR lower(content) LIKE '%insufficient account balance%'
      OR lower(content) LIKE '%credit balance is too low%'
      OR lower(content) LIKE '%not enough quota%'
      OR content LIKE '%status_code=402%'
    )
  GROUP BY channel_id
),
last_ok AS (
  SELECT channel_id, max(created_at) AS last_ok_at
  FROM logs
  WHERE created_at >= ?
    AND type = ?
    AND channel_id > 0
  GROUP BY channel_id
)
SELECT
  b.channel_id,
  b.last_err_at,
  b.sample_err,
  COALESCE(o.last_ok_at, 0) AS last_ok_at
FROM bal_err b
LEFT JOIN last_ok o ON o.channel_id = b.channel_id
WHERE o.last_ok_at IS NULL OR b.last_err_at > o.last_ok_at
`
	if err := LOG_DB.Raw(sql, since, LogTypeError, since, LogTypeConsume).Scan(&rows).Error; err != nil {
		return result
	}
	for _, r := range rows {
		if r.ChannelId > 0 {
			result[r.ChannelId] = r.SampleErr
		}
	}
	return result
}
