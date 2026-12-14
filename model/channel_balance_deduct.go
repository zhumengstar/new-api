package model

import (
	"fmt"
	"math"
	"strings"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/common"
)

// NormalizeChannelBaseURLForBalance normalizes a channel base_url for matching
// multiple channels that point to the same upstream site address.
func NormalizeChannelBaseURLForBalance(baseURL string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(baseURL)), "/")
}

// CollectSameAddressChannelIDs returns channelId along with any other channel IDs
// that share the same normalized non-empty base_url.
func CollectSameAddressChannelIDs(channelId int) []int {
	if channelId <= 0 {
		return nil
	}
	var baseURL string
	if ch, err := CacheGetChannel(channelId); err == nil && ch != nil {
		baseURL = ch.GetBaseURL()
	} else {
		var row Channel
		if err := DB.Select("id", "base_url").Where("id = ?", channelId).First(&row).Error; err == nil {
			baseURL = row.GetBaseURL()
		}
	}

	normURL := NormalizeChannelBaseURLForBalance(baseURL)
	if normURL == "" {
		return []int{channelId}
	}

	seen := map[int]bool{channelId: true}
	ids := []int{channelId}

	if common.MemoryCacheEnabled {
		channelSyncLock.RLock()
		for id, ch := range channelsIDM {
			if ch == nil || seen[id] {
				continue
			}
			if NormalizeChannelBaseURLForBalance(ch.GetBaseURL()) == normURL {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		channelSyncLock.RUnlock()
		return ids
	}

	var dbIDs []int
	if err := DB.Model(&Channel{}).
		Where("LOWER(TRIM(TRAILING '/' FROM TRIM(base_url))) = ?", normURL).
		Pluck("id", &dbIDs).Error; err == nil {
		for _, id := range dbIDs {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// DeductChannelBalanceByCost deducts costUSD from channelId (and any sibling
// channels sharing the same normalized base_url) when balance tracking has been
// initialized (balance_updated_time > 0).
func DeductChannelBalanceByCost(channelId int, costUSD float64) {
	if channelId <= 0 || costUSD <= 0 || math.IsNaN(costUSD) || math.IsInf(costUSD, 0) {
		return
	}
	targetIDs := CollectSameAddressChannelIDs(channelId)
	if len(targetIDs) == 0 {
		return
	}

	if DB != nil {
		if err := DB.Model(&Channel{}).
			Where("id IN ? AND balance_updated_time > 0 AND balance > 0", targetIDs).
			UpdateColumn("balance", gorm.Expr("GREATEST(balance - ?, 0)", costUSD)).Error; err != nil {
			common.SysLog(fmt.Sprintf("failed to deduct channel balance: channel_id=%d, targets=%v, cost=%.6f, err=%v", channelId, targetIDs, costUSD, err))
		}
	}

	if common.MemoryCacheEnabled {
		channelSyncLock.Lock()
		for _, id := range targetIDs {
			if ch, ok := channelsIDM[id]; ok && ch != nil && ch.BalanceUpdatedTime > 0 && ch.Balance > 0 {
				ch.Balance -= costUSD
				if ch.Balance < 0 {
					ch.Balance = 0
				}
			}
		}
		channelSyncLock.Unlock()
	}
}
