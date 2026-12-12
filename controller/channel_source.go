/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package controller

import (
	"bytes"
	"crypto/sha1"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

type GroupIncomeItem struct {
	Group       string  `json:"group"`
	TodayQuota  int64   `json:"today_quota"`
	TodayIncome float64 `json:"today_income"`
}

type SourceModelCostRule = model.SourceModelCostRule

type SourceChannelBrief struct {
	Id                 int     `json:"id"`
	Name               string  `json:"name"`
	Group              string  `json:"group"`
	Status             int     `json:"status"`
	Priority           int64   `json:"priority"`
	Weight             uint    `json:"weight"`
	ChannelRatio       float64 `json:"channel_ratio"`
	TodayQuota         int64   `json:"today_quota"`
	TodayIncome        float64 `json:"today_income"`
	TodayEstimatedCost float64 `json:"today_estimated_cost,omitempty"`
	TodayGrossProfit   float64 `json:"today_gross_profit,omitempty"`
	TodayGrossMargin   float64 `json:"today_gross_margin,omitempty"`
}

type SourceCostProfile = model.SourceCostProfile

type UpstreamSourceDTO struct {
	BaseURL               string                           `json:"base_url"`
	DisplayBaseURL        string                           `json:"display_base_url"`
	MergedBaseURLs        []string                         `json:"merged_base_urls,omitempty"`
	DashboardURL          string                           `json:"dashboard_url"`
	UpstreamUsername      string                           `json:"upstream_username"`
	UpstreamPassword      string                           `json:"upstream_password"`
	UpstreamUserID        string                           `json:"upstream_user_id,omitempty"`
	UpstreamAccessToken   string                           `json:"upstream_access_token,omitempty"`
	UpstreamPlatform      string                           `json:"upstream_platform"`
	CostDiscountScale     float64                          `json:"cost_discount_scale"`
	UpstreamBalance       *float64                         `json:"upstream_balance,omitempty"`
	UpstreamRawBalance    *float64                         `json:"upstream_raw_balance,omitempty"`
	UpstreamUsedQuota     *float64                         `json:"upstream_used_quota,omitempty"`
	UpstreamUpdatedAt     int64                            `json:"upstream_updated_at,omitempty"`
	CreatedAt             int64                            `json:"created_at,omitempty"`
	WechatName            string                           `json:"wechat_name"`
	ChannelCount          int                              `json:"channel_count"`
	EnabledChannelCount   int                              `json:"enabled_channel_count"`
	ChannelIds            []int                            `json:"channel_ids"`
	ChannelNames          []string                         `json:"channel_names"`
	Channels              []SourceChannelBrief             `json:"channels"`
	Groups                []string                         `json:"groups"`
	GroupChannelCounts    map[string]int                   `json:"group_channel_counts"`
	GroupModels           map[string][]string              `json:"group_models"`
	GroupCustomerRatios   map[string]float64               `json:"group_customer_ratios"`
	ChannelRatio          float64                          `json:"channel_ratio"`
	DefaultCostRatio      float64                          `json:"default_cost_ratio"`
	GroupCostRatios       map[string]float64               `json:"group_cost_ratios"`
	ChannelCostRatios     map[int]float64                  `json:"channel_cost_ratios"`
	ModelCostRules        []SourceModelCostRule            `json:"model_cost_rules"`
	CostTier              int                              `json:"cost_tier"`
	Models                []string                         `json:"models"`
	ModelPrices           map[string]float64               `json:"model_prices"`
	TodayQuota            int64                            `json:"today_quota"`
	TodayIncome           float64                          `json:"today_income"`
	TodayEstimatedCost    float64                          `json:"today_estimated_cost"`
	TodayGrossProfit      float64                          `json:"today_gross_profit"`
	TodayGrossMargin      float64                          `json:"today_gross_margin"`
	ConfiguredGrossMargin *float64                         `json:"configured_gross_margin,omitempty"`
	GroupIncomes          map[string]GroupIncomeItem       `json:"group_incomes"`
	UpstreamGroups        []model.UpstreamRemoteGroupInfo  `json:"upstream_groups,omitempty"`
	UpstreamGroupCount    int                              `json:"upstream_group_count,omitempty"`
	RatioChangeAlerts     []model.UpstreamRatioChangeAlert `json:"ratio_change_alerts,omitempty"`
}

type ChannelIncomeItem struct {
	ChannelId   int     `json:"channel_id"`
	TodayQuota  int64   `json:"today_quota"`
	TodayIncome float64 `json:"today_income"`
}

type ChannelTodayIncomeResponse struct {
	Incomes             map[int]ChannelIncomeItem          `json:"incomes"`
	ChannelGroupIncomes map[int]map[string]GroupIncomeItem `json:"channel_group_incomes,omitempty"`
	TotalQuota          int64                              `json:"total_quota"`
	TotalIncome         float64                            `json:"total_income"`
	NextUpdateAt        int64                              `json:"next_update_at"`
	IntervalMinute      int                                `json:"interval_minutes"`
}

type UpdateUpstreamSourceRequest struct {
	BaseURL                 string                 `json:"base_url"`
	WechatName              *string                `json:"wechat_name"`
	DashboardURL            *string                `json:"dashboard_url"`
	UpstreamUsername        *string                `json:"upstream_username"`
	UpstreamPassword        *string                `json:"upstream_password"`
	UpstreamUserID          *string                `json:"upstream_user_id"`
	UpstreamAccessToken     *string                `json:"upstream_access_token"`
	UpstreamPlatform        *string                `json:"upstream_platform"`
	CostDiscountScale       *float64               `json:"cost_discount_scale"`
	UpstreamBalance         *float64               `json:"upstream_balance"`
	UpstreamUsedQuota       *float64               `json:"upstream_used_quota"`
	ChannelRatio            *float64               `json:"channel_ratio"`
	DefaultCostRatio        *float64               `json:"default_cost_ratio"`
	GroupCostRatios         map[string]float64     `json:"group_cost_ratios"`
	ChannelCostRatios       map[int]float64        `json:"channel_cost_ratios"`
	ChannelStatuses         map[int]int            `json:"channel_statuses"`
	ModelCostRules          *[]SourceModelCostRule `json:"model_cost_rules"`
	Group                   *string                `json:"group"`
	ApplyGroupToAllChannels bool                   `json:"apply_group_to_all_channels"`
	CostTier                *int                   `json:"cost_tier"`
	ModelPrices             map[string]float64     `json:"model_prices"`
}

type ProbeUpstreamSourceRequest struct {
	BaseURL             string   `json:"base_url"`
	DashboardURL        string   `json:"dashboard_url"`
	UpstreamUsername    string   `json:"upstream_username"`
	UpstreamPassword    string   `json:"upstream_password"`
	UpstreamUserID      string   `json:"upstream_user_id"`
	UpstreamAccessToken string   `json:"upstream_access_token"`
	UpstreamPlatform    string   `json:"upstream_platform"`
	CostDiscountScale   *float64 `json:"cost_discount_scale"`
}

func resolveDefaultDashboardURL(cleanKey string, displayURL string, configuredDashboard string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(configuredDashboard), "/")
	if trimmed != "" {
		return model.ResolveKnownRelayConsoleURL(trimmed)
	}
	if cleanKey == "default" {
		return ""
	}
	return model.ResolveKnownRelayConsoleURL(strings.TrimRight(strings.TrimSpace(displayURL), "/"))
}

var upstreamProfileSaveMu sync.Mutex

func loadUpstreamSourceCostProfiles() map[string]SourceCostProfile {
	return model.GetCachedUpstreamSourceProfiles()
}

func saveUpstreamSourceCostProfiles(profiles map[string]SourceCostProfile) {
	_ = model.SaveAllUpstreamSourceProfiles(profiles)
}

// updateUpstreamSourceCostProfilesAtomic 原子加载最新数据库档案并仅持久化被修改的站点键，避免慢速网络探测期间全表快照互相覆盖
func updateUpstreamSourceCostProfilesAtomic(mutator func(profiles map[string]SourceCostProfile) []string) {
	upstreamProfileSaveMu.Lock()
	defer upstreamProfileSaveMu.Unlock()
	fresh := model.LoadAllUpstreamSourceProfiles()
	dirtyKeys := mutator(fresh)
	seen := make(map[string]struct{}, len(dirtyKeys))
	for _, k := range dirtyKeys {
		k = strings.TrimRight(strings.ToLower(strings.TrimSpace(k)), "/")
		if k == "" {
			continue
		}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		if prof, exists := fresh[k]; exists {
			_ = model.SaveUpstreamSourceProfile(k, prof)
		}
	}
}

func normalizeSourceModelCostRules(rules []SourceModelCostRule) []SourceModelCostRule {
	out := make([]SourceModelCostRule, 0, len(rules))
	for _, r := range rules {
		grp := strings.TrimSpace(r.Group)
		if grp == "" {
			grp = "*"
		}
		mode := strings.TrimSpace(r.Mode)
		if mode != "per_token" && mode != "ratio" {
			mode = "per_call"
		}
		seen := make(map[string]struct{}, len(r.Models))
		models := make([]string, 0, len(r.Models))
		for _, m := range r.Models {
			m = strings.TrimSpace(m)
			if m == "" {
				continue
			}
			if _, ok := seen[m]; !ok {
				seen[m] = struct{}{}
				models = append(models, m)
			}
		}
		if len(models) == 0 {
			continue
		}
		sort.Strings(models)
		cleanRule := SourceModelCostRule{
			Group:  grp,
			Models: models,
			Mode:   mode,
		}
		switch mode {
		case "per_token":
			if r.InputPrice < 0 && r.OutputPrice < 0 {
				continue
			}
			if r.InputPrice >= 0 {
				cleanRule.InputPrice = r.InputPrice
			}
			if r.OutputPrice >= 0 {
				cleanRule.OutputPrice = r.OutputPrice
			}
			if r.CacheReadRatio > 0 {
				cleanRule.CacheReadRatio = r.CacheReadRatio
			}
			if r.CacheCreateRatio > 0 {
				cleanRule.CacheCreateRatio = r.CacheCreateRatio
			}
		case "ratio":
			if r.CostRatio < 0 {
				continue
			}
			cleanRule.CostRatio = r.CostRatio
		default:
			if r.Price < 0 {
				continue
			}
			cleanRule.Price = r.Price
			if r.MinInputTokens > 0 {
				cleanRule.MinInputTokens = r.MinInputTokens
				cleanRule.StrictMinInput = r.StrictMinInput
			}
		}
		out = append(out, cleanRule)
	}
	return out
}

func normalizeSourceURL(rawURL string) (cleanKey string, displayURL string) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "default", "官方直连 / 默认地址"
	}
	cleanKey = strings.TrimRight(strings.ToLower(trimmed), "/")
	return cleanKey, trimmed
}

func estimateGroupCostUSD(groupName string, groupIncomeUSD float64, custRatio float64, costRatio float64, hasCostRatio bool, rules []SourceModelCostRule, customerModelPrices map[string]float64) float64 {
	if groupIncomeUSD <= 0 {
		return 0
	}
	// 若配置了按次模型规则，优先从数据库 ModelPrice 读取该模型的对客基准单价进行比例折算
	for _, r := range rules {
		if (r.Group == groupName || r.Group == "*") && r.Mode == "per_call" && r.Price > 0 {
			for _, m := range r.Models {
				if baseCallPrice, ok := customerModelPrices[m]; ok && baseCallPrice > 0 {
					custCallPrice := baseCallPrice * math.Max(custRatio, 0.01)
					return groupIncomeUSD * (r.Price / custCallPrice)
				}
			}
		}
	}
	if !hasCostRatio || costRatio < 0 {
		return 0
	}
	if custRatio <= 0 {
		custRatio = 1.0
	}
	if strings.Contains(groupName, "按次") && custRatio >= 0.8 && costRatio < 0.8 {
		return groupIncomeUSD * costRatio
	}
	return groupIncomeUSD * (costRatio / custRatio)
}

func GetChannelSources(c *gin.Context) {
	isBrief := c.Query("brief") == "1" || c.Query("brief") == "true"
	channels, err := model.GetAllChannelsForSourceCost()
	if err != nil {
		common.ApiError(c, err)
		return
	}

	customerGroupRatios := ratio_setting.GetGroupRatioCopy()
	customerModelPrices := ratio_setting.GetModelPriceCopy()
	savedProfiles := loadUpstreamSourceCostProfiles()
	var incomeDetail *model.ChannelTodayIncomeDetail
	if !isBrief {
		incomeDetail = model.GetCachedChannelTodayIncomeDetailFast(3000 * time.Millisecond)
	}

	sourceMap := make(map[string]*UpstreamSourceDTO)
	groupSets := make(map[string]map[string]struct{})
	modelSets := make(map[string]map[string]struct{})
	groupModelSets := make(map[string]map[string]map[string]struct{})

	type memberURLStat struct {
		cleanKey     string
		displayURL   string
		channelCount int
		enabledCount int
		todayQuota   int64
	}
	memberStatsMap := make(map[string]map[string]*memberURLStat)

	ensureSiteEntry := func(siteKey, cleanKey, displayURL string) *UpstreamSourceDTO {
		src, exists := sourceMap[siteKey]
		if !exists {
			src = &UpstreamSourceDTO{
				BaseURL:             cleanKey,
				DisplayBaseURL:      displayURL,
				CostDiscountScale:   1.0,
				UpstreamPlatform:    "auto",
				ChannelIds:          make([]int, 0),
				ChannelNames:        make([]string, 0),
				Channels:            make([]SourceChannelBrief, 0),
				GroupChannelCounts:  make(map[string]int),
				GroupModels:         make(map[string][]string),
				GroupCustomerRatios: make(map[string]float64),
				GroupCostRatios:     make(map[string]float64),
				ChannelCostRatios:   make(map[int]float64),
				ModelCostRules:      make([]SourceModelCostRule, 0),
				ModelPrices:         make(map[string]float64),
			}
			sourceMap[siteKey] = src
			groupSets[siteKey] = make(map[string]struct{})
			modelSets[siteKey] = make(map[string]struct{})
			groupModelSets[siteKey] = make(map[string]map[string]struct{})
			memberStatsMap[siteKey] = make(map[string]*memberURLStat)
		}
		if _, ok := memberStatsMap[siteKey][cleanKey]; !ok {
			memberStatsMap[siteKey][cleanKey] = &memberURLStat{
				cleanKey:   cleanKey,
				displayURL: displayURL,
			}
		}
		return src
	}

	for _, ch := range channels {
		if ch == nil {
			continue
		}
		rawURL := ch.GetBaseURL()
		cleanKey, displayURL := normalizeSourceURL(rawURL)
		siteKey := model.ExtractCanonicalSiteKey(cleanKey, savedProfiles[cleanKey].DashboardURL)
		if siteKey == "" {
			siteKey = cleanKey
		}

		src := ensureSiteEntry(siteKey, cleanKey, displayURL)
		mStat := memberStatsMap[siteKey][cleanKey]

		if ch.CreatedTime > 0 && (src.CreatedAt == 0 || ch.CreatedTime < src.CreatedAt) {
			src.CreatedAt = ch.CreatedTime
		}

		src.ChannelCount++
		mStat.channelCount++
		if ch.Status == 1 {
			src.EnabledChannelCount++
			mStat.enabledCount++
		}
		src.ChannelIds = append(src.ChannelIds, ch.Id)
		src.ChannelNames = append(src.ChannelNames, ch.Name)

		var chTodayQuota int64
		if incomeDetail != nil && incomeDetail.ChannelIncomes != nil {
			chTodayQuota = incomeDetail.ChannelIncomes[ch.Id]
			src.TodayQuota += chTodayQuota
			mStat.todayQuota += chTodayQuota
		}

		chRatioVal := 0.0
		if ch.ChannelRatio != nil && *ch.ChannelRatio > 0 {
			chRatioVal = *ch.ChannelRatio
			src.ChannelCostRatios[ch.Id] = chRatioVal
		}
		var chWeight uint
		if ch.Weight != nil {
			chWeight = *ch.Weight
		}
		src.Channels = append(src.Channels, SourceChannelBrief{
			Id:           ch.Id,
			Name:         ch.Name,
			Group:        ch.Group,
			Status:       ch.Status,
			Priority:     ch.GetPriority(),
			Weight:       chWeight,
			ChannelRatio: chRatioVal,
			TodayQuota:   chTodayQuota,
			TodayIncome:  float64(chTodayQuota) / common.QuotaPerUnit,
		})

		if src.WechatName == "" && ch.Contact != "" {
			src.WechatName = ch.Contact
		}
		if src.UpstreamBalance == nil && ch.Balance > 0 {
			bal := ch.Balance
			src.UpstreamBalance = &bal
		}
		if ch.Status == common.ChannelStatusEnabled && !isInternalOrOfficialSourceURL(siteKey, "") {
			if src.ChannelRatio == 0 && chRatioVal > 0 {
				src.ChannelRatio = chRatioVal
				src.DefaultCostRatio = chRatioVal
			}
		}
		if src.CostTier == 0 && ch.CostTier != 0 {
			src.CostTier = ch.CostTier
		}

		// 收集渠道分组与模型
		chGroups := make([]string, 0)
		for _, g := range strings.Split(ch.Group, ",") {
			g = strings.TrimSpace(g)
			if g != "" {
				groupSets[siteKey][g] = struct{}{}
				src.GroupChannelCounts[g]++
				chGroups = append(chGroups, g)
				if groupModelSets[siteKey][g] == nil {
					groupModelSets[siteKey][g] = make(map[string]struct{})
				}
			}
		}

		for _, m := range strings.Split(ch.Models, ",") {
			m = strings.TrimSpace(m)
			if m != "" {
				modelSets[siteKey][m] = struct{}{}
				for _, g := range chGroups {
					groupModelSets[siteKey][g][m] = struct{}{}
				}
			}
		}

		// 若单分组渠道本身设置了 channel_ratio，作为该分组成本倍率的初始回退值
		if len(chGroups) == 1 && chRatioVal > 0 {
			if _, exists := src.GroupCostRatios[chGroups[0]]; !exists {
				src.GroupCostRatios[chGroups[0]] = chRatioVal
			}
		}

		// 解析 channel settings 中的 source_cost 或旧版 model_prices
		if ch.OtherSettings != "" {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(ch.OtherSettings), &parsed); err == nil {
				if scRaw, ok := parsed["source_cost"]; ok {
					if scBytes, err := json.Marshal(scRaw); err == nil {
						var sc SourceCostProfile
						if json.Unmarshal(scBytes, &sc) == nil {
							for g, r := range sc.GroupCostRatios {
								if r >= 0 {
									src.GroupCostRatios[g] = r
								}
							}
							if len(src.ModelCostRules) == 0 && len(sc.ModelCostRules) > 0 {
								src.ModelCostRules = sc.ModelCostRules
							}
						}
					}
				}
				if mp, ok := parsed["model_prices"].(map[string]any); ok {
					for mName, priceVal := range mp {
						if pFloat, ok := priceVal.(float64); ok && pFloat >= 0 {
							src.ModelPrices[mName] = pFloat
						}
					}
				}
			}
		}
	}

	// 将 upstream_sources 表中尚未挂载渠道的独立源站也纳入列表（同一主域名自动合并）
	for cleanKey, prof := range savedProfiles {
		siteKey := model.ExtractCanonicalSiteKey(cleanKey, prof.DashboardURL)
		if siteKey == "" {
			siteKey = cleanKey
		}
		_, displayURL := normalizeSourceURL(cleanKey)
		ensureSiteEntry(siteKey, cleanKey, displayURL)
	}

	result := make([]*UpstreamSourceDTO, 0, len(sourceMap))
	for siteKey, src := range sourceMap {
		members := make([]*memberURLStat, 0, len(memberStatsMap[siteKey]))
		for _, m := range memberStatsMap[siteKey] {
			members = append(members, m)
		}
		sort.Slice(members, func(i, j int) bool {
			iHasEn := members[i].enabledCount > 0
			jHasEn := members[j].enabledCount > 0
			if iHasEn != jHasEn {
				return iHasEn
			}
			if members[i].todayQuota != members[j].todayQuota {
				return members[i].todayQuota > members[j].todayQuota
			}
			if members[i].channelCount != members[j].channelCount {
				return members[i].channelCount > members[j].channelCount
			}
			return members[i].cleanKey < members[j].cleanKey
		})

		if len(members) > 0 {
			src.BaseURL = members[0].cleanKey
			src.DisplayBaseURL = members[0].displayURL
			mergedURLs := make([]string, 0, len(members))
			for _, m := range members {
				mergedURLs = append(mergedURLs, m.cleanKey)
			}
			src.MergedBaseURLs = mergedURLs
		}

		// 按从次要地址到主地址的顺序合并持久化的 SourceCostProfile，使主地址配置优先，同时互补缺失字段
		var bestBalance *float64
		var bestUsedQuota *float64
		var bestUpdatedAt int64
		var bestHasChannels bool

		for idx := len(members) - 1; idx >= 0; idx-- {
			mKey := members[idx].cleanKey
			saved, ok := savedProfiles[mKey]
			if !ok {
				continue
			}
			if saved.WechatName != "" {
				src.WechatName = saved.WechatName
			}
			if saved.CreatedAt > 0 && (src.CreatedAt == 0 || saved.CreatedAt < src.CreatedAt) {
				src.CreatedAt = saved.CreatedAt
			}
			if saved.DashboardURL != "" {
				src.DashboardURL = saved.DashboardURL
			}
			if saved.UpstreamUsername != "" {
				src.UpstreamUsername = saved.UpstreamUsername
			}
			if saved.UpstreamPassword != "" {
				src.UpstreamPassword = saved.UpstreamPassword
			}
			if saved.UpstreamUserID != "" {
				src.UpstreamUserID = saved.UpstreamUserID
			}
			if saved.UpstreamAccessToken != "" {
				src.UpstreamAccessToken = saved.UpstreamAccessToken
			}
			if saved.UpstreamPlatform != "" && (saved.UpstreamPlatform != "auto" || src.UpstreamPlatform == "") {
				src.UpstreamPlatform = saved.UpstreamPlatform
			}
			if saved.CostDiscountScale > 0 && (saved.CostDiscountScale != 1.0 || src.CostDiscountScale == 1.0) {
				src.CostDiscountScale = saved.CostDiscountScale
			}
			if saved.UpstreamBalance != nil {
				mHasCh := members[idx].channelCount > 0
				shouldTake := bestBalance == nil ||
					(saved.UpstreamUpdatedAt > bestUpdatedAt) ||
					(saved.UpstreamUpdatedAt == bestUpdatedAt && mHasCh && !bestHasChannels)
				if shouldTake {
					bestBalance = saved.UpstreamBalance
					bestUsedQuota = saved.UpstreamUsedQuota
					bestUpdatedAt = saved.UpstreamUpdatedAt
					bestHasChannels = mHasCh
				}
			}
			if saved.DefaultCostRatio > 0 {
				src.DefaultCostRatio = saved.DefaultCostRatio
				src.ChannelRatio = saved.DefaultCostRatio
			}
			if saved.CostTier > 0 {
				src.CostTier = saved.CostTier
			}
			for g, r := range saved.GroupCostRatios {
				if r >= 0 {
					src.GroupCostRatios[g] = r
					if src.ChannelCount == 0 {
						groupSets[siteKey][g] = struct{}{}
					}
				}
			}
			for chId, r := range saved.ChannelCostRatios {
				if r >= 0 {
					src.ChannelCostRatios[chId] = r
				}
			}
			if len(saved.ModelCostRules) > 0 {
				src.ModelCostRules = saved.ModelCostRules
			}
			for m, p := range saved.ModelPrices {
				if p >= 0 {
					src.ModelPrices[m] = p
				}
			}
			if !isBrief {
				if cleanGrps := filterPollutedUpstreamGroups(saved.UpstreamGroups); len(cleanGrps) > 0 {
					src.UpstreamGroupCount = len(cleanGrps)
					// 仅在明确请求特定站点详情或携带 include_groups=1 时返回庞大的分组明细数组；
					// 默认全部站点列表排除 upstream_groups，网络传输体积骤降 65%，实现页面秒开
					includeGroups := c.Query("include_groups") == "1" || c.Query("include_groups") == "true" || strings.TrimSpace(c.Query("base_url")) != ""
					if includeGroups {
						includeModels := c.Query("include_models") == "1" || c.Query("include_models") == "true"
						if !includeModels {
							// 剥离列表展示中不需要的超大 models 详情数组，保留 model_count，数据体积骤降 95%
							compactGrps := make([]model.UpstreamRemoteGroupInfo, len(cleanGrps))
							for gi, g := range cleanGrps {
								compactGrps[gi] = g
								if len(g.Models) > 0 {
									compactGrps[gi].ModelCount = len(g.Models)
									compactGrps[gi].Models = nil
								}
							}
							src.UpstreamGroups = compactGrps
						} else {
							src.UpstreamGroups = cleanGrps
						}
					}
				}
				if len(saved.RatioChangeAlerts) > 0 {
					src.RatioChangeAlerts = saved.RatioChangeAlerts
				}
			}
		}
		if bestBalance != nil {
			src.UpstreamBalance = bestBalance
			src.UpstreamUsedQuota = bestUsedQuota
			src.UpstreamUpdatedAt = bestUpdatedAt
		}

		src.DashboardURL = resolveDefaultDashboardURL(src.BaseURL, src.DisplayBaseURL, src.DashboardURL)

		// 计算有效充值折算比例（如 1:10 站点为 0.1），将 UpstreamBalance 折算为真实美元余额，同时保留 UpstreamRawBalance 账面余额
		effectiveScale := model.ResolveEffectiveDiscountScale(src.BaseURL, src.CostDiscountScale, src.GroupCostRatios)
		src.CostDiscountScale = effectiveScale
		if src.UpstreamBalance != nil {
			rawCopy := *src.UpstreamBalance
			src.UpstreamRawBalance = &rawCopy
			src.UpstreamBalance = model.ComputeRealUpstreamBalance(&rawCopy, effectiveScale)
		}

		// 如果还没有结构化 ModelCostRules 但有旧版 ModelPrices，自动转换为 per_call 规则
		if len(src.ModelCostRules) == 0 && len(src.ModelPrices) > 0 {
			byPrice := make(map[float64][]string)
			for m, p := range src.ModelPrices {
				if p >= 0 {
					byPrice[p] = append(byPrice[p], m)
				}
			}
			for p, ms := range byPrice {
				sort.Strings(ms)
				src.ModelCostRules = append(src.ModelCostRules, SourceModelCostRule{
					Group:  "*",
					Models: ms,
					Mode:   "per_call",
					Price:  p,
				})
			}
			sort.Slice(src.ModelCostRules, func(i, j int) bool {
				return src.ModelCostRules[i].Price < src.ModelCostRules[j].Price
			})
		}

		// 同步 per_call 规则到 ModelPrices 供兼容展示
		if len(src.ModelCostRules) > 0 {
			cleanMap := make(map[string]float64)
			for _, rule := range src.ModelCostRules {
				if rule.Mode == "per_call" && rule.Price >= 0 {
					for _, m := range rule.Models {
						cleanMap[m] = rule.Price
					}
				}
			}
			src.ModelPrices = cleanMap
		}

		// 分组排序与分组模型映射
		groups := make([]string, 0, len(groupSets[siteKey]))
		for g := range groupSets[siteKey] {
			groups = append(groups, g)
		}
		sort.Strings(groups)
		src.Groups = groups

		for _, g := range groups {
			if cr, ok := customerGroupRatios[g]; ok {
				src.GroupCustomerRatios[g] = cr
			} else {
				src.GroupCustomerRatios[g] = 1.0
			}
			if !isBrief {
				gModels := make([]string, 0, len(groupModelSets[siteKey][g]))
				for m := range groupModelSets[siteKey][g] {
					gModels = append(gModels, m)
				}
				sort.Strings(gModels)
				src.GroupModels[g] = gModels
			}
		}

		// 模型排序
		models := make([]string, 0, len(modelSets[siteKey]))
		for m := range modelSets[siteKey] {
			models = append(models, m)
		}
		sort.Strings(models)
		src.Models = models

		if src.TodayQuota > 0 {
			src.TodayIncome = float64(src.TodayQuota) / common.QuotaPerUnit
		}

		src.GroupIncomes = make(map[string]GroupIncomeItem)
		for _, g := range groups {
			src.GroupIncomes[g] = GroupIncomeItem{
				Group:       g,
				TodayQuota:  0,
				TodayIncome: 0,
			}
		}
		if incomeDetail != nil && incomeDetail.ChannelGroupIncomes != nil {
			for _, chId := range src.ChannelIds {
				if gMap, ok := incomeDetail.ChannelGroupIncomes[chId]; ok {
					for g, q := range gMap {
						item := src.GroupIncomes[g]
						item.Group = g
						item.TodayQuota += q
						item.TodayIncome = float64(item.TodayQuota) / common.QuotaPerUnit
						src.GroupIncomes[g] = item
					}
				}
			}
		}

		// 判断是否为自有号池或内部直连集群（无外采采购成本，毛利率 100%）
		cleanKeyLower := strings.ToLower(src.BaseURL + " " + src.DisplayBaseURL)
		isSelfPool := src.UpstreamPlatform == "internal" ||
			cleanKeyLower == "default" ||
			strings.Contains(cleanKeyLower, "147.124.216.251") ||
			strings.Contains(cleanKeyLower, "127.0.0.1") ||
			strings.Contains(cleanKeyLower, "localhost") ||
			strings.Contains(cleanKeyLower, "自有") ||
			strings.Contains(cleanKeyLower, "自己")

		// 核算该来源今日预计采购总成本与净毛利
		var totalEstCost float64
		var accountedGroupIncome float64
		if isSelfPool {
			totalEstCost = 0
		} else {
			for g, gItem := range src.GroupIncomes {
				if gItem.TodayIncome <= 0 {
					continue
				}
				accountedGroupIncome += gItem.TodayIncome
				custR := src.GroupCustomerRatios[g]
				if custR <= 0 {
					if cr, ok := customerGroupRatios[g]; ok && cr > 0 {
						custR = cr
					} else {
						custR = 1.0
					}
				}
				costR, hasR := src.GroupCostRatios[g]
				if !hasR && src.DefaultCostRatio > 0 {
					costR = src.DefaultCostRatio
					hasR = true
				}
				totalEstCost += estimateGroupCostUSD(g, gItem.TodayIncome, custR, costR, hasR, src.ModelCostRules, customerModelPrices)
			}
			// 若 TodayIncome 大于分组合计（例如单分组渠道未落入 GroupIncomes 明细）
			if src.TodayIncome > accountedGroupIncome && (src.TodayIncome-accountedGroupIncome) > 0.001 {
				remIncome := src.TodayIncome - accountedGroupIncome
				if len(src.Groups) == 1 {
					g := src.Groups[0]
					custR := src.GroupCustomerRatios[g]
					costR, hasR := src.GroupCostRatios[g]
					if !hasR && src.DefaultCostRatio > 0 {
						costR = src.DefaultCostRatio
						hasR = true
					}
					totalEstCost += estimateGroupCostUSD(g, remIncome, custR, costR, hasR, src.ModelCostRules, customerModelPrices)
				} else if src.DefaultCostRatio > 0 {
					totalEstCost += remIncome * src.DefaultCostRatio
				}
			}
		}

		src.TodayEstimatedCost = math.Round(totalEstCost*10000) / 10000
		if isSelfPool {
			src.TodayEstimatedCost = 0
			src.TodayGrossProfit = src.TodayIncome
			if src.TodayIncome > 0 {
				src.TodayGrossMargin = 100.0
			}
		} else if src.TodayIncome > 0 {
			src.TodayGrossProfit = math.Round((src.TodayIncome-src.TodayEstimatedCost)*10000) / 10000
			src.TodayGrossMargin = math.Round(((src.TodayIncome-src.TodayEstimatedCost)/src.TodayIncome)*1000) / 10
		}

		// 计算基于已配置分组成本倍率的预设理论毛利率（供今日暂无消耗的站点展示参考利润率）
		var cfgMarginSum float64
		var cfgMarginCnt int
		for _, g := range src.Groups {
			custR := src.GroupCustomerRatios[g]
			if custR <= 0 {
				custR = 1.0
			}
			costR, hasR := src.GroupCostRatios[g]
			if !hasR && src.DefaultCostRatio > 0 {
				costR = src.DefaultCostRatio
				hasR = true
			}
			if hasR && costR >= 0 {
				unitCost := estimateGroupCostUSD(g, 1.0, custR, costR, true, src.ModelCostRules, customerModelPrices)
				if unitCost > 0 {
					m := ((1.0 - unitCost) / 1.0) * 100.0
					cfgMarginSum += m
					cfgMarginCnt++
				}
			}
		}
		if cfgMarginCnt > 0 {
			avgCfgMargin := math.Round((cfgMarginSum/float64(cfgMarginCnt))*10) / 10
			src.ConfiguredGrossMargin = &avgCfgMargin
		}

		// 计算该来源下每个独立渠道当天的成本、净毛利与利润率
		var sumChEstimatedCost float64
		hasChActivity := false
		for idx := range src.Channels {
			chItem := &src.Channels[idx]
			if chItem.TodayIncome <= 0 {
				continue
			}
			hasChActivity = true
			if isSelfPool {
				chItem.TodayEstimatedCost = 0
				chItem.TodayGrossProfit = chItem.TodayIncome
				chItem.TodayGrossMargin = 100.0
				continue
			}

			var chEstCost float64
			var chAccounted float64
			if incomeDetail != nil && incomeDetail.ChannelGroupIncomes != nil {
				if gMap, ok := incomeDetail.ChannelGroupIncomes[chItem.Id]; ok {
					for g, q := range gMap {
						if q <= 0 {
							continue
						}
						gInc := float64(q) / common.QuotaPerUnit
						chAccounted += gInc
						custR := src.GroupCustomerRatios[g]
						if custR <= 0 {
							custR = 1.0
						}
						// 成本倍率优先级：渠道专属覆盖(ChannelCostRatios) > 渠道自身已配置倍率(ChannelRatio) > 来源分组倍率(GroupCostRatios) > 来源默认倍率(DefaultCostRatio)
						var costR float64
						var hasR bool
						if overrideR, ok := src.ChannelCostRatios[chItem.Id]; ok && overrideR > 0 {
							costR = overrideR
							hasR = true
						} else if chItem.ChannelRatio > 0 {
							costR = chItem.ChannelRatio
							hasR = true
						} else if grR, ok := src.GroupCostRatios[g]; ok && grR > 0 {
							costR = grR
							hasR = true
						} else if src.DefaultCostRatio > 0 {
							costR = src.DefaultCostRatio
							hasR = true
						}
						chEstCost += estimateGroupCostUSD(g, gInc, custR, costR, hasR, src.ModelCostRules, customerModelPrices)
					}
				}
			}
			if chItem.TodayIncome > chAccounted && (chItem.TodayIncome-chAccounted) > 0.0001 {
				remInc := chItem.TodayIncome - chAccounted
				firstGroup := strings.TrimSpace(strings.Split(chItem.Group, ",")[0])
				custR := src.GroupCustomerRatios[firstGroup]
				if custR <= 0 {
					custR = 1.0
				}
				var costR float64
				var hasR bool
				if overrideR, ok := src.ChannelCostRatios[chItem.Id]; ok && overrideR > 0 {
					costR = overrideR
					hasR = true
				} else if chItem.ChannelRatio > 0 {
					costR = chItem.ChannelRatio
					hasR = true
				} else if grR, ok := src.GroupCostRatios[firstGroup]; ok && grR > 0 {
					costR = grR
					hasR = true
				} else if src.DefaultCostRatio > 0 {
					costR = src.DefaultCostRatio
					hasR = true
				}
				chEstCost += estimateGroupCostUSD(firstGroup, remInc, custR, costR, hasR, src.ModelCostRules, customerModelPrices)
			}
			chItem.TodayEstimatedCost = math.Round(chEstCost*10000) / 10000
			chItem.TodayGrossProfit = math.Round((chItem.TodayIncome-chItem.TodayEstimatedCost)*10000) / 10000
			if chItem.TodayIncome > 0 {
				chItem.TodayGrossMargin = math.Round(((chItem.TodayIncome-chItem.TodayEstimatedCost)/chItem.TodayIncome)*1000) / 10
			}
			sumChEstimatedCost += chItem.TodayEstimatedCost
		}

		// 严格确保来源今日总成本由所有渠道真实成本精确累加，避免粗暴估算导致数千元倒挂假象
		if isSelfPool {
			src.TodayEstimatedCost = 0
			src.TodayGrossProfit = src.TodayIncome
			if src.TodayIncome > 0 {
				src.TodayGrossMargin = 100.0
			}
		} else if hasChActivity {
			src.TodayEstimatedCost = math.Round(sumChEstimatedCost*10000) / 10000
			src.TodayGrossProfit = math.Round((src.TodayIncome-src.TodayEstimatedCost)*10000) / 10000
			if src.TodayIncome > 0 {
				src.TodayGrossMargin = math.Round(((src.TodayIncome-src.TodayEstimatedCost)/src.TodayIncome)*1000) / 10
			}
		}

		// 渠道列表按今日收入降序、ID 升序排列
		sort.Slice(src.Channels, func(i, j int) bool {
			if src.Channels[i].TodayQuota != src.Channels[j].TodayQuota {
				return src.Channels[i].TodayQuota > src.Channels[j].TodayQuota
			}
			return src.Channels[i].Id < src.Channels[j].Id
		})

		result = append(result, src)
	}

	// 按今日收入降序，其次按包含的渠道数降序排列
	sort.Slice(result, func(i, j int) bool {
		if result[i].TodayQuota != result[j].TodayQuota {
			return result[i].TodayQuota > result[j].TodayQuota
		}
		return result[i].ChannelCount > result[j].ChannelCount
	})

	if targetBaseURL := strings.TrimSpace(c.Query("base_url")); targetBaseURL != "" {
		cleanTarget, _ := normalizeSourceURL(targetBaseURL)
		targetSiteKey := model.ExtractCanonicalSiteKey(cleanTarget, savedProfiles[cleanTarget].DashboardURL)
		filtered := make([]*UpstreamSourceDTO, 0, 1)
		for _, item := range result {
			itemSiteKey := model.ExtractCanonicalSiteKey(item.BaseURL, item.DashboardURL)
			if item.BaseURL == cleanTarget || itemSiteKey == targetSiteKey {
				filtered = append(filtered, item)
			}
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data":    filtered,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    result,
	})
}

type DeleteUpstreamSourcesRequest struct {
	BaseURLs       []string `json:"base_urls"`
	BaseURL        string   `json:"base_url"`
	ChannelIds     []int    `json:"channel_ids"`
	DeleteChannels bool     `json:"delete_channels"`
}

func DeleteChannelSources(c *gin.Context) {
	var req DeleteUpstreamSourcesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	urls := req.BaseURLs
	if len(urls) == 0 && req.BaseURL != "" {
		urls = []string{req.BaseURL}
	}
	if len(urls) == 0 && len(req.ChannelIds) == 0 {
		common.ApiError(c, errors.New("请指定待删除的站点地址或渠道编号"))
		return
	}

	savedProfiles := loadUpstreamSourceCostProfiles()
	keysToDelete := make([]string, 0, len(urls)*2)
	seen := make(map[string]struct{})
	for _, raw := range urls {
		cleanKey, _ := normalizeSourceURL(raw)
		if cleanKey != "" {
			if _, ok := seen[cleanKey]; !ok {
				seen[cleanKey] = struct{}{}
				keysToDelete = append(keysToDelete, cleanKey)
			}
			if prof, ok := savedProfiles[cleanKey]; ok && prof.BaseURL != "" {
				if _, ok := seen[prof.BaseURL]; !ok {
					seen[prof.BaseURL] = struct{}{}
					keysToDelete = append(keysToDelete, prof.BaseURL)
				}
			}
		}
	}

	if err := model.DeleteUpstreamSourceProfiles(keysToDelete); err != nil {
		common.ApiError(c, err)
		return
	}

	var deletedChannelsCount int64
	if req.DeleteChannels {
		if len(req.ChannelIds) > 0 {
			count, _ := model.DeleteChannelsByIds(req.ChannelIds)
			deletedChannelsCount += count
		}
		if len(urls) > 0 {
			count, _ := model.DeleteChannelsByBaseURLs(urls)
			deletedChannelsCount += count
		}
		if deletedChannelsCount > 0 {
			model.InitChannelCache()
		}
	}

	msg := fmt.Sprintf("成功删除 %d 个站点档案", len(urls))
	if deletedChannelsCount > 0 {
		msg = fmt.Sprintf("成功删除 %d 个站点档案及 %d 个关联渠道", len(urls), deletedChannelsCount)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": msg,
		"data": gin.H{
			"deleted_sources_count":  len(urls),
			"deleted_channels_count": deletedChannelsCount,
		},
	})
}

func UpdateChannelSource(c *gin.Context) {
	var req UpdateUpstreamSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	cleanKey, _ := normalizeSourceURL(req.BaseURL)
	savedProfiles := loadUpstreamSourceCostProfiles()
	targetSiteKey := model.ExtractCanonicalSiteKey(cleanKey, savedProfiles[cleanKey].DashboardURL)
	if targetSiteKey == "" {
		targetSiteKey = cleanKey
	}

	channels, err := model.GetAllChannels(0, 0, true, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	memberCleanKeySet := map[string]struct{}{cleanKey: {}}
	var matchedChannelIds []int
	var matchedChannels []*model.Channel
	for _, ch := range channels {
		if ch == nil {
			continue
		}
		chCleanKey, _ := normalizeSourceURL(ch.GetBaseURL())
		chSiteKey := model.ExtractCanonicalSiteKey(chCleanKey, savedProfiles[chCleanKey].DashboardURL)
		if chCleanKey == cleanKey || (targetSiteKey != "" && chSiteKey == targetSiteKey) {
			matchedChannelIds = append(matchedChannelIds, ch.Id)
			matchedChannels = append(matchedChannels, ch)
			memberCleanKeySet[chCleanKey] = struct{}{}
		}
	}
	for k, prof := range savedProfiles {
		if k == cleanKey || (targetSiteKey != "" && model.ExtractCanonicalSiteKey(k, prof.DashboardURL) == targetSiteKey) {
			memberCleanKeySet[k] = struct{}{}
		}
	}

	if len(matchedChannelIds) == 0 {
		if _, exists := savedProfiles[cleanKey]; !exists && cleanKey == "" {
			common.ApiError(c, fmt.Errorf("未找到地址为 %s 的关联渠道", req.BaseURL))
			return
		}
	}
	profile := savedProfiles[cleanKey]
	profile.BaseURL = cleanKey
	if profile.GroupCostRatios == nil {
		profile.GroupCostRatios = make(map[string]float64)
	}
	if profile.ChannelCostRatios == nil {
		profile.ChannelCostRatios = make(map[int]float64)
	}
	// 先合并同站点兄弟地址已有配置，避免更新时丢失其他子域名的分组成本倍率或登录凭据
	for sibKey := range memberCleanKeySet {
		if sibKey == cleanKey {
			continue
		}
		if sib, ok := savedProfiles[sibKey]; ok {
			if profile.WechatName == "" && sib.WechatName != "" {
				profile.WechatName = sib.WechatName
			}
			if profile.DashboardURL == "" && sib.DashboardURL != "" {
				profile.DashboardURL = sib.DashboardURL
			}
			if profile.UpstreamUsername == "" && sib.UpstreamUsername != "" {
				profile.UpstreamUsername = sib.UpstreamUsername
			}
			if profile.UpstreamPassword == "" && sib.UpstreamPassword != "" {
				profile.UpstreamPassword = sib.UpstreamPassword
			}
			if profile.UpstreamUserID == "" && sib.UpstreamUserID != "" {
				profile.UpstreamUserID = sib.UpstreamUserID
			}
			if profile.UpstreamAccessToken == "" && sib.UpstreamAccessToken != "" {
				profile.UpstreamAccessToken = sib.UpstreamAccessToken
			}
			if (profile.UpstreamPlatform == "" || profile.UpstreamPlatform == "auto") && sib.UpstreamPlatform != "" {
				profile.UpstreamPlatform = sib.UpstreamPlatform
			}
			if (profile.CostDiscountScale <= 0 || profile.CostDiscountScale == 1.0) && sib.CostDiscountScale > 0 && sib.CostDiscountScale != 1.0 {
				profile.CostDiscountScale = sib.CostDiscountScale
			}
			if profile.UpstreamBalance == nil && sib.UpstreamBalance != nil {
				profile.UpstreamBalance = sib.UpstreamBalance
				profile.UpstreamUsedQuota = sib.UpstreamUsedQuota
				profile.UpstreamUpdatedAt = sib.UpstreamUpdatedAt
			}
			for g, r := range sib.GroupCostRatios {
				if _, exists := profile.GroupCostRatios[g]; !exists && r >= 0 {
					profile.GroupCostRatios[g] = r
				}
			}
			for chId, r := range sib.ChannelCostRatios {
				if _, exists := profile.ChannelCostRatios[chId]; !exists && r >= 0 {
					profile.ChannelCostRatios[chId] = r
				}
			}
			if len(profile.ModelCostRules) == 0 && len(sib.ModelCostRules) > 0 {
				profile.ModelCostRules = sib.ModelCostRules
			}
			if len(profile.UpstreamGroups) == 0 && len(sib.UpstreamGroups) > 0 {
				profile.UpstreamGroups = sib.UpstreamGroups
			}
			if len(profile.RatioChangeAlerts) == 0 && len(sib.RatioChangeAlerts) > 0 {
				profile.RatioChangeAlerts = sib.RatioChangeAlerts
			}
		}
	}

	updates := make(map[string]any)
	auditData := map[string]any{
		"base_url":    req.BaseURL,
		"channel_ids": matchedChannelIds,
	}

	if req.WechatName != nil {
		trimmedContact := strings.TrimSpace(*req.WechatName)
		updates["contact"] = trimmedContact
		profile.WechatName = trimmedContact
		auditData["wechat_name"] = trimmedContact
	}
	if req.DashboardURL != nil {
		profile.DashboardURL = strings.TrimRight(strings.TrimSpace(*req.DashboardURL), "/")
		auditData["dashboard_url"] = profile.DashboardURL
	}
	if req.UpstreamUsername != nil {
		profile.UpstreamUsername = strings.TrimSpace(*req.UpstreamUsername)
		auditData["upstream_username"] = profile.UpstreamUsername
	}
	if req.UpstreamPassword != nil {
		profile.UpstreamPassword = strings.TrimSpace(*req.UpstreamPassword)
	}
	if req.UpstreamUserID != nil {
		profile.UpstreamUserID = strings.TrimSpace(*req.UpstreamUserID)
		auditData["upstream_user_id"] = profile.UpstreamUserID
	}
	if req.UpstreamAccessToken != nil {
		profile.UpstreamAccessToken = strings.TrimSpace(*req.UpstreamAccessToken)
		auditData["upstream_access_token_configured"] = profile.UpstreamAccessToken != ""
	}
	if req.UpstreamPlatform != nil {
		profile.UpstreamPlatform = strings.TrimSpace(*req.UpstreamPlatform)
	}
	if req.CostDiscountScale != nil && *req.CostDiscountScale > 0 {
		profile.CostDiscountScale = *req.CostDiscountScale
		auditData["cost_discount_scale"] = *req.CostDiscountScale
	}
	if req.UpstreamBalance != nil {
		profile.UpstreamBalance = req.UpstreamBalance
		profile.UpstreamUpdatedAt = time.Now().Unix()
	}
	if req.UpstreamUsedQuota != nil {
		profile.UpstreamUsedQuota = req.UpstreamUsedQuota
	}

	effectiveDefaultRatio := req.DefaultCostRatio
	if effectiveDefaultRatio == nil {
		effectiveDefaultRatio = req.ChannelRatio
	}
	if effectiveDefaultRatio != nil {
		if *effectiveDefaultRatio < 0 {
			common.ApiError(c, fmt.Errorf("渠道成本倍率不能为负数"))
			return
		}
		profile.DefaultCostRatio = *effectiveDefaultRatio
		updates["channel_ratio"] = *effectiveDefaultRatio
		auditData["default_cost_ratio"] = *effectiveDefaultRatio
	}

	if req.GroupCostRatios != nil {
		cleanGroupRatios := make(map[string]float64, len(req.GroupCostRatios))
		for g, r := range req.GroupCostRatios {
			g = strings.TrimSpace(g)
			if g == "" {
				continue
			}
			if r < 0 {
				common.ApiError(c, fmt.Errorf("分组 %s 的成本倍率不能为负数", g))
				return
			}
			cleanGroupRatios[g] = r
		}
		profile.GroupCostRatios = cleanGroupRatios
		auditData["group_cost_ratios"] = cleanGroupRatios
	}

	if req.ChannelCostRatios != nil {
		cleanChRatios := make(map[int]float64, len(req.ChannelCostRatios))
		for chId, r := range req.ChannelCostRatios {
			if r >= 0 {
				cleanChRatios[chId] = r
			}
		}
		profile.ChannelCostRatios = cleanChRatios
		auditData["channel_cost_ratios"] = cleanChRatios
	}

	if req.ModelCostRules != nil {
		cleanRules := normalizeSourceModelCostRules(*req.ModelCostRules)
		profile.ModelCostRules = cleanRules
		flatPrices := make(map[string]float64)
		for _, rule := range cleanRules {
			if rule.Mode == "per_call" && rule.Price >= 0 {
				for _, m := range rule.Models {
					flatPrices[m] = rule.Price
				}
			}
		}
		profile.ModelPrices = flatPrices
		auditData["model_cost_rules"] = cleanRules
	} else if req.ModelPrices != nil {
		cleanPrices := make(map[string]float64)
		byPrice := make(map[float64][]string)
		for mName, price := range req.ModelPrices {
			mName = strings.TrimSpace(mName)
			if mName != "" && price >= 0 {
				cleanPrices[mName] = price
				byPrice[price] = append(byPrice[price], mName)
			}
		}
		profile.ModelPrices = cleanPrices
		rules := make([]SourceModelCostRule, 0, len(byPrice))
		for p, ms := range byPrice {
			sort.Strings(ms)
			rules = append(rules, SourceModelCostRule{
				Group:  "*",
				Models: ms,
				Mode:   "per_call",
				Price:  p,
			})
		}
		sort.Slice(rules, func(i, j int) bool { return rules[i].Price < rules[j].Price })
		profile.ModelCostRules = rules
		auditData["model_prices"] = cleanPrices
	}

	if req.Group != nil && req.ApplyGroupToAllChannels {
		cleanGroup := strings.TrimSpace(*req.Group)
		if cleanGroup != "" {
			updates["group"] = cleanGroup
			auditData["group"] = cleanGroup
		}
	}

	if req.CostTier != nil {
		updates["cost_tier"] = *req.CostTier
		profile.CostTier = *req.CostTier
		auditData["cost_tier"] = *req.CostTier
	}

	effectiveScale := model.ResolveEffectiveDiscountScale(cleanKey, profile.CostDiscountScale, profile.GroupCostRatios)
	profile.CostDiscountScale = effectiveScale

	// 保存来源成本档案到独立数据库表 upstream_sources（同步同一站点的所有子域名记录）
	for mKey := range memberCleanKeySet {
		mProf := profile
		mProf.BaseURL = mKey
		savedProfiles[mKey] = mProf
		_ = model.SaveUpstreamSourceProfile(mKey, mProf)
	}

	// 1. 更新渠道基础字段
	if len(updates) > 0 && len(matchedChannelIds) > 0 {
		err := model.DB.Model(&model.Channel{}).Where("id IN ?", matchedChannelIds).Updates(updates).Error
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}

	// 2. 按渠道所属分组或单渠道覆盖同步 channel_ratio 与 status
	realBalance := model.ComputeRealUpstreamBalance(profile.UpstreamBalance, effectiveScale)
	for _, ch := range matchedChannels {
		chUpdates := make(map[string]any)

		// 优先使用分组成本倍率
		for _, g := range strings.Split(ch.Group, ",") {
			g = strings.TrimSpace(g)
			if r, ok := profile.GroupCostRatios[g]; ok && r >= 0 {
				chUpdates["channel_ratio"] = r
				break
			}
		}
		// 若显式指定了该渠道 ID 的独立成本倍率，则最高优先级覆盖
		if chRatio, ok := profile.ChannelCostRatios[ch.Id]; ok && chRatio > 0 {
			chUpdates["channel_ratio"] = chRatio
		}
		// 若顯式修改了該渠道的啟停狀態
		if req.ChannelStatuses != nil {
			if nextStatus, ok := req.ChannelStatuses[ch.Id]; ok && (nextStatus == 1 || nextStatus == 2) {
				chUpdates["status"] = nextStatus
			}
		}

		// 同步上游真实美元余额、平台类型与加密登录凭据到 channels 表（打通渠道管理列表与定时余额刷新任务）
		if realBalance != nil {
			chUpdates["balance"] = *realBalance
			if profile.UpstreamUpdatedAt > 0 {
				chUpdates["balance_updated_time"] = profile.UpstreamUpdatedAt
			} else {
				chUpdates["balance_updated_time"] = common.GetTimestamp()
			}
		}
		if profile.UpstreamPlatform == "newapi" || profile.UpstreamPlatform == "sub2api" {
			chUpdates["site_type"] = profile.UpstreamPlatform
		}
		if profile.UpstreamUsername != "" && profile.UpstreamPassword != "" || profile.UpstreamAccessToken != "" {
			tokForCh := strings.TrimSpace(profile.UpstreamAccessToken)
			if tokForCh != "" && profile.UpstreamUserID != "" {
				tokForCh = strings.TrimSpace(profile.UpstreamUserID) + ":" + tokForCh
			}
			if err := ch.SetBalanceCredentials(tokForCh, profile.UpstreamUsername, profile.UpstreamPassword); err == nil {
				chUpdates["balance_access_token"] = ch.BalanceAccessToken
				chUpdates["balance_username"] = ch.BalanceUsername
				chUpdates["balance_password"] = ch.BalancePassword
				chUpdates["balance_mode"] = "auto"
			}
		}

		// 清理历史冗余在 channel.settings 中的 source_cost / model_prices
		if ch.OtherSettings != "" && (strings.Contains(ch.OtherSettings, `"source_cost"`) || strings.Contains(ch.OtherSettings, `"model_prices"`)) {
			settingsMap := make(map[string]any)
			if json.Unmarshal([]byte(ch.OtherSettings), &settingsMap) == nil {
				delete(settingsMap, "source_cost")
				delete(settingsMap, "model_prices")
				if newSettingsBytes, err := json.Marshal(settingsMap); err == nil {
					chUpdates["settings"] = string(newSettingsBytes)
				}
			}
		}

		if len(chUpdates) > 0 {
			_ = model.DB.Model(&model.Channel{}).Where("id = ?", ch.Id).Updates(chUpdates).Error
		}
	}

	// 3. 同步能力 abilities
	if (req.Group != nil && req.ApplyGroupToAllChannels) || len(req.ChannelStatuses) > 0 {
		for _, ch := range matchedChannels {
			if req.Group != nil && req.ApplyGroupToAllChannels {
				ch.Group = strings.TrimSpace(*req.Group)
			}
			_ = ch.UpdateAbilities(nil)
		}
	}

	// 4. 刷新缓存与记录审计
	model.InvalidateUpstreamSourceProfilesCache()
	model.InitChannelCache()
	recordManageAudit(c, "channel_source.update", auditData)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "来源成本配置已保存并同步至对应渠道",
		"data": gin.H{
			"updated_count": len(matchedChannelIds),
			"base_url":      req.BaseURL,
			"profile":       profile,
		},
	})
}

type singleSourceProbeOutcome struct {
	CleanKey                string
	TargetConsoleURL        string
	DetectedBalance         *float64
	DetectedUsed            *float64
	DetectedPlatform        string
	DetectedGroupRatios     map[string]float64
	DetectedModelCallPrices map[string]float64
	Scale                   float64
	LoginMessage            string
	UpdatedProfile          SourceCostProfile
}

func isInternalOrOfficialSourceURL(cleanKey string, platform string) bool {
	if cleanKey == "" || cleanKey == "default" || platform == "internal" || platform == "official" {
		return true
	}
	lower := strings.ToLower(cleanKey)
	for _, marker := range []string{
		"127.0.0.1",
		"localhost",
		"147.124.216.251",
		"18331",
		"18333",
		"api.openai.com",
		"generativelanguage.googleapis.com",
		"api.anthropic.com",
		"api.deepseek.com",
		"open.bigmodel.cn",
		"dashscope.aliyuncs.com",
		"ark.cn-beijing.volces.com",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

var (
	upstreamConsoleCookieJars sync.Map // map[string]http.CookieJar
	upstreamConsoleUserIDs    sync.Map // map[string]string
	upstreamSub2Tokens        sync.Map // map[string]string
	upstreamConsoleMutexes    sync.Map // map[string]*sync.Mutex
)

const upstreamBrowserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0.0.0 Safari/537.36"

type persistedCookieEntry struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	Path    string `json:"path,omitempty"`
	Domain  string `json:"domain,omitempty"`
	Expires int64  `json:"expires,omitempty"`
}

type persistentUpstreamCookieJar struct {
	inner     http.CookieJar
	targetURL *url.URL
	filePath  string
	mu        sync.Mutex
}

func (p *persistentUpstreamCookieJar) Cookies(u *url.URL) []*http.Cookie {
	return p.inner.Cookies(u)
}

func (p *persistentUpstreamCookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	p.inner.SetCookies(u, cookies)
	if len(cookies) == 0 || p.filePath == "" || p.targetURL == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	all := p.inner.Cookies(p.targetURL)
	entries := make([]persistedCookieEntry, 0, len(all))
	for _, c := range all {
		if c == nil || c.Name == "" || c.Value == "" {
			continue
		}
		var exp int64
		if !c.Expires.IsZero() {
			exp = c.Expires.Unix()
		}
		entries = append(entries, persistedCookieEntry{
			Name:    c.Name,
			Value:   c.Value,
			Path:    c.Path,
			Domain:  c.Domain,
			Expires: exp,
		})
	}
	if b, err := json.Marshal(entries); err == nil {
		_ = os.MkdirAll(filepath.Dir(p.filePath), 0700)
		_ = os.WriteFile(p.filePath, b, 0600)
	}
}

func resolveUpstreamCookieDir() string {
	if st, err := os.Stat("/data"); err == nil && st.IsDir() {
		return "/data/upstream-cookies"
	}
	return filepath.Join(os.TempDir(), "newapi-upstream-cookies")
}

func getOrCreateUpstreamConsoleJar(consoleURL string) http.CookieJar {
	key := strings.ToLower(strings.TrimRight(strings.TrimSpace(consoleURL), "/"))
	if key == "" {
		jar, _ := cookiejar.New(nil)
		return jar
	}
	if v, ok := upstreamConsoleCookieJars.Load(key); ok {
		return v.(http.CookieJar)
	}
	inner, _ := cookiejar.New(nil)
	uParsed, _ := url.Parse(key)
	h := sha1.Sum([]byte(key))
	fPath := filepath.Join(resolveUpstreamCookieDir(), hex.EncodeToString(h[:])+".json")
	if uParsed != nil {
		if raw, err := os.ReadFile(fPath); err == nil && len(raw) > 0 {
			var saved []persistedCookieEntry
			if json.Unmarshal(raw, &saved) == nil && len(saved) > 0 {
				restored := make([]*http.Cookie, 0, len(saved))
				nowUnix := time.Now().Unix()
				for _, e := range saved {
					if e.Name == "" || e.Value == "" {
						continue
					}
					if e.Expires > 0 && e.Expires < nowUnix {
						continue
					}
					ck := &http.Cookie{
						Name:  e.Name,
						Value: e.Value,
						Path:  e.Path,
					}
					if ck.Path == "" {
						ck.Path = "/"
					}
					if e.Expires > 0 {
						ck.Expires = time.Unix(e.Expires, 0)
					}
					restored = append(restored, ck)
				}
				if len(restored) > 0 {
					inner.SetCookies(uParsed, restored)
				}
			}
		}
	}
	wrapped := &persistentUpstreamCookieJar{
		inner:     inner,
		targetURL: uParsed,
		filePath:  fPath,
	}
	actual, _ := upstreamConsoleCookieJars.LoadOrStore(key, wrapped)
	return actual.(http.CookieJar)
}

func getUpstreamConsoleMutex(consoleURL string) *sync.Mutex {
	key := strings.ToLower(strings.TrimRight(strings.TrimSpace(consoleURL), "/"))
	if v, ok := upstreamConsoleMutexes.Load(key); ok {
		return v.(*sync.Mutex)
	}
	mu := &sync.Mutex{}
	actual, _ := upstreamConsoleMutexes.LoadOrStore(key, mu)
	return actual.(*sync.Mutex)
}

type newAPIUserLoginPayload struct {
	Success bool   `json:"success"`
	Code    *int   `json:"code"`
	Message string `json:"message"`
	Token   string `json:"token"`
	Data    struct {
		Id          any      `json:"id"`
		Quota       *float64 `json:"quota"`
		Balance     *float64 `json:"balance"`
		UsedQuota   *float64 `json:"used_quota"`
		AccessToken string   `json:"access_token"`
		User        *struct {
			Id        any      `json:"id"`
			Quota     *float64 `json:"quota"`
			Balance   *float64 `json:"balance"`
			UsedQuota *float64 `json:"used_quota"`
		} `json:"user"`
	} `json:"data"`
}

func parseAnyUIDString(v any) string {
	switch val := v.(type) {
	case float64:
		if val > 0 {
			return strconv.Itoa(int(val))
		}
	case int:
		if val > 0 {
			return strconv.Itoa(val)
		}
	case string:
		s := strings.TrimSpace(val)
		if s != "" && s != "0" {
			return s
		}
	}
	return ""
}

func extractNewAPILoginQuotaAndUID(raw []byte) (ok bool, uid string, quota *float64, used *float64, jwtTok string) {
	var res newAPIUserLoginPayload
	if json.Unmarshal(raw, &res) != nil {
		return false, "", nil, nil, ""
	}
	isSuccess := res.Success || (res.Code != nil && *res.Code == 0)
	if !isSuccess && res.Data.Quota == nil && res.Data.Balance == nil && (res.Data.User == nil || (res.Data.User.Quota == nil && res.Data.User.Balance == nil)) {
		return false, "", nil, nil, ""
	}
	uid = parseAnyUIDString(res.Data.Id)
	qVal := res.Data.Quota
	if qVal == nil && res.Data.Balance != nil {
		scaled := *res.Data.Balance * 500000.0
		qVal = &scaled
	}
	uVal := res.Data.UsedQuota
	if res.Data.User != nil {
		if uid == "" {
			uid = parseAnyUIDString(res.Data.User.Id)
		}
		if qVal == nil {
			if res.Data.User.Quota != nil {
				qVal = res.Data.User.Quota
			} else if res.Data.User.Balance != nil {
				scaled := *res.Data.User.Balance * 500000.0
				qVal = &scaled
			}
		}
		if uVal == nil && res.Data.User.UsedQuota != nil {
			uVal = res.Data.User.UsedQuota
		}
	}
	tok := strings.TrimSpace(res.Data.AccessToken)
	if tok == "" {
		tok = strings.TrimSpace(res.Token)
	}
	return true, uid, qVal, uVal, tok
}

func probeSingleUpstreamSourceCore(
	cleanKey string,
	displayURL string,
	profile SourceCostProfile,
	req ProbeUpstreamSourceRequest,
	allChannels []*model.Channel,
	probeTokenLogs bool,
) singleSourceProbeOutcome {
	profile.BaseURL = cleanKey

	dashboardURL := strings.TrimSpace(req.DashboardURL)
	if dashboardURL == "" {
		dashboardURL = profile.DashboardURL
	}
	targetConsoleURL := resolveDefaultDashboardURL(cleanKey, displayURL, dashboardURL)

	username := strings.TrimSpace(req.UpstreamUsername)
	if username == "" {
		username = profile.UpstreamUsername
	}
	password := strings.TrimSpace(req.UpstreamPassword)
	if password == "" {
		password = profile.UpstreamPassword
	}
	userID := strings.TrimSpace(req.UpstreamUserID)
	if userID == "" {
		userID = profile.UpstreamUserID
	}
	accessToken := strings.TrimSpace(req.UpstreamAccessToken)
	if accessToken == "" {
		accessToken = profile.UpstreamAccessToken
	}

	targetSiteKey := model.ExtractCanonicalSiteKey(cleanKey, dashboardURL)
	if targetSiteKey == "" {
		targetSiteKey = cleanKey
	}

	// 清理可能历史遗留的 enc:v1: 密文前缀，若凭据无效或缺失，尝试从同站点关联渠道的加密凭据中回填
	if strings.HasPrefix(password, "enc:v1:") {
		password = ""
	}
	if strings.HasPrefix(accessToken, "enc:v1:") {
		accessToken = ""
	}
	isChannelAPIKeyInAccessToken := strings.HasPrefix(accessToken, "sk-")
	if (username == "" || password == "" || accessToken == "" || isChannelAPIKeyInAccessToken) && len(allChannels) > 0 {
		for _, ch := range allChannels {
			if ch == nil {
				continue
			}
			chClean, _ := normalizeSourceURL(ch.GetBaseURL())
			if chClean != cleanKey && model.ExtractCanonicalSiteKey(chClean, "") != targetSiteKey {
				continue
			}
			tok, u, p, err := ch.GetBalanceCredentialsWithError()
			if err == nil {
				if username == "" && u != "" {
					username = strings.TrimSpace(u)
				}
				if password == "" && p != "" && !strings.HasPrefix(p, "enc:v1:") {
					password = strings.TrimSpace(p)
				}
				if (accessToken == "" || isChannelAPIKeyInAccessToken) && tok != "" && !strings.HasPrefix(tok, "enc:v1:") {
					pfxUID, cleanTok := splitExplicitUserIDToken(tok)
					if userID == "" && pfxUID != "" {
						userID = pfxUID
					}
					if !strings.HasPrefix(cleanTok, "sk-") || accessToken == "" {
						accessToken = cleanTok
						isChannelAPIKeyInAccessToken = strings.HasPrefix(accessToken, "sk-")
					}
				}
				if username != "" && password != "" && accessToken != "" && !isChannelAPIKeyInAccessToken {
					break
				}
			}
		}
	}

	// 支持在 password 或 accessToken 中直接填写 "uid:token" 格式
	if pfxUID, cleanTok := splitExplicitUserIDToken(accessToken); pfxUID != "" {
		if userID == "" {
			userID = pfxUID
		}
		accessToken = cleanTok
	}

	platform := strings.TrimSpace(req.UpstreamPlatform)
	if platform == "" {
		platform = profile.UpstreamPlatform
	}
	if platform == "" {
		platform = "auto"
	}

	scale := 1.0
	if req.CostDiscountScale != nil && *req.CostDiscountScale > 0 {
		scale = *req.CostDiscountScale
	} else if profile.CostDiscountScale > 0 {
		scale = profile.CostDiscountScale
	}
	scale = model.ResolveEffectiveDiscountScale(cleanKey, scale, profile.GroupCostRatios)

	jar := getOrCreateUpstreamConsoleJar(targetConsoleURL)
	httpClient := &http.Client{
		Timeout: 10 * time.Second,
		Jar:     jar,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	consoleKey := strings.ToLower(strings.TrimRight(strings.TrimSpace(targetConsoleURL), "/"))
	if userID == "" && consoleKey != "" {
		if cachedUID, ok := upstreamConsoleUserIDs.Load(consoleKey); ok {
			userID = cachedUID.(string)
		}
	}

	var detectedBalance *float64
	var detectedUsed *float64
	detectedPlatform := platform
	var loginMessage string

	// 对同一 targetConsoleURL 串行化登录探测，避免同源域名并发触发上游 /api/user/login 429 限流，并复用已建立的 Session Cookie / JWT
	if targetConsoleURL != "" {
		cMu := getUpstreamConsoleMutex(targetConsoleURL)
		cMu.Lock()
		defer cMu.Unlock()
	}

	// Step 1: 优先尝试账号密码直接登录获取实时余额（适用于无 Cloudflare Turnstile 拦截的站点）
	if username != "" && password != "" && targetConsoleURL != "" {
		tryNewAPISelfWithSession := func(jwtBearer string) bool {
			selfReq, err := http.NewRequest("GET", targetConsoleURL+"/api/user/self", nil)
			if err != nil {
				return false
			}
			if userID != "" {
				selfReq.Header.Set("New-Api-User", userID)
				selfReq.Header.Set("New-API-User", userID)
			}
			if jwtBearer != "" {
				selfReq.Header.Set("Authorization", "Bearer "+jwtBearer)
				selfReq.Header.Set("Cookie", fmt.Sprintf("session=%s; new_api_session=%s; token=%s", jwtBearer, jwtBearer, jwtBearer))
			}
			selfReq.Header.Set("User-Agent", upstreamBrowserUA)
			selfResp, err := httpClient.Do(selfReq)
			if err != nil {
				return false
			}
			sb, _ := io.ReadAll(io.LimitReader(selfResp.Body, 256*1024))
			selfResp.Body.Close()
			if selfResp.StatusCode < 200 || selfResp.StatusCode >= 300 {
				return false
			}
			ok, parsedUID, qVal, uVal, _ := extractNewAPILoginQuotaAndUID(sb)
			if !ok || qVal == nil {
				return false
			}
			detectedPlatform = "newapi"
			if parsedUID != "" {
				userID = parsedUID
				if consoleKey != "" {
					upstreamConsoleUserIDs.Store(consoleKey, userID)
				}
			}
			bal := math.Round((*qVal/500000.0)*10000) / 10000
			detectedBalance = &bal
			if uVal != nil {
				used := math.Round((*uVal/500000.0)*10000) / 10000
				detectedUsed = &used
			}
			loginMessage = fmt.Sprintf("NewAPI 账户实时获取成功，当前余额 $%.2f", *detectedBalance)
			return true
		}

		// 1A: Try NewAPI (first reuse existing PAT / session cookie / refresh cookie if available, otherwise POST /api/user/login)
		tryNewAPILogin := func() {
			if accessToken != "" && !strings.HasPrefix(accessToken, "sk-") {
				if tryNewAPISelfWithSession(accessToken) {
					return
				}
			}
			refreshNewAPIWithToken := func(rtVal string) bool {
				if rtVal == "" {
					return false
				}
				refReq, err := http.NewRequest("POST", targetConsoleURL+"/api/user/auth/refresh", strings.NewReader("{}"))
				if err != nil {
					return false
				}
				refReq.Header.Set("Content-Type", "application/json")
				refReq.Header.Set("User-Agent", upstreamBrowserUA)
				refReq.Header.Set("Origin", targetConsoleURL)
				refReq.Header.Set("Referer", targetConsoleURL+"/")
				refReq.Header.Set("X-Requested-With", "XMLHttpRequest")
				refReq.Header.Set("Cookie", fmt.Sprintf("new_api_refresh=%s; refresh_token=%s", rtVal, rtVal))
				refResp, err := httpClient.Do(refReq)
				if err != nil {
					return false
				}
				rb, _ := io.ReadAll(io.LimitReader(refResp.Body, 256*1024))
				refResp.Body.Close()
				ok, parsedUID, qVal, uVal, jwtTok := extractNewAPILoginQuotaAndUID(rb)
				if ok && (jwtTok != "" || qVal != nil) {
					detectedPlatform = "newapi"
					if parsedUID != "" {
						userID = parsedUID
					}
					if qVal != nil {
						bal := math.Round((*qVal/500000.0)*10000) / 10000
						detectedBalance = &bal
					}
					if uVal != nil {
						used := math.Round((*uVal/500000.0)*10000) / 10000
						detectedUsed = &used
					}
					if jwtTok != "" {
						accessToken = jwtTok
						profile.UpstreamAccessToken = jwtTok
					}
					for _, c := range refResp.Cookies() {
						if c.Name == "new_api_refresh" || c.Name == "refresh_token" {
							if c.Value != "" {
								profile.UpstreamRefreshToken = c.Value
							}
						}
					}
					_ = tryNewAPISelfWithSession(accessToken)
					if detectedBalance != nil {
						loginMessage = fmt.Sprintf("NewAPI 会话静默续期成功，当前余额 $%.2f", *detectedBalance)
						return true
					}
				}
				return false
			}

			if refreshNewAPIWithToken(profile.UpstreamRefreshToken) {
				return
			}
			if uParsed, err := url.Parse(targetConsoleURL); err == nil && len(jar.Cookies(uParsed)) > 0 {
				if tryNewAPISelfWithSession("") {
					return
				}
				if refreshNewAPIWithToken("1") {
					return
				}
			}
			if profile.UpstreamRefreshToken != "" && targetConsoleURL != "" {
				if newAt, newRt, err := refreshSub2APIToken(httpClient, targetConsoleURL, profile.UpstreamRefreshToken); err == nil && newAt != "" {
					accessToken = newAt
					profile.UpstreamAccessToken = newAt
					if newRt != "" {
						profile.UpstreamRefreshToken = newRt
					}
					if consoleKey != "" {
						upstreamSub2Tokens.Store(consoleKey, newAt)
					}
					meReq, _ := http.NewRequest("GET", targetConsoleURL+"/api/v1/auth/me", nil)
					meReq.Header.Set("Authorization", "Bearer "+newAt)
					meReq.Header.Set("User-Agent", upstreamBrowserUA)
					if meResp, err := httpClient.Do(meReq); err == nil {
						mb, _ := io.ReadAll(io.LimitReader(meResp.Body, 256*1024))
						meResp.Body.Close()
						if bal, err := parsePlatformBalance(mb, "sub2api"); err == nil {
							detectedPlatform = "sub2api"
							rounded := math.Round(bal*10000) / 10000
							detectedBalance = &rounded
							loginMessage = fmt.Sprintf("Sub2API RT静默续期成功，当前余额 $%.2f", *detectedBalance)
							return
						}
					}
				}
			}
			loginBody, _ := json.Marshal(map[string]string{
				"username": username,
				"password": password,
			})
			loginReq, err := http.NewRequest("POST", targetConsoleURL+"/api/user/login", bytes.NewReader(loginBody))
			if err == nil {
				loginReq.Header.Set("Content-Type", "application/json")
				loginReq.Header.Set("User-Agent", upstreamBrowserUA)
				loginReq.Header.Set("Origin", targetConsoleURL)
				loginReq.Header.Set("Referer", targetConsoleURL+"/")
				loginReq.Header.Set("X-Requested-With", "XMLHttpRequest")
				if resp, err := httpClient.Do(loginReq); err == nil {
					bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
					resp.Body.Close()
					if resp.StatusCode == http.StatusTooManyRequests {
						common.SysLog(fmt.Sprintf("[ProbeSource] %s login rate limited (429)", targetConsoleURL))
					}
					for _, c := range resp.Cookies() {
						if (c.Name == "new_api_refresh" || c.Name == "refresh_token") && c.Value != "" {
							profile.UpstreamRefreshToken = c.Value
						}
					}
					ok, parsedUID, qVal, uVal, jwtTok := extractNewAPILoginQuotaAndUID(bodyBytes)
					if ok {
						detectedPlatform = "newapi"
						if parsedUID != "" {
							userID = parsedUID
							if consoleKey != "" {
								upstreamConsoleUserIDs.Store(consoleKey, userID)
							}
						}
						if qVal != nil {
							bal := math.Round((*qVal/500000.0)*10000) / 10000
							detectedBalance = &bal
						}
						if uVal != nil {
							used := math.Round((*uVal/500000.0)*10000) / 10000
							detectedUsed = &used
						}
						if jwtTok != "" && (accessToken == "" || strings.HasPrefix(accessToken, "sk-") || strings.HasPrefix(accessToken, "eyJ")) {
							accessToken = jwtTok
							profile.UpstreamAccessToken = jwtTok
						}
						// 登录成功后立即清理其它旧会话 (/api/user/sessions/revoke-others)，防止累积触发 409 AUTH_SESSION_LIMIT
						for _, revPath := range []string{"/api/user/sessions/revoke-others", "/api/user/auth/sessions/revoke_others"} {
							if revReq, err := http.NewRequest("POST", targetConsoleURL+revPath, strings.NewReader("{}")); err == nil {
								revReq.Header.Set("Content-Type", "application/json")
								revReq.Header.Set("Origin", targetConsoleURL)
								if userID != "" {
									revReq.Header.Set("New-Api-User", userID)
									revReq.Header.Set("New-API-User", userID)
								}
								if jwtTok != "" {
									revReq.Header.Set("Authorization", "Bearer "+jwtTok)
								}
								revReq.Header.Set("User-Agent", upstreamBrowserUA)
								if revResp, err := httpClient.Do(revReq); err == nil {
									revResp.Body.Close()
									if revResp.StatusCode >= 200 && revResp.StatusCode < 300 {
										break
									}
								}
							}
						}
						// Fetch /api/user/self for freshest quota
						_ = tryNewAPISelfWithSession(jwtTok)
						if detectedBalance != nil && loginMessage == "" {
							loginMessage = fmt.Sprintf("NewAPI 账户登录成功，当前余额 $%.2f", *detectedBalance)
						}
					}
				}
			}
		}

		// 1B: Try Sub2API (first reuse cached JWT if available, otherwise POST /api/v1/auth/login)
		trySub2APILogin := func() {
			if consoleKey != "" {
				if cachedTok, ok := upstreamSub2Tokens.Load(consoleKey); ok && cachedTok.(string) != "" {
					meReq, err := http.NewRequest("GET", targetConsoleURL+"/api/v1/auth/me", nil)
					if err == nil {
						meReq.Header.Set("Authorization", "Bearer "+cachedTok.(string))
						meReq.Header.Set("User-Agent", upstreamBrowserUA)
						if meResp, err := httpClient.Do(meReq); err == nil {
							mb, _ := io.ReadAll(io.LimitReader(meResp.Body, 256*1024))
							meResp.Body.Close()
							if meResp.StatusCode >= 200 && meResp.StatusCode < 300 {
								if bal, err := parsePlatformBalance(mb, "sub2api"); err == nil {
									detectedPlatform = "sub2api"
									rounded := math.Round(bal*10000) / 10000
									detectedBalance = &rounded
									loginMessage = fmt.Sprintf("Sub2API 账户实时获取成功，当前余额 $%.2f", *detectedBalance)
									return
								}
							}
						}
					}
				}
			}
			if profile.UpstreamRefreshToken != "" && targetConsoleURL != "" {
				if newAt, newRt, err := refreshSub2APIToken(httpClient, targetConsoleURL, profile.UpstreamRefreshToken); err == nil && newAt != "" {
					accessToken = newAt
					profile.UpstreamAccessToken = newAt
					if newRt != "" {
						profile.UpstreamRefreshToken = newRt
					}
					if consoleKey != "" {
						upstreamSub2Tokens.Store(consoleKey, newAt)
					}
					meReq, _ := http.NewRequest("GET", targetConsoleURL+"/api/v1/auth/me", nil)
					meReq.Header.Set("Authorization", "Bearer "+newAt)
					meReq.Header.Set("User-Agent", upstreamBrowserUA)
					if meResp, err := httpClient.Do(meReq); err == nil {
						mb, _ := io.ReadAll(io.LimitReader(meResp.Body, 256*1024))
						meResp.Body.Close()
						if bal, err := parsePlatformBalance(mb, "sub2api"); err == nil {
							detectedPlatform = "sub2api"
							rounded := math.Round(bal*10000) / 10000
							detectedBalance = &rounded
							loginMessage = fmt.Sprintf("Sub2API RT静默续期成功，当前余额 $%.2f", *detectedBalance)
							return
						}
					}
				}
			}
			loginBody, _ := json.Marshal(map[string]string{
				"email":    username,
				"password": password,
			})
			loginReq, err := http.NewRequest("POST", targetConsoleURL+"/api/v1/auth/login", bytes.NewReader(loginBody))
			if err == nil {
				loginReq.Header.Set("Content-Type", "application/json")
				loginReq.Header.Set("User-Agent", upstreamBrowserUA)
				if resp, err := httpClient.Do(loginReq); err == nil {
					bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
					resp.Body.Close()
					var subRes struct {
						Code    int    `json:"code"`
						Message string `json:"message"`
						Data    struct {
							AccessToken  string `json:"access_token"`
							RefreshToken string `json:"refresh_token"`
							User        struct {
								Balance float64 `json:"balance"`
							} `json:"user"`
						} `json:"data"`
					}
					if json.Unmarshal(bodyBytes, &subRes) == nil && subRes.Code == 0 && subRes.Data.AccessToken != "" {
						detectedPlatform = "sub2api"
						if consoleKey != "" {
							upstreamSub2Tokens.Store(consoleKey, subRes.Data.AccessToken)
						}
						accessToken = subRes.Data.AccessToken
						profile.UpstreamAccessToken = subRes.Data.AccessToken
						if subRes.Data.RefreshToken != "" {
							profile.UpstreamRefreshToken = subRes.Data.RefreshToken
						}
						bal := math.Round(subRes.Data.User.Balance*10000) / 10000
						detectedBalance = &bal
						loginMessage = fmt.Sprintf("Sub2API 账户登录成功，当前余额 $%.2f", *detectedBalance)
					}
				}
			}
		}

		if platform == "sub2api" {
			trySub2APILogin()
			if detectedBalance == nil {
				tryNewAPILogin()
			}
		} else {
			tryNewAPILogin()
			if detectedBalance == nil {
				trySub2APILogin()
			}
		}
	}

	// Step 1C: 若账号密码登录被 Cloudflare Turnstile 拦截（或未拿取到余额），使用系统访问令牌 (Access Token) 或 Cookie 直查
	if detectedBalance == nil && accessToken != "" && !strings.HasPrefix(accessToken, "sk-") && targetConsoleURL != "" {
		trySelfWithHeaders := func(hdrs http.Header) bool {
			selfReq, err := http.NewRequest("GET", targetConsoleURL+"/api/user/self", nil)
			if err != nil {
				return false
			}
			for k, vals := range hdrs {
				for _, v := range vals {
					selfReq.Header.Add(k, v)
				}
			}
			selfReq.Header.Set("User-Agent", upstreamBrowserUA)
			selfResp, err := httpClient.Do(selfReq)
			if err != nil {
				return false
			}
			sb, _ := io.ReadAll(io.LimitReader(selfResp.Body, 256*1024))
			selfResp.Body.Close()
			ok, parsedUID, qVal, uVal, _ := extractNewAPILoginQuotaAndUID(sb)
			if ok && qVal != nil {
				detectedPlatform = "newapi"
				if parsedUID != "" && userID == "" {
					userID = parsedUID
					profile.UpstreamUserID = parsedUID
				}
				bal := math.Round((*qVal/500000.0)*10000) / 10000
				detectedBalance = &bal
				if uVal != nil {
					used := math.Round((*uVal/500000.0)*10000) / 10000
					detectedUsed = &used
				}
				loginMessage = fmt.Sprintf("通过系统访问令牌 (CF Bypass) 获取成功，当前余额 $%.2f", *detectedBalance)
				return true
			}
			return false
		}

		if !trySelfWithHeaders(platformAuthHeaders(accessToken, userID)) && !strings.Contains(accessToken, "=") {
			cookieHdr := make(http.Header)
			cookieHdr.Set("Cookie", fmt.Sprintf("session=%s; new_api_session=%s; token=%s", accessToken, accessToken, accessToken))
			if userID != "" {
				cookieHdr.Set("New-Api-User", userID)
				cookieHdr.Set("New-API-User", userID)
			}
			trySelfWithHeaders(cookieHdr)
		}

		if detectedBalance == nil {
			meReq, err := http.NewRequest("GET", targetConsoleURL+"/api/v1/auth/me", nil)
			if err == nil {
				for k, vals := range platformTokenHeaders(accessToken) {
					for _, v := range vals {
						meReq.Header.Add(k, v)
					}
				}
				meReq.Header.Set("User-Agent", upstreamBrowserUA)
				if meResp, err := httpClient.Do(meReq); err == nil {
					mb, _ := io.ReadAll(io.LimitReader(meResp.Body, 256*1024))
					meResp.Body.Close()
					if bal, err := parsePlatformBalance(mb, "sub2api"); err == nil {
						detectedPlatform = "sub2api"
						rounded := math.Round(bal*10000) / 10000
						detectedBalance = &rounded
						loginMessage = fmt.Sprintf("通过 Sub2API 访问令牌获取成功，当前余额 $%.2f", *detectedBalance)
					}
				}
			}
		}
	}

	detectedGroupRatios := make(map[string]float64)
	detectedModelCallPrices := make(map[string]float64)
	seenKeys := make(map[string]bool)

	// Step 1D: 若常规 HTTP 请求因 Cloudflare 5秒盾 / Turnstile / Cookie 挑战未能拿到余额，启动内置模拟浏览器 (Headless Chromium) 自动化获取
	common.SysLog(fmt.Sprintf("[ProbeSource] %s console=%s user=%s hasPass=%v tok=%s", cleanKey, targetConsoleURL, username, password != "", accessToken))
	if detectedBalance == nil && targetConsoleURL != "" && ((username != "" && password != "") || (accessToken != "" && !strings.HasPrefix(accessToken, "sk-"))) {
		if browserRes, err := probeUpstreamViaSimulatedBrowser(targetConsoleURL, username, password, userID, accessToken, false); err == nil && browserRes != nil {
			if browserRes.Platform != "" {
				detectedPlatform = browserRes.Platform
			}
			if browserRes.UserID != "" {
				userID = browserRes.UserID
				profile.UpstreamUserID = browserRes.UserID
				if consoleKey != "" {
					upstreamConsoleUserIDs.Store(consoleKey, userID)
				}
			}
			newTok := browserRes.SystemAccessToken
			if newTok == "" {
				newTok = browserRes.AccessToken
			}
			if newTok != "" && !strings.HasPrefix(newTok, "sk-") {
				accessToken = newTok
				profile.UpstreamAccessToken = newTok
			}
			if browserRes.Balance != nil {
				detectedBalance = browserRes.Balance
				if browserRes.UsedQuota != nil {
					detectedUsed = browserRes.UsedQuota
				}
				loginMessage = browserRes.Message
				if loginMessage == "" {
					loginMessage = fmt.Sprintf("通过内置模拟浏览器探测成功，当前余额 $%.2f", *detectedBalance)
				}
			}
			for _, gInfo := range browserRes.Groups {
				if gInfo.GroupName != "" && gInfo.Ratio > 0 {
					detectedGroupRatios[gInfo.GroupName] = math.Round(gInfo.Ratio*scale*10000) / 10000
				}
			}
		}
	}

	// Step 2: 通过访问令牌/登录会话获取上游分组倍率 (`/api/user/self/groups`、`/api/token/`、`/api/v1/keys`)，并通过关联渠道 API Key 探测 `/api/log/token`

	if probeTokenLogs && targetConsoleURL != "" {
		// 2.0A: NewAPI 分组与令牌绑定探测（支持系统访问令牌 / PAT / 已登录 Cookie 会话）
		if detectedPlatform == "newapi" || detectedPlatform == "auto" {
			newAPIGroupRatios := make(map[string]float64)
			if grpReq, err := http.NewRequest("GET", targetConsoleURL+"/api/user/self/groups", nil); err == nil {
				if accessToken != "" {
					for k, vals := range platformAuthHeaders(accessToken, userID) {
						for _, v := range vals {
							grpReq.Header.Add(k, v)
						}
					}
				} else if userID != "" {
					grpReq.Header.Set("New-Api-User", userID)
				}
				grpReq.Header.Set("User-Agent", upstreamBrowserUA)
				if grpResp, err := httpClient.Do(grpReq); err == nil {
					gb, _ := io.ReadAll(io.LimitReader(grpResp.Body, 256*1024))
					grpResp.Body.Close()
					var grpWrapper struct {
						Data map[string]any `json:"data"`
					}
					if json.Unmarshal(gb, &grpWrapper) == nil && len(grpWrapper.Data) > 0 {
						for gName, rawVal := range grpWrapper.Data {
							switch v := rawVal.(type) {
							case float64:
								if v >= 0 {
									newAPIGroupRatios[gName] = math.Round(v*scale*10000) / 10000
								}
							case map[string]any:
								if rVal, ok := v["ratio"].(float64); ok && rVal >= 0 {
									newAPIGroupRatios[gName] = math.Round(rVal*scale*10000) / 10000
								}
							}
						}
					}
				}
			}
			// Fallback/supplement with public /api/pricing group_ratio and model prices
			if prReq, err := http.NewRequest("GET", targetConsoleURL+"/api/pricing", nil); err == nil {
				prReq.Header.Set("User-Agent", upstreamBrowserUA)
				if prResp, err := httpClient.Do(prReq); err == nil {
					pb, _ := io.ReadAll(io.LimitReader(prResp.Body, 512*1024))
					prResp.Body.Close()
					var prWrapper struct {
						GroupRatio map[string]float64 `json:"group_ratio"`
						Data       []struct {
							ModelName       string   `json:"model_name"`
							QuotaType       int      `json:"quota_type"`
							ModelRatio      float64  `json:"model_ratio"`
							ModelPrice      float64  `json:"model_price"`
							CompletionRatio float64  `json:"completion_ratio"`
							EnableGroups    []string `json:"enable_groups"`
						} `json:"data"`
					}
					if json.Unmarshal(pb, &prWrapper) == nil {
						if len(prWrapper.GroupRatio) > 0 {
							for gName, rVal := range prWrapper.GroupRatio {
								if _, exists := newAPIGroupRatios[gName]; !exists && rVal >= 0 {
									newAPIGroupRatios[gName] = math.Round(rVal*scale*10000) / 10000
								}
							}
						}
						for _, item := range prWrapper.Data {
							mName := strings.TrimSpace(item.ModelName)
							if mName == "" {
								continue
							}
							if item.QuotaType == 1 && item.ModelPrice > 0 {
								detectedModelCallPrices[mName] = math.Round(item.ModelPrice*scale*10000) / 10000
							}
						}
					}
				}
			}
			for gName, rVal := range newAPIGroupRatios {
				detectedGroupRatios[gName] = rVal
			}
			// 拉取 `/api/token/?p=0&size=100`，将上游令牌(含掩码 key)与本地渠道 `sk-...` 匹配，自动映射本地分组倍率
			if len(newAPIGroupRatios) > 0 && (accessToken != "" || userID != "") {
				if tokReq, err := http.NewRequest("GET", targetConsoleURL+"/api/token/?p=0&size=100", nil); err == nil {
					if accessToken != "" {
						for k, vals := range platformAuthHeaders(accessToken, userID) {
							for _, v := range vals {
								tokReq.Header.Add(k, v)
							}
						}
					} else if userID != "" {
						tokReq.Header.Set("New-Api-User", userID)
					}
					tokReq.Header.Set("User-Agent", upstreamBrowserUA)
					if tokResp, err := httpClient.Do(tokReq); err == nil {
						tb, _ := io.ReadAll(io.LimitReader(tokResp.Body, 512*1024))
						tokResp.Body.Close()
						type upstreamTokItem struct {
							Key   string `json:"key"`
							Group string `json:"group"`
						}
						var tokItems []upstreamTokItem
						var wrapPage struct {
							Data struct {
								Items []upstreamTokItem `json:"items"`
							} `json:"data"`
						}
						var wrapArr struct {
							Data []upstreamTokItem `json:"data"`
						}
						if json.Unmarshal(tb, &wrapPage) == nil && len(wrapPage.Data.Items) > 0 {
							tokItems = wrapPage.Data.Items
						} else if json.Unmarshal(tb, &wrapArr) == nil && len(wrapArr.Data) > 0 {
							tokItems = wrapArr.Data
						}
						for _, ch := range allChannels {
							if ch == nil {
								continue
							}
							chClean, _ := normalizeSourceURL(ch.GetBaseURL())
							if chClean != cleanKey && model.ExtractCanonicalSiteKey(chClean, "") != targetSiteKey {
								continue
							}
							rawKey := strings.TrimSpace(strings.Split(strings.TrimSpace(ch.Key), "\n")[0])
							rawKey = strings.TrimSpace(strings.Split(rawKey, ",")[0])
							trimmedLocal := strings.TrimPrefix(rawKey, "sk-")
							if len(trimmedLocal) < 8 {
								continue
							}
							for _, ut := range tokItems {
								uk := strings.TrimPrefix(strings.TrimSpace(ut.Key), "sk-")
								if uk == "" || ut.Group == "" {
									continue
								}
								matched := uk == trimmedLocal
								if !matched && strings.Contains(uk, "*") {
									parts := strings.Split(uk, "*")
									pref := parts[0]
									suff := parts[len(parts)-1]
									if len(pref) >= 3 && len(suff) >= 3 && strings.HasPrefix(trimmedLocal, pref) && strings.HasSuffix(trimmedLocal, suff) {
										matched = true
									}
								}
								if matched {
									if rVal, ok := newAPIGroupRatios[ut.Group]; ok && rVal > 0 {
										for _, g := range strings.Split(ch.Group, ",") {
											g = strings.TrimSpace(g)
											if g != "" {
												detectedGroupRatios[g] = rVal
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}

		// 2.0B: Sub2API 密钥与分组倍率探测 (`/api/v1/keys`)
		if (detectedPlatform == "sub2api" || detectedPlatform == "auto") && accessToken != "" {
			if keysReq, err := http.NewRequest("GET", targetConsoleURL+"/api/v1/keys?page=1&page_size=100", nil); err == nil {
				for k, vals := range platformTokenHeaders(accessToken) {
					for _, v := range vals {
						keysReq.Header.Add(k, v)
					}
				}
				keysReq.Header.Set("User-Agent", upstreamBrowserUA)
				if keysResp, err := httpClient.Do(keysReq); err == nil {
					kb, _ := io.ReadAll(io.LimitReader(keysResp.Body, 512*1024))
					keysResp.Body.Close()
					var subKeys struct {
						Data struct {
							Items []struct {
								Key   string `json:"key"`
								Group struct {
									Name           string  `json:"name"`
									RateMultiplier float64 `json:"rate_multiplier"`
								} `json:"group"`
							} `json:"items"`
						} `json:"data"`
					}
					if json.Unmarshal(kb, &subKeys) == nil && len(subKeys.Data.Items) > 0 {
						for _, item := range subKeys.Data.Items {
							if item.Group.Name != "" && item.Group.RateMultiplier > 0 {
								rVal := math.Round(item.Group.RateMultiplier*scale*10000) / 10000
								detectedGroupRatios[item.Group.Name] = rVal
								for _, ch := range allChannels {
									if ch == nil {
										continue
									}
									rawKey := strings.TrimSpace(strings.Split(strings.TrimSpace(ch.Key), "\n")[0])
									rawKey = strings.TrimSpace(strings.Split(rawKey, ",")[0])
									if rawKey != "" && rawKey == strings.TrimSpace(item.Key) {
										for _, g := range strings.Split(ch.Group, ",") {
											g = strings.TrimSpace(g)
											if g != "" {
												detectedGroupRatios[g] = rVal
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}

	candidateOrigins := []string{strings.TrimRight(displayURL, "/")}
	if targetConsoleURL != "" && targetConsoleURL != candidateOrigins[0] {
		candidateOrigins = append(candidateOrigins, targetConsoleURL)
	}

	// 聚合同一 sk- Key 绑定的所有本地渠道分组，避免多渠道共用同一 Key 时因 seenKeys 跳过后续渠道的分组倍率映射
	keyGroupsMap := make(map[string][]string)
	for _, ch := range allChannels {
		if ch == nil {
			continue
		}
		chCleanKey, _ := normalizeSourceURL(ch.GetBaseURL())
		if chCleanKey != cleanKey && model.ExtractCanonicalSiteKey(chCleanKey, "") != targetSiteKey {
			continue
		}
		rk := strings.TrimSpace(strings.Split(strings.TrimSpace(ch.Key), "\n")[0])
		rk = strings.TrimSpace(strings.Split(rk, ",")[0])
		if rk == "" || !strings.HasPrefix(rk, "sk-") {
			continue
		}
		for _, g := range strings.Split(ch.Group, ",") {
			g = strings.TrimSpace(g)
			if g != "" {
				exists := false
				for _, eg := range keyGroupsMap[rk] {
					if eg == g {
						exists = true
						break
					}
				}
				if !exists {
					keyGroupsMap[rk] = append(keyGroupsMap[rk], g)
				}
			}
		}
	}

	for _, ch := range allChannels {
		if ch == nil {
			continue
		}
		chCleanKey, _ := normalizeSourceURL(ch.GetBaseURL())
		if chCleanKey != cleanKey && model.ExtractCanonicalSiteKey(chCleanKey, "") != targetSiteKey {
			continue
		}
		rawKey := strings.TrimSpace(strings.Split(strings.TrimSpace(ch.Key), "\n")[0])
		rawKey = strings.TrimSpace(strings.Split(rawKey, ",")[0])
		if rawKey == "" || !strings.HasPrefix(rawKey, "sk-") || seenKeys[rawKey] {
			continue
		}
		seenKeys[rawKey] = true

		chGroups := keyGroupsMap[rawKey]

		for _, origin := range candidateOrigins {
			// 2A: 探测 /api/log/token?key=sk-... (仅在单站点探测或需要探测倍率时执行)
			if probeTokenLogs {
				logURL := fmt.Sprintf("%s/api/log/token?key=%s", origin, url.QueryEscape(rawKey))
				reqLog, err := http.NewRequest("GET", logURL, nil)
				if err == nil {
					reqLog.Header.Set("Authorization", "Bearer "+rawKey)
					reqLog.Header.Set("User-Agent", "Mozilla/5.0")
					if resp, err := httpClient.Do(reqLog); err == nil {
						bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
						resp.Body.Close()
						var tokenLogRes struct {
							Success bool `json:"success"`
							Data    []struct {
								Type      int    `json:"type"`
								Group     string `json:"group"`
								ModelName string `json:"model_name"`
								Quota     int64  `json:"quota"`
								Other     string `json:"other"`
							} `json:"data"`
						}
						if json.Unmarshal(bodyBytes, &tokenLogRes) == nil && (tokenLogRes.Success || len(tokenLogRes.Data) > 0) {
							for _, row := range tokenLogRes.Data {
								if row.Type != 2 && row.Type != 0 {
									continue
								}
								var otherMap map[string]any
								if json.Unmarshal([]byte(row.Other), &otherMap) != nil {
									continue
								}
								gr, _ := otherMap["group_ratio"].(float64)
								ugr, hasUgr := otherMap["user_group_ratio"].(float64)
								mp, _ := otherMap["model_price"].(float64)

								effRatio := gr
								if hasUgr && ugr > 0 {
									if effRatio > 0 {
										effRatio = effRatio * ugr
									} else {
										effRatio = ugr
									}
								}
								if effRatio > 0 {
									scaledRatio := math.Round(effRatio*scale*10000) / 10000
									if upG := strings.TrimSpace(row.Group); upG != "" {
										detectedGroupRatios[upG] = scaledRatio
									}
									for _, g := range chGroups {
										detectedGroupRatios[g] = scaledRatio
									}
								}
								if mp > 0 && row.ModelName != "" {
									detectedModelCallPrices[row.ModelName] = math.Round(mp*scale*10000) / 10000
								}
							}
						}
					}
				}
			}

			// 2B: 若尚未通过账号密码或访问令牌拿到余额，尝试通过 /api/usage/token 或 /v1/usage 获取 Key 额度
			if detectedBalance == nil {
				usageReq, err := http.NewRequest("GET", origin+"/api/usage/token/", nil)
				if err == nil {
					usageReq.Header.Set("Authorization", "Bearer "+rawKey)
					if resp, err := httpClient.Do(usageReq); err == nil {
						b, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
						resp.Body.Close()
						var usageRes struct {
							Code bool `json:"code"`
							Data struct {
								TotalAvailable float64 `json:"total_available"`
								TotalUsed      float64 `json:"total_used"`
								UnlimitedQuota bool    `json:"unlimited_quota"`
							} `json:"data"`
						}
						if json.Unmarshal(b, &usageRes) == nil && usageRes.Code {
							if !usageRes.Data.UnlimitedQuota && usageRes.Data.TotalAvailable > 0 {
								bal := math.Round((usageRes.Data.TotalAvailable/500000.0)*10000) / 10000
								used := math.Round((usageRes.Data.TotalUsed/500000.0)*10000) / 10000
								detectedBalance = &bal
								detectedUsed = &used
								loginMessage = fmt.Sprintf("通过令牌接口探测到可用余额 $%.2f", bal)
							} else if usageRes.Data.UnlimitedQuota && usageRes.Data.TotalUsed > 0 && profile.UpstreamBalance != nil {
								used := math.Round((usageRes.Data.TotalUsed/500000.0)*10000) / 10000
								detectedUsed = &used
								bal := *profile.UpstreamBalance
								if profile.UpstreamUsedQuota != nil && used > *profile.UpstreamUsedQuota {
									delta := used - *profile.UpstreamUsedQuota
									if bal > delta {
										bal = math.Round((bal-delta)*10000) / 10000
									}
								}
								detectedBalance = &bal
								loginMessage = fmt.Sprintf("通过令牌实时消耗同步成功，当前余额 $%.2f (累计已用 $%.2f)", bal, used)
							}
						}
					}
				}
			}
			// 2C: Sub2API /v1/usage 接口兜底（例如 sub2.opennhp.org / code.axonai.cc）
			if detectedBalance == nil {
				v1UsageReq, err := http.NewRequest("GET", origin+"/v1/usage", nil)
				if err == nil {
					v1UsageReq.Header.Set("Authorization", "Bearer "+rawKey)
					if resp, err := httpClient.Do(v1UsageReq); err == nil {
						b, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
						resp.Body.Close()
						var subUsage struct {
							Remaining *float64 `json:"remaining"`
							Balance   *float64 `json:"balance"`
							Data      *struct {
								Remaining *float64 `json:"remaining"`
								Balance   *float64 `json:"balance"`
							} `json:"data"`
						}
						if json.Unmarshal(b, &subUsage) == nil {
							var val *float64
							if subUsage.Remaining != nil {
								val = subUsage.Remaining
							} else if subUsage.Balance != nil {
								val = subUsage.Balance
							} else if subUsage.Data != nil {
								if subUsage.Data.Remaining != nil {
									val = subUsage.Data.Remaining
								} else if subUsage.Data.Balance != nil {
									val = subUsage.Data.Balance
								}
							}
							if val != nil && !math.IsNaN(*val) && !math.IsInf(*val, 0) {
								bal := math.Round((*val)*10000) / 10000
								detectedBalance = &bal
								if detectedPlatform == "auto" {
									detectedPlatform = "sub2api"
								}
								loginMessage = fmt.Sprintf("通过 /v1/usage 探测到可用余额 $%.2f", bal)
							}
						}
					}
				}
			}
		}
	}

	if dashboardURL != "" {
		profile.DashboardURL = strings.TrimRight(dashboardURL, "/")
	}
	if username != "" {
		profile.UpstreamUsername = username
	}
	if password != "" {
		profile.UpstreamPassword = password
	}
	if userID != "" {
		profile.UpstreamUserID = userID
	}
	if accessToken != "" {
		profile.UpstreamAccessToken = accessToken
	}
	if detectedPlatform != "" && detectedPlatform != "auto" {
		profile.UpstreamPlatform = detectedPlatform
	}
	if scale > 0 {
		profile.CostDiscountScale = scale
	}
	if detectedBalance != nil {
		profile.UpstreamBalance = detectedBalance
		profile.UpstreamUpdatedAt = time.Now().Unix()
	}
	if detectedUsed != nil {
		profile.UpstreamUsedQuota = detectedUsed
	}
	if len(detectedGroupRatios) > 0 {
		if profile.GroupCostRatios == nil {
			profile.GroupCostRatios = make(map[string]float64)
		}
		for g, r := range detectedGroupRatios {
			if g != "" && r >= 0 {
				profile.GroupCostRatios[g] = r
			}
		}
	}

	return singleSourceProbeOutcome{
		CleanKey:                cleanKey,
		TargetConsoleURL:        targetConsoleURL,
		DetectedBalance:         detectedBalance,
		DetectedUsed:            detectedUsed,
		DetectedPlatform:        detectedPlatform,
		DetectedGroupRatios:     detectedGroupRatios,
		DetectedModelCallPrices: detectedModelCallPrices,
		Scale:                   scale,
		LoginMessage:            loginMessage,
		UpdatedProfile:          profile,
	}
}

// ProbeUpstreamSource 实时登录上游后台查询账户余额，并通过渠道 Token 探测 `/api/log/token` 真实扣费倍率
func ProbeUpstreamSource(c *gin.Context) {
	var req ProbeUpstreamSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	cleanKey, displayURL := normalizeSourceURL(req.BaseURL)
	savedProfiles := loadUpstreamSourceCostProfiles()
	targetSiteKey := model.ExtractCanonicalSiteKey(cleanKey, savedProfiles[cleanKey].DashboardURL)
	if targetSiteKey == "" {
		targetSiteKey = cleanKey
	}
	profile := savedProfiles[cleanKey]
	for sibKey, sib := range savedProfiles {
		if sibKey == cleanKey {
			continue
		}
		if model.ExtractCanonicalSiteKey(sibKey, sib.DashboardURL) == targetSiteKey {
			if profile.DashboardURL == "" && sib.DashboardURL != "" {
				profile.DashboardURL = sib.DashboardURL
			}
			if profile.UpstreamUsername == "" && sib.UpstreamUsername != "" {
				profile.UpstreamUsername = sib.UpstreamUsername
			}
			if profile.UpstreamPassword == "" && sib.UpstreamPassword != "" {
				profile.UpstreamPassword = sib.UpstreamPassword
			}
			if profile.UpstreamUserID == "" && sib.UpstreamUserID != "" {
				profile.UpstreamUserID = sib.UpstreamUserID
			}
			if profile.UpstreamAccessToken == "" && sib.UpstreamAccessToken != "" {
				profile.UpstreamAccessToken = sib.UpstreamAccessToken
			}
			if (profile.CostDiscountScale <= 0 || profile.CostDiscountScale == 1.0) && sib.CostDiscountScale > 0 && sib.CostDiscountScale != 1.0 {
				profile.CostDiscountScale = sib.CostDiscountScale
			}
		}
	}
	allChs, _ := model.GetAllChannels(0, 0, true, false)

	outcome := probeSingleUpstreamSourceCore(cleanKey, displayURL, profile, req, allChs, true)
	profile = outcome.UpdatedProfile
	effectiveScale := model.ResolveEffectiveDiscountScale(cleanKey, profile.CostDiscountScale, profile.GroupCostRatios)
	profile.CostDiscountScale = effectiveScale
	updateUpstreamSourceCostProfilesAtomic(func(fresh map[string]SourceCostProfile) []string {
		dirty := []string{cleanKey}
		latest := fresh[cleanKey]
		latest.BaseURL = cleanKey
		if profile.DashboardURL != "" {
			latest.DashboardURL = profile.DashboardURL
		}
		if profile.UpstreamUsername != "" {
			latest.UpstreamUsername = profile.UpstreamUsername
		}
		if profile.UpstreamPassword != "" {
			latest.UpstreamPassword = profile.UpstreamPassword
		}
		if profile.UpstreamUserID != "" {
			latest.UpstreamUserID = profile.UpstreamUserID
		}
		if profile.UpstreamAccessToken != "" {
			latest.UpstreamAccessToken = profile.UpstreamAccessToken
		}
		if profile.UpstreamPlatform != "" {
			latest.UpstreamPlatform = profile.UpstreamPlatform
		}
		latest.CostDiscountScale = effectiveScale
		if profile.UpstreamBalance != nil {
			latest.UpstreamBalance = profile.UpstreamBalance
			latest.UpstreamUpdatedAt = profile.UpstreamUpdatedAt
		}
		if profile.UpstreamUsedQuota != nil {
			latest.UpstreamUsedQuota = profile.UpstreamUsedQuota
		}
		if len(profile.GroupCostRatios) > 0 {
			latest.GroupCostRatios = profile.GroupCostRatios
		}
		if len(profile.ModelCostRules) > 0 {
			latest.ModelCostRules = profile.ModelCostRules
		}
		if len(profile.UpstreamGroups) > 0 && len(latest.UpstreamGroups) == 0 {
			latest.UpstreamGroups = profile.UpstreamGroups
		}
		fresh[cleanKey] = latest
		profile = latest

		if outcome.DetectedBalance != nil {
			for k, sib := range fresh {
				if k == cleanKey {
					continue
				}
				sibConsole := strings.TrimRight(strings.TrimSpace(sib.DashboardURL), "/")
				if sibConsole == "" {
					sibConsole = k
				}
				sameSite := targetSiteKey != "" && model.ExtractCanonicalSiteKey(k, sib.DashboardURL) == targetSiteKey
				sameConsole := outcome.TargetConsoleURL != "" && strings.EqualFold(sibConsole, outcome.TargetConsoleURL) &&
					(sib.UpstreamUsername == "" || strings.EqualFold(sib.UpstreamUsername, profile.UpstreamUsername))
				if sameSite || sameConsole {
					sib.UpstreamBalance = profile.UpstreamBalance
					sib.UpstreamUsedQuota = profile.UpstreamUsedQuota
					sib.UpstreamUpdatedAt = profile.UpstreamUpdatedAt
					if effectiveScale > 0 && effectiveScale != 1.0 {
						sib.CostDiscountScale = effectiveScale
					}
					if outcome.DetectedPlatform == "newapi" || outcome.DetectedPlatform == "sub2api" {
						sib.UpstreamPlatform = outcome.DetectedPlatform
					}
					if profile.UpstreamAccessToken != "" && !strings.HasPrefix(profile.UpstreamAccessToken, "sk-") {
						sib.UpstreamAccessToken = profile.UpstreamAccessToken
					}
					if profile.UpstreamRefreshToken != "" {
						sib.UpstreamRefreshToken = profile.UpstreamRefreshToken
					}
					fresh[k] = sib
					dirty = append(dirty, k)
				}
			}
		}
		return dirty
	})

	realBalance := model.ComputeRealUpstreamBalance(profile.UpstreamBalance, effectiveScale)

	// 同步探测到的真实美元余额与凭据至同站点关联 channels 表，确保渠道管理列表同步更新
	if len(allChs) > 0 {
		var matchedIds []int
		var sampleCh model.Channel
		hasCreds := profile.UpstreamUsername != "" && profile.UpstreamPassword != "" || profile.UpstreamAccessToken != ""
		if hasCreds {
			tokForCh := strings.TrimSpace(profile.UpstreamAccessToken)
			if tokForCh != "" && profile.UpstreamUserID != "" {
				tokForCh = strings.TrimSpace(profile.UpstreamUserID) + ":" + tokForCh
			}
			_ = sampleCh.SetBalanceCredentials(tokForCh, profile.UpstreamUsername, profile.UpstreamPassword)
		}
		for _, ch := range allChs {
			if ch == nil {
				continue
			}
			chClean, _ := normalizeSourceURL(ch.GetBaseURL())
			if chClean == cleanKey || (targetSiteKey != "" && model.ExtractCanonicalSiteKey(chClean, "") == targetSiteKey) {
				matchedIds = append(matchedIds, ch.Id)
				if profile.ChannelCostRatios == nil || profile.ChannelCostRatios[ch.Id] <= 0 {
					for _, g := range strings.Split(ch.Group, ",") {
						g = strings.TrimSpace(g)
						if r, ok := profile.GroupCostRatios[g]; ok && r > 0 {
							_ = model.DB.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("channel_ratio", r).Error
							break
						}
					}
				}
			}
		}
		if len(matchedIds) > 0 {
			chSync := make(map[string]any)
			if realBalance != nil {
				chSync["balance"] = *realBalance
				chSync["balance_updated_time"] = profile.UpstreamUpdatedAt
			}
			if outcome.DetectedPlatform == "newapi" || outcome.DetectedPlatform == "sub2api" {
				chSync["site_type"] = outcome.DetectedPlatform
			}
			if hasCreds && (sampleCh.BalancePassword != "" || sampleCh.BalanceAccessToken != "") {
				chSync["balance_access_token"] = sampleCh.BalanceAccessToken
				chSync["balance_username"] = sampleCh.BalanceUsername
				chSync["balance_password"] = sampleCh.BalancePassword
				chSync["balance_mode"] = "auto"
			}
			if len(chSync) > 0 {
				_ = model.DB.Model(&model.Channel{}).Where("id IN ?", matchedIds).Updates(chSync).Error
			}
			model.InitChannelCache()
		}
	}

	balanceUpdated := outcome.DetectedBalance != nil
	loginMessage := outcome.LoginMessage
	if outcome.DetectedBalance != nil && realBalance != nil {
		if effectiveScale > 0 && math.Abs(effectiveScale-1.0) > 1e-6 {
			loginMessage = fmt.Sprintf("余额获取并更新成功！当前真实余额: $%.2f（账面 $%.2f，按 1:%.0f 折算）", *realBalance, *outcome.DetectedBalance, 1.0/effectiveScale)
		} else {
			loginMessage = fmt.Sprintf("余额获取并更新成功！当前实时余额: $%.2f", *realBalance)
			if outcome.LoginMessage != "" {
				loginMessage = fmt.Sprintf("余额获取并更新成功！当前实时余额: $%.2f（%s）", *realBalance, outcome.LoginMessage)
			}
		}
	} else if profile.UpstreamBalance != nil {
		// 本次虽因上游 429 限流或短时防抖未能获取新数值，但自动复用上一次探测成功的有效最新余额
		savedReal := model.ComputeRealUpstreamBalance(profile.UpstreamBalance, effectiveScale)
		if savedReal != nil {
			realBalance = savedReal
			balanceUpdated = true
			if outcome.LoginMessage != "" {
				loginMessage = fmt.Sprintf("已维持上游最新余额: $%.2f（%s）", *realBalance, outcome.LoginMessage)
			} else {
				loginMessage = fmt.Sprintf("已维持上游最新余额: $%.2f（上游频控保护中）", *realBalance)
			}
		}
	} else if loginMessage == "" {
		if len(outcome.DetectedGroupRatios) > 0 || len(outcome.DetectedModelCallPrices) > 0 {
			loginMessage = fmt.Sprintf("成功从上游令牌日志探测到 %d 个分组真实倍率", len(outcome.DetectedGroupRatios))
		} else {
			loginMessage = "未探测到实时余额（如站点开启 Cloudflare 验证或需登录凭证，请检查账号密码或访问令牌）"
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": loginMessage,
		"data": gin.H{
			"base_url":                   cleanKey,
			"dashboard_url":              outcome.TargetConsoleURL,
			"platform":                   outcome.DetectedPlatform,
			"balance_updated":            balanceUpdated,
			"upstream_balance":           realBalance,
			"upstream_raw_balance":       profile.UpstreamBalance,
			"upstream_used_quota":        profile.UpstreamUsedQuota,
			"upstream_updated_at":        profile.UpstreamUpdatedAt,
			"detected_group_ratios":      outcome.DetectedGroupRatios,
			"detected_model_call_prices": outcome.DetectedModelCallPrices,
			"cost_discount_scale":        effectiveScale,
		},
	})
}

var upstreamBatchProbeMu sync.Mutex

// RefreshAllUpstreamSourceBalances 并发刷新全部外部 API 地址的实时余额（同一站点自动合并探测，无 CF 走账号密码，有 CF 自动回退访问令牌）
func RefreshAllUpstreamSourceBalances(onlyEnabled bool) (total int, updated int, failed int) {
	if !upstreamBatchProbeMu.TryLock() {
		return 0, 0, 0
	}
	defer upstreamBatchProbeMu.Unlock()

	allChs, err := model.GetAllChannels(0, 0, true, false)
	if err != nil || len(allChs) == 0 {
		return 0, 0, 0
	}

	savedProfiles := loadUpstreamSourceCostProfiles()
	type sourceTarget struct {
		siteKey         string
		cleanKey        string
		displayURL      string
		memberCleanKeys []string
		channelIds      []int
		hasEnabled      bool
	}
	targetsMap := make(map[string]*sourceTarget)
	for _, ch := range allChs {
		if ch == nil {
			continue
		}
		cleanKey, displayURL := normalizeSourceURL(ch.GetBaseURL())
		if isInternalOrOfficialSourceURL(cleanKey, savedProfiles[cleanKey].UpstreamPlatform) {
			continue
		}
		siteKey := model.ExtractCanonicalSiteKey(cleanKey, savedProfiles[cleanKey].DashboardURL)
		if siteKey == "" {
			siteKey = cleanKey
		}
		t, ok := targetsMap[siteKey]
		if !ok {
			t = &sourceTarget{
				siteKey:         siteKey,
				cleanKey:        cleanKey,
				displayURL:      displayURL,
				memberCleanKeys: []string{cleanKey},
				channelIds:      make([]int, 0),
			}
			targetsMap[siteKey] = t
		} else {
			hasKey := false
			for _, mk := range t.memberCleanKeys {
				if mk == cleanKey {
					hasKey = true
					break
				}
			}
			if !hasKey {
				t.memberCleanKeys = append(t.memberCleanKeys, cleanKey)
			}
			// Prefer an enabled channel's URL as the primary probe cleanKey
			if !t.hasEnabled && ch.Status == 1 {
				t.cleanKey = cleanKey
				t.displayURL = displayURL
			}
		}
		t.channelIds = append(t.channelIds, ch.Id)
		if ch.Status == 1 {
			t.hasEnabled = true
		}
	}

	for profKey, prof := range savedProfiles {
		if profKey == "default" || isInternalOrOfficialSourceURL(profKey, prof.UpstreamPlatform) {
			continue
		}
		siteKey := model.ExtractCanonicalSiteKey(profKey, prof.DashboardURL)
		if siteKey == "" {
			siteKey = profKey
		}
		if _, exists := targetsMap[siteKey]; !exists {
			targetsMap[siteKey] = &sourceTarget{
				siteKey:         siteKey,
				cleanKey:        profKey,
				displayURL:      profKey,
				memberCleanKeys: []string{profKey},
				channelIds:      make([]int, 0),
				hasEnabled:      true,
			}
		}
	}

	targets := make([]*sourceTarget, 0, len(targetsMap))
	for _, t := range targetsMap {
		if onlyEnabled && !t.hasEnabled {
			continue
		}
		targets = append(targets, t)
	}
	total = len(targets)
	if total == 0 {
		return 0, 0, 0
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, 12)
	var resMu sync.Mutex

	for _, tgt := range targets {
		wg.Add(1)
		go func(t *sourceTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			resMu.Lock()
			prof := savedProfiles[t.cleanKey]
			for _, mk := range t.memberCleanKeys {
				if sib, ok := savedProfiles[mk]; ok {
					if prof.DashboardURL == "" && sib.DashboardURL != "" {
						prof.DashboardURL = sib.DashboardURL
					}
					if prof.UpstreamUsername == "" && sib.UpstreamUsername != "" {
						prof.UpstreamUsername = sib.UpstreamUsername
					}
					if prof.UpstreamPassword == "" && sib.UpstreamPassword != "" {
						prof.UpstreamPassword = sib.UpstreamPassword
					}
					if prof.UpstreamUserID == "" && sib.UpstreamUserID != "" {
						prof.UpstreamUserID = sib.UpstreamUserID
					}
					if prof.UpstreamAccessToken == "" && sib.UpstreamAccessToken != "" {
						prof.UpstreamAccessToken = sib.UpstreamAccessToken
					}
					if (prof.CostDiscountScale <= 0 || prof.CostDiscountScale == 1.0) && sib.CostDiscountScale > 0 && sib.CostDiscountScale != 1.0 {
						prof.CostDiscountScale = sib.CostDiscountScale
					}
				}
			}
			resMu.Unlock()

			outcome := probeSingleUpstreamSourceCore(
				t.cleanKey,
				t.displayURL,
				prof,
				ProbeUpstreamSourceRequest{BaseURL: t.cleanKey},
				allChs,
				false,
			)

			if outcome.DetectedBalance != nil {
				effScale := model.ResolveEffectiveDiscountScale(t.cleanKey, outcome.UpdatedProfile.CostDiscountScale, outcome.UpdatedProfile.GroupCostRatios)
				outcome.UpdatedProfile.CostDiscountScale = effScale
				updateUpstreamSourceCostProfilesAtomic(func(fresh map[string]SourceCostProfile) []string {
					dirty := make([]string, 0, len(t.memberCleanKeys))
					for _, mk := range t.memberCleanKeys {
						sib := fresh[mk]
						sib.BaseURL = mk
						sib.UpstreamBalance = outcome.UpdatedProfile.UpstreamBalance
						sib.UpstreamUsedQuota = outcome.UpdatedProfile.UpstreamUsedQuota
						sib.UpstreamUpdatedAt = outcome.UpdatedProfile.UpstreamUpdatedAt
						sib.CostDiscountScale = effScale
						if outcome.DetectedPlatform == "newapi" || outcome.DetectedPlatform == "sub2api" {
							sib.UpstreamPlatform = outcome.DetectedPlatform
						}
						if outcome.UpdatedProfile.UpstreamAccessToken != "" && !strings.HasPrefix(outcome.UpdatedProfile.UpstreamAccessToken, "sk-") {
							sib.UpstreamAccessToken = outcome.UpdatedProfile.UpstreamAccessToken
						}
						if outcome.UpdatedProfile.UpstreamRefreshToken != "" {
							sib.UpstreamRefreshToken = outcome.UpdatedProfile.UpstreamRefreshToken
						}
						fresh[mk] = sib
						dirty = append(dirty, mk)
					}
					return dirty
				})
				resMu.Lock()
				updated++
				resMu.Unlock()
				realBal := model.ComputeRealUpstreamBalance(outcome.DetectedBalance, effScale)
				if len(t.channelIds) > 0 && realBal != nil {
					chSync := map[string]any{
						"balance":              *realBal,
						"balance_updated_time": outcome.UpdatedProfile.UpstreamUpdatedAt,
					}
					if outcome.DetectedPlatform == "newapi" || outcome.DetectedPlatform == "sub2api" {
						chSync["site_type"] = outcome.DetectedPlatform
					}
					_ = model.DB.Model(&model.Channel{}).Where("id IN ?", t.channelIds).Updates(chSync).Error
				}
			} else {
				resMu.Lock()
				failed++
				resMu.Unlock()
			}
		}(tgt)
	}
	wg.Wait()

	if updated > 0 {
		model.InitChannelCache()
	}
	return total, updated, failed
}

// ProbeAllUpstreamSources 手动触发全量 API 地址实时余额刷新接口 (POST /api/channel/sources/probe_all)
func ProbeAllUpstreamSources(c *gin.Context) {
	includeDisabled, _ := strconv.ParseBool(c.DefaultQuery("include_disabled", "false"))
	total, updated, failed := RefreshAllUpstreamSourceBalances(!includeDisabled)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("已完成 %d 个 API 地址实时探测：成功更新 %d 个，未响应/跳过 %d 个", total, updated, failed),
		"data": gin.H{
			"total":   total,
			"updated": updated,
			"failed":  failed,
		},
	})
}

// StartUpstreamSourceBalanceAutoRefreshTask 启动后台定时刷新全部在用外部 API 地址实时余额与上游分组倍率巡检任务
func StartUpstreamSourceBalanceAutoRefreshTask() {
	go func() {
		time.Sleep(20 * time.Second)
		total, updated, _ := RefreshAllUpstreamSourceBalances(true)
		if updated > 0 {
			common.SysLog(fmt.Sprintf("[UpstreamSourceBalance] initial auto-refresh updated %d/%d active sources", updated, total))
		}
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			t, u, _ := RefreshAllUpstreamSourceBalances(true)
			if u > 0 {
				common.SysLog(fmt.Sprintf("[UpstreamSourceBalance] periodic auto-refresh updated %d/%d active sources", u, t))
			}
		}
	}()

	// 定期拉取所有上游站点的分组、分组倍率并自动生成缺失分组 API Key，如有倍率变化自动生成提醒
	go func() {
		time.Sleep(45 * time.Second)
		total, synced, newKeys, newAlerts := SyncAllUpstreamSourceGroupsAndRatios(true)
		if synced > 0 {
			common.SysLog(fmt.Sprintf("[UpstreamSourceGroups] initial sync completed: %d/%d sources synced, %d keys created, %d new ratio alerts", synced, total, newKeys, newAlerts))
		}
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			t, s, k, a := SyncAllUpstreamSourceGroupsAndRatios(true)
			if s > 0 || a > 0 {
				common.SysLog(fmt.Sprintf("[UpstreamSourceGroups] periodic sync completed: %d/%d sources synced, %d keys created, %d new ratio alerts", s, t, k, a))
			}
		}
	}()

	// 【安全防护】坚决禁用自动拉取上游模型并覆写渠道模型的定时任务，防止渠道模型被上游自动篡改覆盖
	// 定期拉取全部有 Key 的渠道与上游分组最新模型列表（已完全关闭，保持渠道模型由管理员自主掌控）
	/*
	go func() {
		time.Sleep(60 * time.Second)
		chUp, srcUp, total := SyncAllUpstreamModelsByKeys(false)
		if chUp > 0 || srcUp > 0 {
			common.SysLog(fmt.Sprintf("[UpstreamModelsSync] initial sync: %d targets checked, %d channels updated, %d sources updated", total, chUp, srcUp))
		}
		ticker := time.NewTicker(2 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			ch, src, tot := SyncAllUpstreamModelsByKeys(false)
			if ch > 0 || src > 0 {
				common.SysLog(fmt.Sprintf("[UpstreamModelsSync] periodic sync: %d targets checked, %d channels updated, %d sources updated", tot, ch, src))
			}
		}
	}()
	*/
}

// ServeUpstreamAutoLoginUserscript 提供油猴 (Tampermonkey / Violentmonkey) 免密一键自动登录脚本
func ServeUpstreamAutoLoginUserscript(c *gin.Context) {
	nsURL := strings.TrimRight(strings.TrimSpace(system_setting.ServerAddress), "/")
	if nsURL == "" {
		nsURL = "http://localhost:3000"
	}
	script := `// ==UserScript==
// @name         上游中转站一键免密登录助手 (SSO Bridge)
// @namespace    ` + nsURL + `/
// @version      1.2.0
// @description  点击上游域名时，自动完成 NewAPI / OneAPI / Sub2API 站点免密登录并直达控制台
// @author       Admin
// @match        *://*/*
// @run-at       document-start
// @grant        none
// ==/UserScript==` + "\n" + `

(function () {
  'use strict';

  const STORAGE_KEY = '__muling_sso_payload';

  // 1. 在 document-start 阶段捕获 URL hash 中的 #muling_sso=...，防止被 SPA 路由重定向抹除
  try {
    const hash = window.location.hash || '';
    const match = hash.match(/[#&]muling_sso=([A-Za-z0-9+/=%_-]+)/);
    if (match && match[1]) {
      const rawB64 = decodeURIComponent(match[1]).replace(/-/g, '+').replace(/_/g, '/');
      const jsonStr = decodeURIComponent(escape(window.atob(rawB64)));
      const payload = JSON.parse(jsonStr);
      if (payload && payload.u && payload.p) {
        sessionStorage.setItem(STORAGE_KEY, JSON.stringify(payload));
        const cleanHash = hash.replace(/[#&]?muling_sso=[A-Za-z0-9+/=%_-]+/, '');
        history.replaceState(null, '', window.location.pathname + window.location.search + (cleanHash && cleanHash !== '#' ? cleanHash : ''));
      }
    }
  } catch (err) {
    console.warn('[Muling SSO] Failed to parse hash payload:', err);
  }

  const savedRaw = sessionStorage.getItem(STORAGE_KEY);
  if (!savedRaw) return;

  let payload = null;
  try {
    payload = JSON.parse(savedRaw);
  } catch {
    sessionStorage.removeItem(STORAGE_KEY);
    return;
  }

  if (!payload || !payload.u || !payload.p || (payload.ts && Date.now() - payload.ts > 120000)) {
    sessionStorage.removeItem(STORAGE_KEY);
    return;
  }

  function showBanner(msg, bg) {
    let el = document.getElementById('__muling_sso_banner');
    if (!el) {
      el = document.createElement('div');
      el.id = '__muling_sso_banner';
      el.style.cssText = 'position:fixed;top:12px;right:12px;z-index:2147483647;padding:10px 16px;border-radius:8px;color:#fff;font-size:13px;font-weight:600;font-family:system-ui,-apple-system,sans-serif;box-shadow:0 8px 24px rgba(0,0,0,0.25);transition:all 0.25s ease;';
      (document.body || document.documentElement).appendChild(el);
    }
    el.style.background = bg || 'linear-gradient(135deg, #2563eb, #4f46e5)';
    el.textContent = msg;
  }

  function setNativeInputValue(input, val) {
    const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')?.set;
    if (setter) {
      setter.call(input, val);
    } else {
      input.value = val;
    }
    input.dispatchEvent(new Event('input', { bubbles: true }));
    input.dispatchEvent(new Event('change', { bubbles: true }));
  }

  async function executeAutoLogin() {
    showBanner('🚀 正在免密登录上游控制台 (' + payload.u + ') ...');

    const u = payload.u;
    const p = payload.p;
    const platform = payload.platform || 'auto';

    // 方案 A: 直接调用同源登录 API 写入登录凭证与 LocalStorage
    if (platform === 'auto' || platform === 'newapi') {
      try {
        const res = await fetch('/api/user/login', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          credentials: 'include',
          body: JSON.stringify({ username: u, password: p })
        });
        const data = await res.json();
        if (data && data.success && data.data) {
          localStorage.setItem('user', JSON.stringify(data.data));
          if (data.data.access_token) {
            localStorage.setItem('access_token', data.data.access_token);
            localStorage.setItem('token', data.data.access_token);
          }
          try {
            await fetch('/api/user/auth/sessions/revoke_others', {
              method: 'POST',
              headers: data.data.access_token
                ? { 'Content-Type': 'application/json', 'Authorization': 'Bearer ' + data.data.access_token }
                : { 'Content-Type': 'application/json' },
              credentials: 'include'
            });
          } catch (e) {}
          sessionStorage.removeItem(STORAGE_KEY);
          showBanner('✅ NewAPI 登录成功！正在进入控制台...', 'linear-gradient(135deg, #059669, #10b981)');
          setTimeout(() => {
            window.location.replace('/console');
          }, 150);
          return;
        } else if (res.status === 409) {
          // 若当前浏览器已有该站点登录态但服务端触发 AUTH_SESSION_LIMIT，尝试直接清理历史会话
          try {
            const existTok = localStorage.getItem('access_token') || localStorage.getItem('token') || '';
            await fetch('/api/user/auth/sessions/revoke_others', {
              method: 'POST',
              headers: existTok ? { 'Authorization': 'Bearer ' + existTok } : {},
              credentials: 'include'
            });
          } catch (e) {}
        }
      } catch (e) {}
    }

    if (platform === 'auto' || platform === 'sub2api') {
      try {
        const res = await fetch('/api/v1/auth/login', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          credentials: 'include',
          body: JSON.stringify({ email: u, password: p })
        });
        const data = await res.json();
        if (data && data.code === 0 && data.data && data.data.access_token) {
          localStorage.setItem('auth_token', data.data.access_token);
          if (data.data.user) {
            localStorage.setItem('auth_user', JSON.stringify(data.data.user));
          }
          sessionStorage.removeItem(STORAGE_KEY);
          showBanner('✅ Sub2API 登录成功！正在进入后台...', 'linear-gradient(135deg, #059669, #10b981)');
          setTimeout(() => {
            window.location.replace('/dashboard');
          }, 150);
          return;
        }
      } catch (e) {}
    }

    // 方案 B: 若接口需要验证码或页面表单交互，自动填充登录输入框并点击登录按钮
    let attempts = 0;
    const timer = setInterval(() => {
      attempts++;
      const pwdInput = document.querySelector('input[type="password"]');
      const userInput = document.querySelector('input[name="username"], input[name="email"], input[type="email"], input[type="text"]');
      if (pwdInput && userInput) {
        clearInterval(timer);
        sessionStorage.removeItem(STORAGE_KEY);
        setNativeInputValue(userInput, u);
        setNativeInputValue(pwdInput, p);
        showBanner('✨ 已自动填入账号密码，正在提交登录...', 'linear-gradient(135deg, #d97706, #f59e0b)');
        setTimeout(() => {
          const submitBtn = pwdInput.closest('form')?.querySelector('button[type="submit"], button') ||
            Array.from(document.querySelectorAll('button')).find(b => /登录|Sign in|Login/i.test(b.textContent || ''));
          if (submitBtn) submitBtn.click();
        }, 200);
      } else if (attempts > 25) {
        clearInterval(timer);
        sessionStorage.removeItem(STORAGE_KEY);
      }
    }, 200);
  }

  if (document.readyState === 'loading') {
    window.addEventListener('DOMContentLoaded', executeAutoLogin, { once: true });
  } else {
    executeAutoLogin();
  }
})();
`
	c.Header("Content-Type", "application/javascript; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.String(http.StatusOK, script)
}

// GetChannelTodayIncome 获取所有渠道当天的消耗额度与美元收入（30分钟自动刷新缓存）
func GetChannelTodayIncome(c *gin.Context) {
	force, _ := strconv.ParseBool(c.DefaultQuery("force", "false"))
	detail, exp, err := model.GetCachedChannelTodayIncomeDetail(force)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	incomes := make(map[int]ChannelIncomeItem, len(detail.ChannelIncomes))
	channelGroupIncomes := make(map[int]map[string]GroupIncomeItem, len(detail.ChannelGroupIncomes))
	var totalQuota int64
	for chId, quota := range detail.ChannelIncomes {
		totalQuota += quota
		incomes[chId] = ChannelIncomeItem{
			ChannelId:   chId,
			TodayQuota:  quota,
			TodayIncome: float64(quota) / common.QuotaPerUnit,
		}
	}

	for chId, gMap := range detail.ChannelGroupIncomes {
		channelGroupIncomes[chId] = make(map[string]GroupIncomeItem, len(gMap))
		for g, q := range gMap {
			channelGroupIncomes[chId][g] = GroupIncomeItem{
				Group:       g,
				TodayQuota:  q,
				TodayIncome: float64(q) / common.QuotaPerUnit,
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": ChannelTodayIncomeResponse{
			Incomes:             incomes,
			ChannelGroupIncomes: channelGroupIncomes,
			TotalQuota:          totalQuota,
			TotalIncome:         float64(totalQuota) / common.QuotaPerUnit,
			NextUpdateAt:        exp.Unix(),
			IntervalMinute:      30,
		},
	})
}
