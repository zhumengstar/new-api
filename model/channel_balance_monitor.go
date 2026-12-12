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
)

// GetChannelNoBalanceMap 基于近 24 小时日志动态评估上游无余额的渠道（15s 缓存实时刷新）。
// 仅当某渠道在近 24 小时出现明确余额/额度不足报错，且其后没有任何成功消费记录时，才会返回 true。
func GetChannelNoBalanceMap() map[int]string {
	now := time.Now()
	channelNoBalanceMu.RLock()
	fresh := !channelNoBalanceCachedAt.IsZero() && now.Sub(channelNoBalanceCachedAt) < channelNoBalanceCacheTTL
	cur := channelNoBalanceMap
	channelNoBalanceMu.RUnlock()
	if fresh {
		return cur
	}

	channelNoBalanceMu.Lock()
	if !channelNoBalanceCachedAt.IsZero() && now.Sub(channelNoBalanceCachedAt) < channelNoBalanceCacheTTL {
		cur = channelNoBalanceMap
		channelNoBalanceMu.Unlock()
		return cur
	}
	if channelNoBalanceFetching {
		cur = channelNoBalanceMap
		channelNoBalanceMu.Unlock()
		return cur
	}
	channelNoBalanceFetching = true
	channelNoBalanceMu.Unlock()

	next := queryChannelNoBalanceFromLogs()

	channelNoBalanceMu.Lock()
	channelNoBalanceMap = next
	channelNoBalanceCachedAt = time.Now()
	channelNoBalanceFetching = false
	channelNoBalanceMu.Unlock()
	return next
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
