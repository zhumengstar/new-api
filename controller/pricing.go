package controller

import (
	"maps"
	"sort"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

var (
	todayActiveGroupsMu        sync.RWMutex
	todayActiveGroupsCache     map[string]bool
	todayActiveGroupsFetchedAt time.Time
)

func getTodayActiveGroupsCached() map[string]bool {
	todayActiveGroupsMu.RLock()
	if time.Since(todayActiveGroupsFetchedAt) < 60*time.Second && todayActiveGroupsCache != nil {
		res := todayActiveGroupsCache
		todayActiveGroupsMu.RUnlock()
		return res
	}
	todayActiveGroupsMu.RUnlock()

	loc := time.FixedZone("CST", 8*3600)
	now := time.Now().In(loc)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).Unix()
	var groups []string
	err := model.LOG_DB.Model(&model.Log{}).
		Where("created_at >= ? AND type = ? AND \"group\" <> ''", dayStart, model.LogTypeConsume).
		Distinct("\"group\"").
		Pluck("\"group\"", &groups).Error
	result := make(map[string]bool, len(groups))
	if err == nil {
		for _, g := range groups {
			if g != "" {
				result[g] = true
			}
		}
	}

	todayActiveGroupsMu.Lock()
	if err == nil || todayActiveGroupsCache == nil {
		todayActiveGroupsCache = result
		todayActiveGroupsFetchedAt = time.Now()
	}
	cached := todayActiveGroupsCache
	todayActiveGroupsMu.Unlock()
	return cached
}

func filterPricingByUsableGroups(pricing []model.Pricing, usableGroup map[string]string) []model.Pricing {
	if len(pricing) == 0 {
		return pricing
	}
	if len(usableGroup) == 0 {
		return []model.Pricing{}
	}

	filtered := make([]model.Pricing, 0, len(pricing))
	for _, item := range pricing {
		hasAll := false
		matchedGroups := make([]string, 0, len(item.EnableGroup))
		for _, group := range item.EnableGroup {
			if group == "all" {
				hasAll = true
				matchedGroups = append(matchedGroups, group)
				continue
			}
			if _, ok := usableGroup[group]; ok {
				matchedGroups = append(matchedGroups, group)
			}
		}
		if len(matchedGroups) == 0 && !hasAll {
			continue
		}
		itemCopy := item
		itemCopy.EnableGroup = matchedGroups
		filtered = append(filtered, itemCopy)
	}
	return filtered
}

func applyUserModelPriceRules(pricing []model.Pricing, userSetting dto.UserSetting, userGroup ...string) []model.Pricing {
	if len(pricing) == 0 || (len(userSetting.UserModelPriceRules) == 0 && len(userSetting.UserModelPrices) == 0) {
		return pricing
	}

	result := append([]model.Pricing(nil), pricing...)
	indexByModel := make(map[string]int, len(result))
	for i := range result {
		indexByModel[result[i].ModelName] = i
	}
	applyPrice := func(modelName, group string, price float64) {
		index, ok := indexByModel[modelName]
		if !ok || price < 0 {
			return
		}
		item := &result[index]
		if group != "" && !common.StringsContains(item.EnableGroup, group) && !common.StringsContains(item.EnableGroup, "all") {
			return
		}
		if item.UserGroupPrices == nil {
			item.UserGroupPrices = make(map[string]float64)
		}
		item.UserGroupPrices[group] = price
		item.QuotaType = 1
		item.ModelRatio = 1
		item.CompletionRatio = 1
		item.ModelPrice = price
	}

	for _, rule := range userSetting.UserModelPriceRules {
		for _, modelName := range rule.Models {
			applyPrice(modelName, rule.Group, rule.Price)
		}
	}
	for modelName, price := range userSetting.UserModelPrices {
		if _, hasRules := indexByModel[modelName]; !hasRules {
			continue
		}
		for _, group := range result[indexByModel[modelName]].EnableGroup {
			applyPrice(modelName, group, price)
		}
	}

	targetGroup := ""
	if len(userGroup) > 0 {
		targetGroup = userGroup[0]
	}
	if targetGroup != "" {
		for i := range result {
			item := &result[i]
			if len(item.UserGroupPrices) > 0 {
				if p, ok := item.UserGroupPrices[targetGroup]; ok {
					item.ModelPrice = p
				}
			}
		}
	}
	return result
}

func GetPricing(c *gin.Context) {
	pricing := model.GetPricing()
	userId, exists := c.Get("id")
	usableGroup := map[string]string{}
	groupRatio := map[string]float64{}
	maps.Copy(groupRatio, ratio_setting.GetGroupRatioCopy())
	var group string
	userSetting := dto.UserSetting{}
	if exists {
		user, err := model.GetUserCache(userId.(int))
		if err == nil {
			group = user.Group
			userSetting = user.GetSetting()
			for g := range groupRatio {
				groupRatio[g] = service.GetUserGroupRatioWithSetting(userSetting, group, g)
			}
		}
	}

	todayActiveMap := getTodayActiveGroupsCached()
	todayActiveList := make([]string, 0, len(todayActiveMap))
	for g := range todayActiveMap {
		todayActiveList = append(todayActiveList, g)
	}
	sort.Strings(todayActiveList)

	isAdmin := c.GetInt("role") >= common.RoleAdminUser
	if !isAdmin {
		usableGroup = service.GetUserUsableGroupsWithSetting(userSetting, group)
		// 非管理员（含未登录用户）只允许选择「被配置的分组 ∩ 当天使用过的分组」
		if len(todayActiveMap) > 0 {
			activeUsable := make(map[string]string, len(usableGroup))
			for g, desc := range usableGroup {
				if todayActiveMap[g] {
					activeUsable[g] = desc
				}
			}
			// 若交集非空则严格收敛；刚过零点暂无交集时保留原 usableGroup 避免广场白屏
			if len(activeUsable) > 0 {
				usableGroup = activeUsable
			}
		}
		pricing = filterPricingByUsableGroups(pricing, usableGroup)
		// 若用户在某分组配置了「按次模型单独定价」，则该分组只允许展示已设置价格的模型
		pricedByGroup := buildUserPerCallPricedModelsByGroup(userSetting)
		if len(pricedByGroup) > 0 {
			restricted := make([]model.Pricing, 0, len(pricing))
			for _, item := range pricing {
				keptGroups := make([]string, 0, len(item.EnableGroup))
				for _, g := range item.EnableGroup {
					if pricedSet, hasPerCallRules := pricedByGroup[g]; hasPerCallRules {
						if isModelInPricedSet(pricedSet, item.ModelName) {
							keptGroups = append(keptGroups, g)
						}
					} else {
						keptGroups = append(keptGroups, g)
					}
				}
				if len(keptGroups) == 0 {
					continue
				}
				itemCopy := item
				itemCopy.EnableGroup = keptGroups
				restricted = append(restricted, itemCopy)
			}
			pricing = restricted
		}
		// check groupRatio contains usableGroup
		for group := range ratio_setting.GetGroupRatioCopy() {
			if _, ok := usableGroup[group]; !ok {
				delete(groupRatio, group)
			}
		}
	} else {
		for group := range ratio_setting.GetGroupRatioCopy() {
			usableGroup[group] = setting.GetUsableGroupDescription(group)
		}
	}
	pricing = applyUserModelPriceRules(pricing, userSetting, group)
	// 非管理员不展示任何未配置计费规则的模型（无倍率、无单次价且无用户专属定价）
	if !isAdmin && !operation_setting.SelfUseModeEnabled {
		billed := make([]model.Pricing, 0, len(pricing))
		for _, item := range pricing {
			if item.ModelRatio > 0 || item.ModelPrice > 0 || len(item.UserGroupPrices) > 0 {
				billed = append(billed, item)
			}
		}
		pricing = billed
	}

	c.JSON(200, gin.H{
		"success":             true,
		"data":                pricing,
		"vendors":             model.GetVendors(),
		"group_ratio":         groupRatio,
		"usable_group":        usableGroup,
		"supported_endpoint":  model.GetSupportedEndpointMap(),
		"auto_groups":         service.GetUserAutoGroup(group),
		"today_active_groups": todayActiveList,
		"pricing_version":     "a42d372ccf0b5dd13ecf71203521f9d2",
	})
}

func ResetModelRatio(c *gin.Context) {
	defaultStr := ratio_setting.DefaultModelRatio2JSONString()
	err := model.UpdateOption("ModelRatio", defaultStr)
	if err != nil {
		c.JSON(200, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	err = ratio_setting.UpdateModelRatioByJSONString(defaultStr)
	if err != nil {
		c.JSON(200, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(200, gin.H{
		"success": true,
		"message": "重置模型倍率成功",
	})
}
