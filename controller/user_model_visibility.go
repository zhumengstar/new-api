package controller

import (
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// buildUserPerCallPricedModelsByGroup 汇总用户在「按次模型单独定价」(UserModelPriceRules) 中
// 按分组明确设置了价格的模型集合（同时保留原始名与归一化路由名，lowercase 匹配）。
// 返回 map[groupName]map[lowerModelName]bool。
func buildUserPerCallPricedModelsByGroup(userSetting dto.UserSetting) map[string]map[string]bool {
	if len(userSetting.UserModelPriceRules) == 0 {
		return nil
	}
	result := make(map[string]map[string]bool)
	for _, rule := range userSetting.UserModelPriceRules {
		g := strings.TrimSpace(rule.Group)
		if g == "" || rule.Price < 0 {
			continue
		}
		if len(rule.Models) == 0 {
			continue
		}
		if result[g] == nil {
			result[g] = make(map[string]bool)
		}
		for _, raw := range rule.Models {
			m := strings.ToLower(strings.TrimSpace(raw))
			if m == "" {
				continue
			}
			result[g][m] = true
			if norm := strings.ToLower(strings.TrimSpace(ratio_setting.RoutingMatchModelName(raw))); norm != "" {
				result[g][norm] = true
			}
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func isModelInPricedSet(pricedSet map[string]bool, modelName string) bool {
	if len(pricedSet) == 0 {
		return false
	}
	m := strings.ToLower(strings.TrimSpace(modelName))
	if pricedSet[m] {
		return true
	}
	if norm := strings.ToLower(strings.TrimSpace(ratio_setting.RoutingMatchModelName(modelName))); norm != "" && pricedSet[norm] {
		return true
	}
	return false
}

// isUserGlobalPricedModel 判断模型是否在用户的全局按次定价表 (UserModelPrices) 中有明确配置。
func isUserGlobalPricedModel(userSetting dto.UserSetting, modelName string) bool {
	if len(userSetting.UserModelPrices) == 0 {
		return false
	}
	if p, ok := userSetting.UserModelPrices[modelName]; ok && p >= 0 {
		return true
	}
	if norm := ratio_setting.RoutingMatchModelName(modelName); norm != "" {
		if p, ok := userSetting.UserModelPrices[norm]; ok && p >= 0 {
			return true
		}
	}
	return false
}
