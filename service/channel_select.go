package service

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

func GetChannelConstraints(c *gin.Context) *dto.ChannelConstraints {
	if c == nil {
		return &dto.ChannelConstraints{}
	}
	if existing, ok := common.GetContextKeyType[*dto.ChannelConstraints](c, constant.ContextKeyChannelConstraints); ok && existing != nil {
		return existing
	}
	constraints := &dto.ChannelConstraints{}
	common.SetContextKey(c, constant.ContextKeyChannelConstraints, constraints)
	return constraints
}

func AppendTaskPluginIdentityFilter(c *gin.Context, pluginKey string) {
	if c == nil {
		return
	}
	channelTypes, pluginKeys := pinnedTaskPluginIdentities(c, pluginKey)
	GetChannelConstraints(c).AddFilter(dto.ChannelFilter{
		Kind:                   dto.FilterTaskPluginIdentity,
		TaskPluginKey:          pluginKey,
		TaskPluginChannelTypes: channelTypes,
		TaskPluginKeys:         pluginKeys,
	})
}

type RetryParam struct {
	Ctx                    *gin.Context
	TokenGroup             string
	ModelName              string
	RequestPath            string
	Retry                  *int
	TriedChannelIds        map[int]bool
	TriedChannelCounts     map[int]int
	HardExcludedChannelIds map[int]bool
	LastTriedChannelId     int
	AllowMultiPass         bool
	RequirePaidCost        bool // 敏感词请求只允许带成本的渠道，排除所有不带成本的自有号池
}

func (p *RetryParam) GetRetry() int {
	if p.Retry == nil {
		return 0
	}
	return *p.Retry
}

func (p *RetryParam) IncreaseRetry() {
	if p.Retry == nil {
		p.Retry = new(int)
	}
	*p.Retry++
}

func (p *RetryParam) MarkChannelTried(channelId int) {
	if p.TriedChannelIds == nil {
		p.TriedChannelIds = make(map[int]bool)
	}
	p.TriedChannelIds[channelId] = true
	if p.TriedChannelCounts == nil {
		p.TriedChannelCounts = make(map[int]int)
	}
	p.TriedChannelCounts[channelId]++
	p.LastTriedChannelId = channelId
}

func (p *RetryParam) MarkChannelHardExcluded(channelId int) {
	if channelId <= 0 {
		return
	}
	if p.HardExcludedChannelIds == nil {
		p.HardExcludedChannelIds = make(map[int]bool)
	}
	p.HardExcludedChannelIds[channelId] = true
}

func isModelMatchedBlockList(reqModel string, models []string) bool {
	if len(models) == 0 {
		return false
	}
	reqModel = strings.TrimSpace(reqModel)
	reqLower := strings.ToLower(reqModel)
	reqNorm := strings.TrimSuffix(reqLower, "-c")
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if m == "*" {
			return true
		}
		mLower := strings.ToLower(m)
		if mLower == reqLower || strings.TrimSuffix(mLower, "-c") == reqNorm {
			return true
		}
	}
	return false
}

func getRandomSatisfiedChannelWithWrap(group string, param *RetryParam, priorityRetry int, filters []dto.ChannelFilter, allowFullWrap bool) (*model.Channel, error) {
	if len(param.TriedChannelIds) > 0 || len(param.TriedChannelCounts) > 0 {
		priorityRetry = 0
	}
	var hardExcluded map[int]bool
	if len(param.HardExcludedChannelIds) > 0 {
		hardExcluded = make(map[int]bool, len(param.HardExcludedChannelIds))
		for id, v := range param.HardExcludedChannelIds {
			if v {
				hardExcluded[id] = true
			}
		}
	}
	var userId int
	if param.Ctx != nil {
		userId = param.Ctx.GetInt("id")
		if userSetting, ok := common.GetContextKeyType[kitdto.UserSetting](param.Ctx, constant.ContextKeyUserSetting); ok {
			if allowedIds, exists := userSetting.UserGroupChannels[group]; exists && len(allowedIds) > 0 {
				allowedSet := make(map[int]struct{}, len(allowedIds))
				for _, id := range allowedIds {
					allowedSet[id] = struct{}{}
				}
				// 复制或者合并排除列表：不在 allowedSet 里的全部排除
				mergedExcluded := make(map[int]bool)
				for id, v := range hardExcluded {
					if v {
						mergedExcluded[id] = true
					}
				}
				// 获取该分组下的所有候选渠道
				candidates := model.GetGroupChannelIds(group)
				for _, cid := range candidates {
					if _, allowed := allowedSet[cid]; !allowed {
						mergedExcluded[cid] = true
					}
				}
				hardExcluded = mergedExcluded
			}

			// 检查用户针对特定渠道特定模型的专属禁用规则
			if len(userSetting.UserChannelModelRules) > 0 {
				reqModel := param.ModelName
				for _, rule := range userSetting.UserChannelModelRules {
					if rule.ChannelId <= 0 || len(rule.Models) == 0 {
						continue
					}
					if rule.Group != "" && rule.Group != "*" && rule.Group != group {
						continue
					}
					if isModelMatchedBlockList(reqModel, rule.Models) {
						if hardExcluded == nil {
							hardExcluded = make(map[int]bool)
						}
						hardExcluded[rule.ChannelId] = true
						param.MarkChannelHardExcluded(rule.ChannelId)
					}
				}
			}
		}

		// 检查渠道侧针对指定用户的模型禁用规则
		if userId > 0 {
			candidates := model.GetGroupChannelIds(group)
			for _, cid := range candidates {
				if hardExcluded != nil && hardExcluded[cid] {
					continue
				}
				ch, err := model.CacheGetChannel(cid)
				if err == nil && ch != nil {
					other := ch.GetOtherSettings()
					if len(other.UserDisabledModels) > 0 {
						for _, rule := range other.UserDisabledModels {
							if rule.UserId == userId {
								if rule.Group != "" && rule.Group != "*" && rule.Group != group {
									continue
								}
								if isModelMatchedBlockList(param.ModelName, rule.Models) {
									if hardExcluded == nil {
										hardExcluded = make(map[int]bool)
									}
									hardExcluded[cid] = true
									param.MarkChannelHardExcluded(cid)
									break
								}
							}
						}
					}
				}
			}
		}

		if userId > 0 && model.IsUserRestrictedInGroup(group, userId) {
			allowedSet := model.GetUserAllowedChannelsInGroup(group, userId)
			candidates := model.GetGroupChannelIds(group)
			mergedExcluded := make(map[int]bool, len(hardExcluded)+len(candidates))
			for id, v := range hardExcluded {
				if v {
					mergedExcluded[id] = true
				}
			}
			for _, cid := range candidates {
				if !allowedSet[cid] {
					mergedExcluded[cid] = true
				}
			}
			hardExcluded = mergedExcluded
		}
	}

	if param.RequirePaidCost {
		candidates := model.GetGroupChannelIds(group)
		mergedExcluded := make(map[int]bool, len(hardExcluded)+len(candidates))
		for id, v := range hardExcluded {
			if v {
				mergedExcluded[id] = true
			}
		}
		for _, cid := range candidates {
			ch, err := model.CacheGetChannel(cid)
			if err == nil && ch != nil {
				if !IsChannelWithCost(ch, group, param.ModelName) {
					mergedExcluded[cid] = true
				}
			}
		}
		hardExcluded = mergedExcluded
	}

	var triedCounts map[int]int
	if len(param.TriedChannelCounts) > 0 || len(param.TriedChannelIds) > 0 {
		triedCounts = make(map[int]int, len(param.TriedChannelCounts)+len(param.TriedChannelIds))
		for id, cnt := range param.TriedChannelCounts {
			if cnt > 0 {
				triedCounts[id] = cnt
			}
		}
		for id, v := range param.TriedChannelIds {
			if v && triedCounts[id] == 0 {
				triedCounts[id] = 1
			}
		}
	}

	excludedChannels := model.BuildEffectiveRetryExcludedChannelIds(
		group,
		param.ModelName,
		userId,
		filters,
		hardExcluded,
		triedCounts,
		param.LastTriedChannelId,
		param.AllowMultiPass,
		allowFullWrap,
	)
	return model.GetRandomSatisfiedChannelForUserExcluding(group, param.ModelName, userId, priorityRetry, filters, excludedChannels)
}

func getRandomSatisfiedChannel(group string, param *RetryParam, priorityRetry int, filters []dto.ChannelFilter) (*model.Channel, error) {
	allowFullWrap := param.TokenGroup != "auto"
	return getRandomSatisfiedChannelWithWrap(group, param, priorityRetry, filters, allowFullWrap)
}

// CacheGetRandomSatisfiedChannel tries to get a random channel that satisfies the requirements.
// 尝试获取一个满足要求的随机渠道。
//
// Retry is always the request-wide attempt index and is never reset when an
// auto group changes. The current group is retried until its candidates are
// exhausted; ContextKeyAutoGroupRetryIndex tracks only its priority state.
func CacheGetRandomSatisfiedChannel(param *RetryParam) (*model.Channel, string, error) {
	var channel *model.Channel
	var err error
	selectGroup := param.TokenGroup
	userGroup := common.GetContextKeyString(param.Ctx, constant.ContextKeyUserGroup)
	filters := GetChannelConstraints(param.Ctx).Filters

	if param.TokenGroup == "auto" {
		autoGroups := GetRequestAutoGroups(param.Ctx, userGroup)
		if len(autoGroups) == 0 {
			return nil, selectGroup, errors.New("auto groups is not enabled")
		}

		// startGroupIndex: the group index to start searching from
		// startGroupIndex: 开始搜索的分组索引
		startGroupIndex := 0
		crossGroupRetry := common.GetContextKeyBool(param.Ctx, constant.ContextKeyTokenCrossGroupRetry)

		if lastGroupIndex, exists := common.GetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex); exists {
			if idx, ok := lastGroupIndex.(int); ok {
				startGroupIndex = idx
			}
		}

		for i := startGroupIndex; i < len(autoGroups); i++ {
			autoGroup := autoGroups[i]
			priorityRetry := param.GetRetry()
			if retryIndex, exists := common.GetContextKey(param.Ctx, constant.ContextKeyAutoGroupRetryIndex); exists {
				if index, ok := retryIndex.(int); ok && index >= 0 {
					priorityRetry = index
				}
			}
			if i > startGroupIndex {
				priorityRetry = 0
			}
			logger.LogDebug(param.Ctx, "Auto selecting group: %s, priorityRetry: %d", autoGroup, priorityRetry)

			channel, _ = getRandomSatisfiedChannel(autoGroup, param, priorityRetry, filters)
			if channel == nil {
				// Current group has no available channel for this model, try next group
				// 当前分组没有该模型的可用渠道，尝试下一个分组
				logger.LogDebug(param.Ctx, "No available channel in group %s for model %s at priorityRetry %d, trying next group", autoGroup, param.ModelName, priorityRetry)
				if !crossGroupRetry {
					break
				}
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupRetryIndex, 0)
				continue
			}
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroup, autoGroup)
			selectGroup = autoGroup
			logger.LogDebug(param.Ctx, "Auto selected group: %s", autoGroup)

			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i)
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupRetryIndex, priorityRetry+1)
			break
		}

		if channel == nil && param.AllowMultiPass {
			endIdx := len(autoGroups)
			if !crossGroupRetry {
				endIdx = startGroupIndex + 1
				if endIdx > len(autoGroups) {
					endIdx = len(autoGroups)
				}
			}
			startIdx := 0
			if !crossGroupRetry {
				startIdx = startGroupIndex
			}
			for i := startIdx; i < endIdx; i++ {
				autoGroup := autoGroups[i]
				channel, _ = getRandomSatisfiedChannelWithWrap(autoGroup, param, 0, filters, true)
				if channel != nil {
					common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroup, autoGroup)
					common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i)
					selectGroup = autoGroup
					break
				}
			}
		}
	} else {
		priorityRetry := param.GetRetry()
		channel, err = getRandomSatisfiedChannel(param.TokenGroup, param, priorityRetry, filters)
		if err != nil {
			return nil, param.TokenGroup, err
		}
	}
	return channel, selectGroup, nil
}

func pinnedTaskPluginIdentities(c *gin.Context, expected string) ([]int, []string) {
	if c == nil || expected == "" {
		return nil, nil
	}
	if value, exists := c.Get(jsplugin.ContextKeyPinnedEndpoint); exists {
		pinned, ok := value.(jsplugin.PinnedEndpoint)
		if ok && pinned.Generation != nil && len(pinned.Candidates) > 1 {
			expectedFound := false
			channelTypes := make([]int, 0, len(pinned.Candidates))
			pluginKeys := make([]string, 0, len(pinned.Candidates))
			seen := make(map[int]struct{}, len(pinned.Candidates))
			for _, candidate := range pinned.Candidates {
				if candidate.Plugin == nil {
					continue
				}
				if candidate.Plugin.Meta.Key == expected {
					expectedFound = true
				}
				pluginKeys = append(pluginKeys, candidate.Plugin.Meta.Key)
				for _, channelType := range candidate.Plugin.Meta.ChannelTypes {
					if channelType == 0 || channelType == constant.ChannelTypeTaskPlugin {
						continue
					}
					if _, duplicate := seen[channelType]; duplicate {
						continue
					}
					if plugin, indexed := pinned.Generation.GetByChannelType(channelType); indexed && plugin == candidate.Plugin {
						seen[channelType] = struct{}{}
						channelTypes = append(channelTypes, channelType)
					}
				}
			}
			if expectedFound {
				return channelTypes, pluginKeys
			}
		}
	}
	value, exists := c.Get(jsplugin.ContextKeyPinnedPlugin)
	pinned, ok := value.(jsplugin.PinnedPlugin)
	if !exists || !ok || pinned.Generation == nil || pinned.Plugin == nil || pinned.Plugin.Meta.Key != expected {
		return nil, nil
	}
	channelTypes := make([]int, 0, len(pinned.Plugin.Meta.ChannelTypes))
	for _, channelType := range pinned.Plugin.Meta.ChannelTypes {
		if channelType == 0 || channelType == constant.ChannelTypeTaskPlugin {
			continue
		}
		channelTypes = append(channelTypes, channelType)
	}
	return channelTypes, []string{expected}
}
