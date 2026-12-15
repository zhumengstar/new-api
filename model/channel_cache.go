package model

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

var group2model2channels map[string]map[string][]int // enabled channel
var channelsIDM map[int]*Channel                     // all channels include disabled
// group2userRestricted tracks whether a user has designated/restricted channels in group.
// group -> userId -> bool
var group2userRestricted map[string]map[int]bool
// group2userAllowedChannels tracks which channels a restricted user is allowed to access in group.
// group -> userId -> map[channelId]bool
var group2userAllowedChannels map[string]map[int]map[int]bool
// group2userModel2channels tracks dedicated model channels for restricted users in group (regardless of channel status).
// group -> userId -> model -> sorted []channelId
var group2userModel2channels map[string]map[int]map[string][]int
// groupRestrictedChannels tracks all channel IDs in group that have AllowedUserIds configured.
// group -> map[channelId]bool
var groupRestrictedChannels map[string]map[int]bool
// channel2advancedCustomConfig caches parsed Advanced Custom (type 58) configs so
// path-aware selection avoids re-parsing JSON per request. Refreshed on full sync.
var channel2advancedCustomConfig map[int]*kitdto.AdvancedCustomConfig
var channelSyncLock sync.RWMutex

func InitChannelCache() {
	if !common.MemoryCacheEnabled {
		InvalidatePricingCache()
		rebuildTaskAliasView()
		return
	}
	WarmupAdaptiveEstimatorsFromDB()
	newChannelId2channel := make(map[int]*Channel)
	newChannel2advancedCustomConfig := make(map[int]*kitdto.AdvancedCustomConfig)
	var channels []*Channel
	DB.Find(&channels)
	for _, channel := range channels {
		newChannelId2channel[channel.Id] = channel
		if channel.Type == constant.ChannelTypeAdvancedCustom {
			if config := channel.GetOtherSettings().AdvancedCustom; config != nil {
				newChannel2advancedCustomConfig[channel.Id] = config
			}
		}
	}
	var abilities []*Ability
	DB.Find(&abilities)
	groups := make(map[string]bool)
	for _, ability := range abilities {
		groups[ability.Group] = true
	}
	newGroup2model2channels := make(map[string]map[string][]int)
	newGroup2userRestricted := make(map[string]map[int]bool)
	newGroup2userAllowedChannels := make(map[string]map[int]map[int]bool)
	newGroup2userModel2channels := make(map[string]map[int]map[string][]int)
	newGroupRestrictedChannels := make(map[string]map[int]bool)
	newGroup2userAllowPublic := make(map[string]map[int]bool)
	for group := range groups {
		newGroup2model2channels[group] = make(map[string][]int)
		newGroup2userRestricted[group] = make(map[int]bool)
		newGroup2userAllowedChannels[group] = make(map[int]map[int]bool)
		newGroup2userModel2channels[group] = make(map[int]map[string][]int)
		newGroupRestrictedChannels[group] = make(map[int]bool)
		newGroup2userAllowPublic[group] = make(map[int]bool)
	}
	for _, channel := range channels {
		otherSettings := channel.GetOtherSettings()
		allowedUsers := otherSettings.AllowedUserIds
		allowBindUsersOtherChannels := otherSettings.AllowBindUsersOtherChannels
		allowOtherUsers := otherSettings.AllowOtherUsers
		groups := strings.SplitSeq(channel.Group, ",")
		for group := range groups {
			group = strings.TrimSpace(group)
			if group == "" {
				continue
			}
			// 1. 公共渠道池：未配置专属客户的启用渠道，或显式开启了 AllowOtherUsers（允许其他用户请求本渠道）的启用渠道进入公共池
			if channel.Status == common.ChannelStatusEnabled && (len(allowedUsers) == 0 || allowOtherUsers) {
				if newGroup2model2channels[group] == nil {
					newGroup2model2channels[group] = make(map[string][]int)
				}
				models := channel.GetRoutableModels()
				for _, model := range models {
					if _, ok := newGroup2model2channels[group][model]; !ok {
						newGroup2model2channels[group][model] = make([]int, 0)
					}
					newGroup2model2channels[group][model] = append(newGroup2model2channels[group][model], channel.Id)
				}
			}

			// 2. 指定受限用户池：配置了专属指定用户的渠道
			if len(allowedUsers) > 0 {
				if newGroup2userRestricted[group] == nil {
					newGroup2userRestricted[group] = make(map[int]bool)
					newGroup2userAllowedChannels[group] = make(map[int]map[int]bool)
					newGroup2userModel2channels[group] = make(map[int]map[string][]int)
					newGroupRestrictedChannels[group] = make(map[int]bool)
				}
				if newGroup2userAllowPublic[group] == nil {
					newGroup2userAllowPublic[group] = make(map[int]bool)
				}
				if !allowOtherUsers {
					newGroupRestrictedChannels[group][channel.Id] = true
				}
				models := channel.GetRoutableModels()
				for _, uid := range allowedUsers {
					if uid > 0 {
						newGroup2userRestricted[group][uid] = true
						if allowBindUsersOtherChannels {
							newGroup2userAllowPublic[group][uid] = true
						}
						if newGroup2userAllowedChannels[group][uid] == nil {
							newGroup2userAllowedChannels[group][uid] = make(map[int]bool)
							newGroup2userModel2channels[group][uid] = make(map[string][]int)
						}
						// 若开启了 allowBindUsersOtherChannels（允许绑定客户同时请求其他公共渠道并按优先级调度），则仅当本渠道启用时才加入候选；
						// 若关闭了 allowBindUsersOtherChannels（仅锁死本专属渠道），则无论是否禁用均加入候选
						if !allowBindUsersOtherChannels || channel.Status == common.ChannelStatusEnabled {
							newGroup2userAllowedChannels[group][uid][channel.Id] = true
							for _, model := range models {
								newGroup2userModel2channels[group][uid][model] = append(newGroup2userModel2channels[group][uid][model], channel.Id)
							}
						}
					}
				}
			}
		}
	}

	// 若专属客户开启了 allowOtherChannels，则将该分组下所有启用的公共渠道合并进其候选池，后续统一按优先级从高到低排序
	for group, userAllowPublicMap := range newGroup2userAllowPublic {
		publicModel2Channels := newGroup2model2channels[group]
		if len(publicModel2Channels) == 0 {
			continue
		}
		for uid, allowPublic := range userAllowPublicMap {
			if !allowPublic {
				continue
			}
			if newGroup2userAllowedChannels[group][uid] == nil {
				newGroup2userAllowedChannels[group][uid] = make(map[int]bool)
			}
			if newGroup2userModel2channels[group][uid] == nil {
				newGroup2userModel2channels[group][uid] = make(map[string][]int)
			}
			for model, pubChIDs := range publicModel2Channels {
				existing := make(map[int]bool, len(newGroup2userModel2channels[group][uid][model]))
				for _, cid := range newGroup2userModel2channels[group][uid][model] {
					existing[cid] = true
				}
				for _, pubCid := range pubChIDs {
					newGroup2userAllowedChannels[group][uid][pubCid] = true
					if !existing[pubCid] {
						newGroup2userModel2channels[group][uid][model] = append(newGroup2userModel2channels[group][uid][model], pubCid)
						existing[pubCid] = true
					}
				}
			}
		}
	}

	// sort public channels by routing priority
	for group, model2channels := range newGroup2model2channels {
		for model, channels := range model2channels {
			sort.Slice(channels, func(i, j int) bool {
				return newChannelId2channel[channels[i]].GetRoutingPriority() > newChannelId2channel[channels[j]].GetRoutingPriority()
			})
			newGroup2model2channels[group][model] = channels
		}
	}

	// sort restricted user channels by routing priority
	for group, user2model2channels := range newGroup2userModel2channels {
		for uid, model2channels := range user2model2channels {
			for model, channels := range model2channels {
				sort.Slice(channels, func(i, j int) bool {
					return newChannelId2channel[channels[i]].GetRoutingPriority() > newChannelId2channel[channels[j]].GetRoutingPriority()
				})
				newGroup2userModel2channels[group][uid][model] = channels
			}
		}
	}

	channelSyncLock.Lock()
	group2model2channels = newGroup2model2channels
	group2userRestricted = newGroup2userRestricted
	group2userAllowedChannels = newGroup2userAllowedChannels
	group2userModel2channels = newGroup2userModel2channels
	groupRestrictedChannels = newGroupRestrictedChannels
	//channelsIDM = newChannelId2channel
	for i, channel := range newChannelId2channel {
		if channel.ChannelInfo.IsMultiKey {
			channel.Keys = channel.GetKeys()
			if channel.ChannelInfo.MultiKeyMode == constant.MultiKeyModePolling {
				if oldChannel, ok := channelsIDM[i]; ok {
					// 存在旧的渠道，如果是多key且轮询，保留轮询索引信息
					if oldChannel.ChannelInfo.IsMultiKey && oldChannel.ChannelInfo.MultiKeyMode == constant.MultiKeyModePolling {
						channel.ChannelInfo.MultiKeyPollingIndex = oldChannel.ChannelInfo.MultiKeyPollingIndex
					}
				}
			}
		}
	}
	channelsIDM = newChannelId2channel
	channel2advancedCustomConfig = newChannel2advancedCustomConfig
	channelSyncLock.Unlock()
	// Lock ordering: InvalidatePricingCache acquires updatePricingLock, and
	// GetPricing (holding updatePricingLock) nests channelSyncLock.RLock via
	// loadPricingAdvancedCustomConfigs. channelSyncLock MUST be released before
	// invalidating the pricing cache, otherwise the reversed order deadlocks.
	InvalidatePricingCache()
	rebuildTaskAliasView()
	common.SysLog("channels synced from database")
}

func SyncChannelCache(frequency int) {
	for {
		time.Sleep(time.Duration(frequency) * time.Second)
		common.SysLog("syncing channels from database")
		InitChannelCache()
	}
}

// IsUserRestrictedInGroup returns true if userId is configured on any channels in group.
func IsUserRestrictedInGroup(group string, userId int) bool {
	if userId <= 0 {
		return false
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()
	if group2userRestricted == nil || group2userRestricted[group] == nil {
		return false
	}
	return group2userRestricted[group][userId]
}

// GetUserAllowedChannelsInGroup returns a map of channel IDs allowed for userId in group.
func GetUserAllowedChannelsInGroup(group string, userId int) map[int]bool {
	if userId <= 0 {
		return nil
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()
	if group2userAllowedChannels == nil || group2userAllowedChannels[group] == nil {
		return nil
	}
	userMap := group2userAllowedChannels[group][userId]
	if len(userMap) == 0 {
		return nil
	}
	res := make(map[int]bool, len(userMap))
	for k, v := range userMap {
		res[k] = v
	}
	return res
}


// IsUserAllowedChannelInGroup returns true if channelId is in userId's allowed channel set in group.
func IsUserAllowedChannelInGroup(group string, userId int, channelId int) bool {
	if userId <= 0 || channelId <= 0 {
		return false
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()
	if group2userAllowedChannels == nil || group2userAllowedChannels[group] == nil || group2userAllowedChannels[group][userId] == nil {
		return false
	}
	return group2userAllowedChannels[group][userId][channelId]
}

// IsChannelRestrictedInGroup returns true if the channel has AllowedUserIds configured in group.
func IsChannelRestrictedInGroup(group string, channelId int) bool {
	if channelId <= 0 {
		return false
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()
	if groupRestrictedChannels == nil || groupRestrictedChannels[group] == nil {
		return false
	}
	return groupRestrictedChannels[group][channelId]
}

func GetRandomSatisfiedChannel(
	group string,
	model string,
	retry int,
	filters []dto.ChannelFilter,
) (*Channel, error) {
	return GetRandomSatisfiedChannelForUserExcluding(group, model, 0, retry, filters, nil)
}

// GetRandomSatisfiedChannelExcluding is the cache-backed counterpart of
// GetChannelExcluding. It keeps priority and weight selection consistent for
// retries while removing channels already attempted by this request.
func GetRandomSatisfiedChannelExcluding(
	group string,
	model string,
	retry int,
	filters []dto.ChannelFilter,
	excludedChannelIds map[int]bool,
) (*Channel, error) {
	return GetRandomSatisfiedChannelForUserExcluding(group, model, 0, retry, filters, excludedChannelIds)
}

func ResolveChannelModelCostRule(ch *Channel, group string, modelName string) *SourceModelCostRule {
	if ch == nil {
		return nil
	}
	profiles := GetCachedUpstreamSourceProfiles()
	if len(profiles) == 0 {
		return nil
	}
	cleanURL := func(raw string) string {
		u := strings.ToLower(strings.TrimSpace(raw))
		u = strings.TrimPrefix(u, "http://")
		u = strings.TrimPrefix(u, "https://")
		return strings.TrimRight(u, "/")
	}
	var prof SourceCostProfile
	found := false
	if ch.BaseURL != nil && strings.TrimSpace(*ch.BaseURL) != "" {
		cu := cleanURL(*ch.BaseURL)
		for k, p := range profiles {
			if cleanURL(k) == cu {
				prof = p
				found = true
				break
			}
		}
	}
	if !found {
		key := fmt.Sprintf("channel-type-%d", ch.Type)
		if p, ok := profiles[key]; ok {
			prof = p
			found = true
		}
	}
	if !found || len(prof.ModelCostRules) == 0 {
		return nil
	}
	if rule := matchSourceModelCostRule(prof.ModelCostRules, ch.Id, group, modelName); rule != nil {
		return rule
	}
	// 若请求模型未命中规则，检查渠道模型映射（如 gemini-4-argon -> gemini-4-carbon）后的真实上游模型名
	if mappingStr := strings.TrimSpace(ch.GetModelMapping()); mappingStr != "" && mappingStr != "{}" {
		var mappingMap map[string]string
		if err := common.Unmarshal([]byte(mappingStr), &mappingMap); err == nil {
			if mapped, ok := mappingMap[modelName]; ok && strings.TrimSpace(mapped) != "" && mapped != modelName {
				return matchSourceModelCostRule(prof.ModelCostRules, ch.Id, group, strings.TrimSpace(mapped))
			}
		}
	}
	return nil
}

// ResolveChannelCostDiscountScale 获取渠道对应的进货折扣系数（如 0.8 代表充值 8 折，默认 1.0）。
func ResolveChannelCostDiscountScale(ch *Channel) float64 {
	if ch == nil || ch.BaseURL == nil || strings.TrimSpace(*ch.BaseURL) == "" {
		return 1.0
	}
	profiles := GetCachedUpstreamSourceProfiles()
	if len(profiles) == 0 {
		return 1.0
	}
	cu := strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(*ch.BaseURL)), "http://"), "https://"), "/")
	for k, p := range profiles {
		pk := strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(k)), "http://"), "https://"), "/")
		if pk == cu && p.CostDiscountScale > 0 {
			return p.CostDiscountScale
		}
	}
	return 1.0
}

func ResolveChannelPerCallMinInputTokens(ch *Channel, group string, modelName string) (int, bool, bool) {
	rule := ResolveChannelModelCostRule(ch, group, modelName)
	if rule != nil && rule.Mode == "per_call" && rule.MinInputTokens > 0 {
		return rule.MinInputTokens, rule.StrictMinInput, true
	}
	return 0, false, false
}

func estimateModelRatioCostUSD(modelName string, estIn int, avgOut int, costRatio float64) float64 {
	if costRatio <= 0 {
		return 0
	}
	modelRatio, _, _ := ratio_setting.GetModelRatio(modelName)
	if modelRatio <= 0 {
		modelRatio = 1.0
	}
	compRatio := ratio_setting.GetCompletionRatio(modelName)
	if compRatio <= 0 {
		compRatio = 1.0
	}
	inPricePer1M := modelRatio * 2.0
	outPricePer1M := inPricePer1M * compRatio
	return ((float64(estIn)*inPricePer1M + float64(avgOut)*outPricePer1M) / 1_000_000.0) * costRatio
}

// EstimateChannelRequestCostUSD 通用估算指定渠道承接单次请求的真实美元成本（含进货折扣与模型映射）。
// 统一覆盖 per_call / per_token / ratio 与默认倍率渠道，供路由器与通用防亏本护栏共享。
func EstimateChannelRequestCostUSD(ch *Channel, group string, modelName string, estIn int, estOut int) float64 {
	if ch == nil {
		return 0
	}
	discount := ResolveChannelCostDiscountScale(ch)
	rule := ResolveChannelModelCostRule(ch, group, modelName)
	if rule != nil {
		switch rule.Mode {
		case "per_call":
			return rule.Price * discount
		case "per_token":
			return ((float64(estIn)*rule.InputPrice + float64(estOut)*rule.OutputPrice) / 1_000_000.0) * discount
		case "ratio":
			return estimateModelRatioCostUSD(modelName, estIn, estOut, rule.CostRatio) * discount
		}
	}
	return estimateModelRatioCostUSD(modelName, estIn, estOut, resolveChannelEffectiveCostRatio(ch, group)) * discount
}

func conservativeOutputFloorForRouting(modelName string, avgOut int) int {
	m := strings.ToLower(strings.TrimSpace(modelName))
	if strings.Contains(m, "gemini-4-") || strings.Contains(m, "pro") || strings.Contains(m, "claude") {
		if avgOut < 2000 {
			return 2000
		}
	}
	return avgOut
}

func resolveChannelEffectiveCostRatio(ch *Channel, group string) float64 {
	if ch == nil {
		return 1.0
	}
	if ch.ChannelRatio != nil && *ch.ChannelRatio >= 0 {
		return *ch.ChannelRatio
	}
	profiles := GetCachedUpstreamSourceProfiles()
	if len(profiles) > 0 {
		cleanURL := func(raw string) string {
			u := strings.ToLower(strings.TrimSpace(raw))
			u = strings.TrimPrefix(u, "http://")
			u = strings.TrimPrefix(u, "https://")
			return strings.TrimRight(u, "/")
		}
		var prof SourceCostProfile
		found := false
		if ch.BaseURL != nil && strings.TrimSpace(*ch.BaseURL) != "" {
			cu := cleanURL(*ch.BaseURL)
			for k, p := range profiles {
				if cleanURL(k) == cu {
					prof = p
					found = true
					break
				}
			}
		}
		if !found {
			key := fmt.Sprintf("channel-type-%d", ch.Type)
			if p, ok := profiles[key]; ok {
				prof = p
				found = true
			}
		}
		if found {
			if prof.ChannelCostRatios != nil {
				if cr, ok := prof.ChannelCostRatios[ch.Id]; ok && cr >= 0 {
					return cr
				}
			}
			if prof.GroupCostRatios != nil && group != "" {
				if cr, ok := prof.GroupCostRatios[group]; ok && cr >= 0 {
					return cr
				}
			}
			if prof.DefaultCostRatio > 0 {
				return prof.DefaultCostRatio
			}
		}
	}
	return 1.0
}

// defaultPerCallThresholdBaseRatio 定义按次 min_input_tokens 与用户级 user_per_call_thresholds 的基准按量倍率。
// 当剩余最便宜可用按量渠道倍率变化（如接入 0.10x 或 0.20x 故障后只剩 0.25x）时，
// 有效阈值自动按 baseRatio / minNormalRatio 阶梯动态缩放。
const defaultPerCallThresholdBaseRatio = 0.20

func computeMultiStageThreshold(baseMinTokens int, minNormalRatio float64) int {
	if baseMinTokens <= 0 {
		return 0
	}
	if minNormalRatio <= 0 {
		// 存在 0x 自建免成本按量渠道时，始终优先免费按量渠道
		return 1 << 30
	}
	scaled := int(float64(baseMinTokens) * (defaultPerCallThresholdBaseRatio / minNormalRatio))
	if scaled < 1000 {
		return 1000
	}
	return scaled
}

type channelRelayHealth struct {
	consecutiveFails     int
	demotedUntil         int64
	lastProbeAt          int64
	emaLatencyMs         float64
	slowTimeouts         int
	siteLimitActive      bool
	siteLimitPausedUntil int64
	siteLimitWindowStart int64
	siteLimitWindowSent  int
	siteLimitWindowOk    int
	siteLimitWindowTotal int
	siteLimitProbeBudget int
}

var (
	channelRelayHealthMu  sync.RWMutex
	channelRelayHealthMap = make(map[int]*channelRelayHealth)
)

// RecordChannelSiteRateLimited 当上游返回整站总请求频次上限（如 "You have reached the total request limit: maximum 1200 requests in 1 minutes"）时，
// 启用 Beta-AIMD 多笔探测流控器：先静默 10s 让上游滑动窗口排水，随后每 15s 放行 K 笔（3~12 笔）探测请求，
// 成功率 >=60% 时指数爬坡恢复，再次触发限流时乘性减半并冷却，平衡利用率与报错风暴。
func RecordChannelSiteRateLimited(channelId int, errMsg string) bool {
	if channelId <= 0 || errMsg == "" {
		return false
	}
	low := strings.ToLower(errMsg)
	isSiteLimit := strings.Contains(low, "reached the total request limit") ||
		(strings.Contains(low, "maximum ") && strings.Contains(low, " requests in ")) ||
		strings.Contains(low, "upstream rate limit exceeded") ||
		strings.Contains(errMsg, "已达到总请求数限制")
	if !isSiteLimit {
		return false
	}
	now := time.Now().Unix()
	channelRelayHealthMu.Lock()
	st, ok := channelRelayHealthMap[channelId]
	if !ok {
		st = &channelRelayHealth{}
		channelRelayHealthMap[channelId] = st
	}
	if !st.siteLimitActive {
		st.siteLimitActive = true
		st.siteLimitProbeBudget = 4
		st.siteLimitPausedUntil = now + 10
		st.siteLimitWindowStart = now + 10
		st.siteLimitWindowSent = 0
		st.siteLimitWindowOk = 0
		st.siteLimitWindowTotal = 0
	} else if now >= st.siteLimitPausedUntil {
		// 乘性减半 (AIMD Multiplicative Decrease)，避免重新打爆限流窗口
		nextK := st.siteLimitProbeBudget / 2
		if nextK < 3 {
			nextK = 3
		}
		st.siteLimitProbeBudget = nextK
		st.siteLimitPausedUntil = now + 10
		st.siteLimitWindowStart = now + 10
		st.siteLimitWindowSent = 0
		st.siteLimitWindowOk = 0
		st.siteLimitWindowTotal = 0
	}
	if st.demotedUntil < now+30 {
		st.demotedUntil = now + 30
	}
	st.lastProbeAt = now
	channelRelayHealthMu.Unlock()
	return true
}

// ShouldSkipSiteRateLimitedChannel 判断整站限流中的渠道在本 15s 窗口是否已耗尽多笔探测配额 K。
func ShouldSkipSiteRateLimitedChannel(channelId int, modelName string) bool {
	if channelId <= 0 {
		return false
	}
	now := time.Now().Unix()
	channelRelayHealthMu.RLock()
	st, ok := channelRelayHealthMap[channelId]
	if !ok || !st.siteLimitActive {
		channelRelayHealthMu.RUnlock()
		return false
	}
	pausedUntil := st.siteLimitPausedUntil
	channelRelayHealthMu.RUnlock()

	if now < pausedUntil {
		return true
	}

	channelRelayHealthMu.Lock()
	defer channelRelayHealthMu.Unlock()

	st, ok = channelRelayHealthMap[channelId]
	if !ok || !st.siteLimitActive {
		return false
	}
	if now < st.siteLimitPausedUntil {
		return true
	}
	if st.siteLimitWindowStart == 0 {
		st.siteLimitWindowStart = now
	}
	if now-st.siteLimitWindowStart >= 15 {
		// 结算上一 15s 探测窗口：若 >=3 笔样本且成功率 >=60%，AIMD 倍增配额直至彻底解除限流
		if st.siteLimitWindowTotal >= 3 && float64(st.siteLimitWindowOk)/float64(st.siteLimitWindowTotal) >= 0.60 {
			st.siteLimitProbeBudget *= 2
			if st.siteLimitProbeBudget >= 64 {
				st.siteLimitActive = false
				st.demotedUntil = 0
				st.siteLimitWindowSent = 0
				st.siteLimitWindowOk = 0
				st.siteLimitWindowTotal = 0
				return false
			}
		} else {
			// 按该渠道×模型的 Beta 后验成功率动态决定下轮探测数 K ∈ [3, 12]
			p := ChannelSuccessProbabilityPosterior(channelId, modelName)
			dynK := int(math.Round(3.0 + 9.0*p))
			if dynK < 3 {
				dynK = 3
			} else if dynK > 12 {
				dynK = 12
			}
			st.siteLimitProbeBudget = dynK
		}
		st.siteLimitWindowStart = now
		st.siteLimitWindowSent = 0
		st.siteLimitWindowOk = 0
		st.siteLimitWindowTotal = 0
	}
	if st.siteLimitProbeBudget < 3 {
		st.siteLimitProbeBudget = 3
	}
	if st.siteLimitWindowSent < st.siteLimitProbeBudget {
		st.siteLimitWindowSent++
		return false
	}
	return true
}

// RecordChannelRelayOutcome 记录渠道在内存中继成功/失败结果，连续失败5次后临时爆红后置60秒（每1分钟放行1次金丝雀测活），成功1次立即恢复
func RecordChannelRelayOutcome(channelId int, success bool) {
	if channelId <= 0 {
		return
	}
	now := time.Now().Unix()
	channelRelayHealthMu.Lock()
	defer channelRelayHealthMu.Unlock()
	st, ok := channelRelayHealthMap[channelId]
	if !ok {
		if success {
			return
		}
		st = &channelRelayHealth{}
		channelRelayHealthMap[channelId] = st
	}
	if st.siteLimitActive {
		st.siteLimitWindowTotal++
		if success {
			st.siteLimitWindowOk++
		}
	}
	if success {
		st.consecutiveFails = 0
		if !st.siteLimitActive {
			st.demotedUntil = 0
		}
		st.lastProbeAt = 0
		return
	}
	st.consecutiveFails++
	if st.consecutiveFails >= 5 {
		st.demotedUntil = now + 60
	}
}

// RecordChannelRelayLatency 记录渠道实际响应耗时（EMA）与慢超时（>=60s无首字）次数；
// 连续3次慢超时触发60秒临时降权，正常快速响应立即恢复。
func RecordChannelRelayLatency(channelId int, latencyMs int64, isSlowTimeout bool) {
	if channelId <= 0 || latencyMs <= 0 {
		return
	}
	now := time.Now().Unix()
	channelRelayHealthMu.Lock()
	defer channelRelayHealthMu.Unlock()
	st, ok := channelRelayHealthMap[channelId]
	if !ok {
		st = &channelRelayHealth{}
		channelRelayHealthMap[channelId] = st
	}
	if st.emaLatencyMs <= 0 {
		st.emaLatencyMs = float64(latencyMs)
	} else {
		st.emaLatencyMs = st.emaLatencyMs*0.8 + float64(latencyMs)*0.2
	}
	if isSlowTimeout {
		st.slowTimeouts++
		if st.slowTimeouts >= 2 {
			st.demotedUntil = now + 60
		}
	} else if latencyMs < 60000 {
		st.slowTimeouts = 0
	}
}

func isChannelModelWebReverse(ch *Channel, modelName string) bool {
	if ch == nil {
		return false
	}
	check := func(s string) bool {
		low := strings.ToLower(strings.TrimSpace(s))
		return strings.Contains(low, "[官逆]") ||
			strings.Contains(low, "[vt逆]") ||
			strings.Contains(low, "count-[官]")
	}
	if check(ch.Name) {
		return true
	}
	if rawMap := strings.TrimSpace(ch.GetModelMapping()); rawMap != "" {
		var m map[string]string
		if err := common.UnmarshalJsonStr(rawMap, &m); err == nil {
			if mapped, ok := m[modelName]; ok && check(mapped) {
				return true
			}
		}
	}
	return false
}

// GetChannelLatencyPenaltyUSD 将渠道历史平均耗时折算为速度惩罚（每30秒≈$0.001，上限$0.008），
// 用于在盈利且成本相近的候选渠道中优先调度响应更快的通道。
func GetChannelLatencyPenaltyUSD(channelId int) float64 {
	if channelId <= 0 {
		return 0
	}
	channelRelayHealthMu.RLock()
	st, ok := channelRelayHealthMap[channelId]
	var ema float64
	if ok {
		ema = st.emaLatencyMs
	}
	channelRelayHealthMu.RUnlock()
	if ema <= 0 {
		return 0
	}
	penalty := (ema / 30000.0) * 0.001
	if penalty > 0.008 {
		penalty = 0.008
	}
	return penalty
}

// IsChannelTemporarilyDemoted 判断渠道是否处于短期故障后置期：
// 爆红后隔离 60 秒，满 60 秒后仅放行 1 笔真实请求做金丝雀测活（并发安全半开态），成功立即全量恢复，失败则自动顺延 60 秒。
func IsChannelTemporarilyDemoted(channelId int) bool {
	if channelId <= 0 {
		return false
	}
	now := time.Now().Unix()
	channelRelayHealthMu.RLock()
	st, ok := channelRelayHealthMap[channelId]
	if !ok || st.demotedUntil <= 0 {
		channelRelayHealthMu.RUnlock()
		return false
	}
	demotedUntil := st.demotedUntil
	channelRelayHealthMu.RUnlock()

	if demotedUntil <= now {
		channelRelayHealthMu.Lock()
		st, ok = channelRelayHealthMap[channelId]
		if ok && st.demotedUntil > 0 && st.demotedUntil <= now {
			// 半开金丝雀态：预占下一个 60 秒窗口，确保同一时刻只放行 1 笔真实请求测活
			st.demotedUntil = now + 60
			st.lastProbeAt = now
			channelRelayHealthMu.Unlock()
			return false
		}
		channelRelayHealthMu.Unlock()
	}
	return true
}

// IsGeminiPooledGroup 通用判断所有 Gemini 系列分组（忽略大小写），统一复用 Gemini组 调度池与最低成本路由，不改变用户实际计费与前端展示分组
func IsGeminiPooledGroup(group string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(group)), "gemini")
}

// ResolveUserModelPerCallPrice 获取指定用户在某分组某模型上的专属按次售价（USD/次）。
func ResolveUserModelPerCallPrice(userId int, group string, modelName string) (float64, bool) {
	if userId <= 0 || strings.TrimSpace(modelName) == "" {
		return 0, false
	}
	u, err := GetUserCache(userId)
	if err != nil || u == nil {
		return 0, false
	}
	setting := u.GetSetting()
	if len(setting.UserModelPriceRules) == 0 {
		return 0, false
	}
	targetModel := strings.ToLower(strings.TrimSpace(modelName))
	normTarget := strings.ToLower(strings.TrimSpace(ratio_setting.RoutingMatchModelName(modelName)))
	for _, rule := range setting.UserModelPriceRules {
		if rule.Price <= 0 || len(rule.Models) == 0 {
			continue
		}
		rg := strings.TrimSpace(rule.Group)
		if rg != "" && rg != "*" && rg != group {
			continue
		}
		for _, m := range rule.Models {
			lm := strings.ToLower(strings.TrimSpace(m))
			if lm == "" {
				continue
			}
			if lm == targetModel || lm == normTarget || lm == "*" {
				return rule.Price, true
			}
		}
	}
	return 0, false
}

func ResolveUserPerCallMinInputTokens(userId int, modelName string) (int, bool) {
	if userId <= 0 {
		return 0, false
	}
	u, err := GetUserCache(userId)
	if err != nil || u == nil {
		return 0, false
	}
	setting := u.GetSetting()
	if len(setting.UserPerCallThresholds) == 0 {
		return 0, false
	}
	targetModel := strings.TrimSpace(modelName)
	normTarget := strings.TrimSpace(ratio_setting.RoutingMatchModelName(targetModel))
	wildcardFound := false
	wildcardVal := 0
	for _, rule := range setting.UserPerCallThresholds {
		if rule.MinInputTokens < 0 || len(rule.Models) == 0 {
			continue
		}
		for _, m := range rule.Models {
			m = strings.TrimSpace(m)
			if m == "" {
				continue
			}
			if m == "*" {
				wildcardFound = true
				wildcardVal = rule.MinInputTokens
				continue
			}
			if strings.EqualFold(m, targetModel) || (normTarget != "" && strings.EqualFold(m, normTarget)) {
				return rule.MinInputTokens, true
			}
		}
	}
	if wildcardFound {
		return wildcardVal, true
	}
	return 0, false
}

func resolveActualUserGroupRatioForRouting(userId int, group string) float64 {
	if userId > 0 {
		if u, err := GetUserById(userId, false); err == nil && u != nil {
			us := u.GetSetting()
			if us.UserGroupRatios != nil {
				if r, ok := us.UserGroupRatios[group]; ok && r > 0 {
					return r
				}
			}
		}
	}
	if gr := ratio_setting.GetGroupRatio(group); gr > 0 {
		return gr
	}
	return 0.30
}

// ConservativeUserAvgOutForRevenue 取用户真实平均输出的 50% 作为保守收入保底（限制在 [150, 350] 之间，防止高估输出与分词器偏差导致按次亏本）
func ConservativeUserAvgOutForRevenue(avgOut int) int {
	if avgOut <= 0 {
		return 150
	}
	v := avgOut / 2
	if v < 150 {
		return 150
	}
	if v > 350 {
		return 350
	}
	return v
}

func applyEstimatedInputTokensRouting(channels []int, group string, modelName string, filters []dto.ChannelFilter, billingGroup string) []int {
	if len(channels) == 0 {
		return channels
	}
	estimatedInputTokens := 0
	userId := 0
	for _, f := range filters {
		if f.Kind == dto.FilterEstimatedInputTokens {
			if f.EstimatedInputTokens > 0 {
				estimatedInputTokens = f.EstimatedInputTokens
			}
			if f.UserId > 0 {
				userId = f.UserId
			}
		}
	}
	userThreshold, hasUserThreshold := ResolveUserPerCallMinInputTokens(userId, modelName)

	type perCallCandidate struct {
		chId          int
		baseMinTokens int
		strict        bool
	}
	var perCallCandidates []perCallCandidate
	var normalChannels []int
	minNormalRatio := -1.0

	for _, chId := range channels {
		ch, ok := channelsIDM[chId]
		if !ok {
			normalChannels = append(normalChannels, chId)
			continue
		}
		if minTokens, strict, hasRule := ResolveChannelPerCallMinInputTokens(ch, group, modelName); hasRule {
			perCallCandidates = append(perCallCandidates, perCallCandidate{
				chId:          chId,
				baseMinTokens: minTokens,
				strict:        strict,
			})
		} else {
			normalChannels = append(normalChannels, chId)
			cr := resolveChannelEffectiveCostRatio(ch, group)
			if minNormalRatio < 0 || cr < minNormalRatio {
				minNormalRatio = cr
			}
		}
	}

	if len(perCallCandidates) == 0 {
		return channels
	}

	// 若未获取到输入估算（<=0），严格限制的按次渠道绝不参与路由，仅保留非严格渠道与普通渠道
	if estimatedInputTokens <= 0 {
		out := make([]int, 0, len(channels))
		out = append(out, normalChannels...)
		for _, c := range perCallCandidates {
			if !c.strict {
				out = append(out, c.chId)
			}
		}
		return out
	}

	// 第 1 层：一维卡尔曼滤波校准本地分词器与上游真实 Token 偏差
	calibratedInputTokens := CalibrateEstimatedInputTokens(modelName, estimatedInputTokens)
	// 第 2 层：EWMA 均值 + 波动率上界缓存折算
	effectiveInputForRouting := EffectiveInputTokensForConservativeCacheRouting(userId, modelName, calibratedInputTokens)

	// Gemini组 及所有其他 Gemini 分组统一启用实时风险调整期望利润路由器：
	// 结合第 3 层（LogNormal 经验贝叶斯收缩 + Pinball 条件分位数）与第 4 层（Beta-Thompson 成功率 + CVaR 风险惩罚）
	if IsGeminiPooledGroup(group) {
		feat := RequestOutputFeatures{
			HasTools:       true,
			HasThinking:    strings.Contains(strings.ToLower(modelName), "thinking") || strings.Contains(strings.ToLower(modelName), "-high"),
			IsStream:       true,
			EstimatedInput: calibratedInputTokens,
		}
		conservativeFallbackOut := PredictConservativeOutputTokens(userId, modelName, feat)
		meanOut := GetUserOrModelAvgOutputTokens(userId, modelName)
		type costCandidate struct {
			chId int
			cost float64
		}
		var allowed []costCandidate
		var nonStrictPerCallFallback []int
		var breakEvenPerCallFallback []costCandidate
		userPriceGroup := billingGroup
		if strings.TrimSpace(userPriceGroup) == "" {
			userPriceGroup = group
		}
		actualUserRatio := resolveActualUserGroupRatioForRouting(userId, userPriceGroup)
		estUserRev := estimateModelRatioCostUSD(modelName, effectiveInputForRouting, conservativeFallbackOut, actualUserRatio)
		if EstimateTieredUserRevenueUSDHook != nil {
			if tieredSafeRev, ok := EstimateTieredUserRevenueUSDHook(modelName, calibratedInputTokens, GetUserModelConservativeCacheRatio(userId, modelName), conservativeFallbackOut, actualUserRatio); ok {
				estUserRev = tieredSafeRev
			}
		}
		estMeanRev := estimateModelRatioCostUSD(modelName, EffectiveInputTokensForCacheAwareRouting(userId, modelName, calibratedInputTokens), meanOut, actualUserRatio)
		if EstimateTieredUserRevenueUSDHook != nil {
			if tieredMeanRev, ok := EstimateTieredUserRevenueUSDHook(modelName, calibratedInputTokens, GetUserModelRecentCacheRatio(userId, modelName), meanOut, actualUserRatio); ok {
				estMeanRev = tieredMeanRev
			}
		}
		_, dynSafetyMargin, dynCVaRWeight := GetDynamicPolicyParams(modelName)
		userPerCallPrice, isUserPerCall := ResolveUserModelPerCallPrice(userId, userPriceGroup, modelName)

		for _, chId := range channels {
			ch, ok := channelsIDM[chId]
			if !ok {
				continue
			}
			if ShouldSkipSiteRateLimitedChannel(chId, modelName) {
				continue
			}
			discount := ResolveChannelCostDiscountScale(ch)
			rule := ResolveChannelModelCostRule(ch, group, modelName)
			var estCost float64
			if rule != nil {
				switch rule.Mode {
				case "per_call":
					effCallPrice := rule.Price * discount
					effUserThresh := userThreshold
					if hasUserThreshold && minNormalRatio >= 0 {
						effUserThresh = computeMultiStageThreshold(userThreshold, minNormalRatio)
					}
					if rule.MinInputTokens > 0 && rule.StrictMinInput {
						effThresh := rule.MinInputTokens
						if minNormalRatio >= 0 {
							effThresh = computeMultiStageThreshold(rule.MinInputTokens, minNormalRatio)
						}
						if hasUserThreshold && effUserThresh > effThresh {
							effThresh = effUserThresh
						}
						if effectiveInputForRouting < effThresh {
							// 若用户本身是按次付费且渠道单价严格低于用户售价，仍允许按最低成本比价；
							// 若用户是按量付费，仅在无可用按量渠道时作为不亏钱兜底
							if isUserPerCall && effCallPrice > 0 && effCallPrice < userPerCallPrice {
								estCost = effCallPrice
								allowed = append(allowed, costCandidate{chId: chId, cost: estCost})
								continue
							}
							if !isUserPerCall && effCallPrice > 0 && estUserRev >= effCallPrice*dynSafetyMargin {
								breakEvenPerCallFallback = append(breakEvenPerCallFallback, costCandidate{chId: chId, cost: effCallPrice})
							}
							continue
						}
					} else if hasUserThreshold && effectiveInputForRouting < effUserThresh {
						if isUserPerCall || effCallPrice <= 0 || estUserRev >= effCallPrice*dynSafetyMargin {
							nonStrictPerCallFallback = append(nonStrictPerCallFallback, chId)
						}
						continue
					}
					if !isUserPerCall && effCallPrice > 0 && ((estimatedInputTokens < 500 && effCallPrice >= 0.005) || estUserRev < effCallPrice*dynSafetyMargin) {
						// 通用防亏兜底：极小请求禁入按次渠道；按该请求实际倍率+缓存+动态保守分位算会亏本的按次渠道也不参与主路由
						continue
					}
					estCost = effCallPrice
				case "per_token":
					estCost = ((float64(effectiveInputForRouting)*rule.InputPrice + float64(conservativeFallbackOut)*rule.OutputPrice) / 1_000_000.0) * discount
				case "ratio":
					estCost = estimateModelRatioCostUSD(modelName, effectiveInputForRouting, conservativeFallbackOut, rule.CostRatio) * discount
				default:
					estCost = estimateModelRatioCostUSD(modelName, effectiveInputForRouting, conservativeFallbackOut, resolveChannelEffectiveCostRatio(ch, group)) * discount
				}
			} else {
				estCost = estimateModelRatioCostUSD(modelName, effectiveInputForRouting, conservativeFallbackOut, resolveChannelEffectiveCostRatio(ch, group)) * discount
			}
			// 按次付费用户硬性防亏损护栏（含 5% 安全垫）：任意渠道预估成本 >= 用户按次售价 * 0.95 时直接排除
			// 效果：小请求自动走更便宜的按量渠道（利润最大化），大请求自动走更便宜的按次渠道（封顶防亏损）
			if isUserPerCall && estCost >= userPerCallPrice*0.95 {
				continue
			}
			allowed = append(allowed, costCandidate{chId: chId, cost: estCost})
		}
		if len(allowed) > 0 {
			healthyNative := make([]costCandidate, 0, len(allowed))
			healthyWebReverse := make([]costCandidate, 0, len(allowed))
			demotedNative := make([]costCandidate, 0, len(allowed))
			demotedWebReverse := make([]costCandidate, 0, len(allowed))
			for _, item := range allowed {
				isWebRev := isChannelModelWebReverse(channelsIDM[item.chId], modelName)
				if IsChannelTemporarilyDemoted(item.chId) {
					if isWebRev {
						demotedWebReverse = append(demotedWebReverse, item)
					} else {
						demotedNative = append(demotedNative, item)
					}
				} else {
					if isWebRev {
						healthyWebReverse = append(healthyWebReverse, item)
					} else {
						healthyNative = append(healthyNative, item)
					}
				}
			}
			poolToPick := healthyNative
			if len(poolToPick) == 0 {
				poolToPick = demotedNative
			}
			if len(poolToPick) == 0 {
				poolToPick = healthyWebReverse
			}
			if len(poolToPick) == 0 {
				poolToPick = demotedWebReverse
			}
			type scoredCandidate struct {
				chId  int
				score float64
			}
			scored := make([]scoredCandidate, 0, len(poolToPick))
			for _, item := range poolToPick {
				// 结合进货折扣、Beta 后验成功率、期望毛利、失败重试/掉单机会成本、(渠道,模型)延迟机会成本与 CVaR 尾部惩罚，
				// 对全池候选取全局单位时间期望净收益最优者。
				prob := ChannelSuccessProbabilityPosterior(item.chId, modelName)
				revForOpp := estMeanRev
				expMargin := estMeanRev - item.cost
				if isUserPerCall {
					revForOpp = userPerCallPrice
					expMargin = userPerCallPrice - item.cost
				}
				cvarTailLoss := 0.0
				if !isUserPerCall && item.cost > estUserRev {
					cvarTailLoss = dynCVaRWeight * (item.cost - estUserRev)
				}
				retryAndDropOppCost := (1.0 - prob) * (0.002 + 0.15*math.Max(0, revForOpp))
				latencyOppCost := GetChannelModelLatencyPenaltyUSD(item.chId, modelName)
				utility := prob*expMargin - retryAndDropOppCost - latencyOppCost - cvarTailLoss
				scored = append(scored, scoredCandidate{
					chId:  item.chId,
					score: -utility,
				})
			}
			if len(scored) > 0 {
				sort.SliceStable(scored, func(i, j int) bool {
					return scored[i].score < scored[j].score
				})
				out := make([]int, 0, len(scored))
				for _, item := range scored {
					out = append(out, item.chId)
				}
				return out
			}
		}
		if len(breakEvenPerCallFallback) > 0 {
			minFB := breakEvenPerCallFallback[0].cost
			for _, item := range breakEvenPerCallFallback[1:] {
				if item.cost < minFB {
					minFB = item.cost
				}
			}
			out := make([]int, 0, len(breakEvenPerCallFallback))
			for _, item := range breakEvenPerCallFallback {
				if item.cost <= minFB+0.0005 {
					out = append(out, item.chId)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
		if len(nonStrictPerCallFallback) > 0 {
			return nonStrictPerCallFallback
		}
	}

	var preferredPerCall []int
	var nonStrictFallback []int
	for _, c := range perCallCandidates {
		effectiveThreshold := c.baseMinTokens
		if minNormalRatio >= 0 {
			effectiveThreshold = computeMultiStageThreshold(c.baseMinTokens, minNormalRatio)
		}
		if hasUserThreshold {
			effUserThresh := userThreshold
			if minNormalRatio >= 0 {
				effUserThresh = computeMultiStageThreshold(userThreshold, minNormalRatio)
			}
			if c.strict {
				if effUserThresh > effectiveThreshold {
					effectiveThreshold = effUserThresh
				}
			} else {
				effectiveThreshold = effUserThresh
			}
		}
		if effectiveInputForRouting >= effectiveThreshold {
			preferredPerCall = append(preferredPerCall, c.chId)
		} else if !c.strict {
			nonStrictFallback = append(nonStrictFallback, c.chId)
		}
	}

	// 大输入请求 (>= 当前剩余最便宜按量渠道的多阶段阈值)：忽略常规优先级，直接优先路由到按次渠道
	if len(preferredPerCall) > 0 {
		return preferredPerCall
	}
	// 小输入请求：优先走按量渠道，避开按次渠道
	if len(normalChannels) > 0 {
		return normalChannels
	}
	// 无可用按量渠道时：仅允许非 strict 的按次渠道兜底，strict_min_input=true 的渠道绝不承接小请求
	return nonStrictFallback
}

func HasMatchingPerCallChannelForInput(group string, modelName string, userId int, estimatedInputTokens int) bool {
	if !common.MemoryCacheEnabled || estimatedInputTokens <= 0 {
		return false
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	var pool []int
	routingGroup := group
	isRestricted := userId > 0 && group2userRestricted != nil && group2userRestricted[group] != nil && group2userRestricted[group][userId]
	if isRestricted {
		if group2userModel2channels != nil && group2userModel2channels[group] != nil && group2userModel2channels[group][userId] != nil {
			pool = group2userModel2channels[group][userId][modelName]
			if len(pool) == 0 {
				if norm := ratio_setting.RoutingMatchModelName(modelName); norm != "" && norm != modelName {
					pool = group2userModel2channels[group][userId][norm]
				}
			}
		}
	} else {
		if IsGeminiPooledGroup(group) {
			routingGroup = "Gemini组"
		}
		if group2model2channels != nil && group2model2channels[routingGroup] != nil {
			pool = group2model2channels[routingGroup][modelName]
			if len(pool) == 0 {
				if norm := ratio_setting.RoutingMatchModelName(modelName); norm != "" && norm != modelName {
					pool = group2model2channels[routingGroup][norm]
				}
			}
		}
	}

	minNormalRatio := -1.0
	var perCallMinTokens []int
	for _, chId := range pool {
		ch, ok := channelsIDM[chId]
		if !ok || ch.Status != common.ChannelStatusEnabled {
			continue
		}
		if minTokens, _, hasRule := ResolveChannelPerCallMinInputTokens(ch, group, modelName); hasRule {
			perCallMinTokens = append(perCallMinTokens, minTokens)
		} else {
			cr := resolveChannelEffectiveCostRatio(ch, group)
			if minNormalRatio < 0 || cr < minNormalRatio {
				minNormalRatio = cr
			}
		}
	}
	if len(perCallMinTokens) == 0 {
		return false
	}
	if minNormalRatio < 0 {
		return true
	}
	userThreshold, hasUserThreshold := ResolveUserPerCallMinInputTokens(userId, modelName)
	for _, baseMin := range perCallMinTokens {
		eff := computeMultiStageThreshold(baseMin, minNormalRatio)
		if hasUserThreshold {
			eff = computeMultiStageThreshold(userThreshold, minNormalRatio)
		}
		if estimatedInputTokens >= eff {
			return true
		}
	}
	return false
}

// GetRandomSatisfiedChannelForUserExcluding selects a channel considering user restriction:
// - Restricted users ONLY pick from their dedicated channel pool (even if disabled).
// - Unrestricted users ONLY pick from the public enabled pool (never touching dedicated channels).
func GetRandomSatisfiedChannelForUserExcluding(
	group string,
	model string,
	userId int,
	retry int,
	filters []dto.ChannelFilter,
	excludedChannelIds map[int]bool,
) (*Channel, error) {
	// if memory cache is disabled, get channel directly from database
	if !common.MemoryCacheEnabled {
		return GetChannelExcluding(group, model, retry, filters, excludedChannelIds)
	}

	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	var candidatePool []int
	routingGroup := group
	isRestricted := userId > 0 && group2userRestricted != nil && group2userRestricted[group] != nil && group2userRestricted[group][userId]

	if isRestricted {
		if group2userModel2channels != nil && group2userModel2channels[group] != nil && group2userModel2channels[group][userId] != nil {
			candidatePool = group2userModel2channels[group][userId][model]
			if len(candidatePool) == 0 {
				normalizedModel := ratio_setting.RoutingMatchModelName(model)
				if normalizedModel != "" && normalizedModel != model {
					candidatePool = group2userModel2channels[group][userId][normalizedModel]
				}
			}
		}
		// 严禁逃逸：受限用户若专属池无该模型，绝对不走公共渠道，直接返回 nil
		if len(candidatePool) == 0 {
			return nil, nil
		}
	} else {
		if group2model2channels != nil && group2model2channels[routingGroup] != nil {
			candidatePool = group2model2channels[routingGroup][model]
			if len(candidatePool) == 0 {
				normalizedModel := ratio_setting.RoutingMatchModelName(model)
				if normalizedModel != "" && normalizedModel != model {
					candidatePool = group2model2channels[routingGroup][normalizedModel]
				}
			}
		}
		if len(candidatePool) == 0 {
			return nil, nil
		}
	}

	// First, filter candidates by constraints
	channels, _ := filterCandidateIDs(candidatePool, model, filters)
	channels = filterChannelsByExcludedChannelIds(channels, excludedChannelIds)
	channels = applyEstimatedInputTokensRouting(channels, routingGroup, model, filters, group)

	if len(channels) == 0 {
		return nil, nil
	}

	if len(channels) == 1 {
		if channel, ok := channelsIDM[channels[0]]; ok {
			return channel, nil
		}
		return nil, fmt.Errorf("数据库一致性错误，渠道# %d 不存在，请联系管理员修复", channels[0])
	}

	uniquePriorities := make(map[int]bool)
	for _, channelId := range channels {
		if channel, ok := channelsIDM[channelId]; ok {
			uniquePriorities[int(channel.GetRoutingPriority())] = true
		} else {
			return nil, fmt.Errorf("数据库一致性错误，渠道# %d 不存在，请联系管理员修复", channelId)
		}
	}
	var sortedUniquePriorities []int
	for priority := range uniquePriorities {
		sortedUniquePriorities = append(sortedUniquePriorities, priority)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(sortedUniquePriorities)))

	if len(excludedChannelIds) > 0 || retry < 0 {
		retry = 0
	}
	if retry >= len(uniquePriorities) {
		retry = len(uniquePriorities) - 1
	}
	targetPriority := int64(sortedUniquePriorities[retry])

	// get the priority for the given retry number
	var sumWeight = 0
	var targetChannels []*Channel
	for _, channelId := range channels {
		if channel, ok := channelsIDM[channelId]; ok {
			if channel.GetRoutingPriority() == targetPriority {
				sumWeight += channel.GetWeight()
				targetChannels = append(targetChannels, channel)
			}
		} else {
			return nil, fmt.Errorf("数据库一致性错误，渠道# %d 不存在，请联系管理员修复", channelId)
		}
	}

	if len(targetChannels) == 0 {
		return nil, errors.New(fmt.Sprintf("no channel found, group: %s, model: %s, priority: %d", group, model, targetPriority))
	}
	if len(excludedChannelIds) > 0 {
		// A retry must be predictable: after excluding failed channels, try
		// the highest remaining enabled weight in the current priority.
		// Keep the first request on the existing weighted-random path.
		sort.SliceStable(targetChannels, func(i, j int) bool {
			if targetChannels[i].GetWeight() != targetChannels[j].GetWeight() {
				return targetChannels[i].GetWeight() > targetChannels[j].GetWeight()
			}
			return targetChannels[i].Id < targetChannels[j].Id
		})
		return targetChannels[0], nil
	}

	allZeroWeights := sumWeight == 0
	if allZeroWeights {
		// All-zero weights retain the historical equal-share behavior.
		sumWeight = len(targetChannels)
	}

	randomWeight := rand.Intn(sumWeight)

	// Find a channel based on its weight
	for _, channel := range targetChannels {
		weight := channel.GetWeight()
		if allZeroWeights {
			weight = 1
		}
		randomWeight -= weight
		if randomWeight < 0 {
			return channel, nil
		}
	}
	// return null if no channel is not found
	return nil, errors.New("channel not found")
}

func filterChannelsByExcludedChannelIds(channelIds []int, excludedChannelIds map[int]bool) []int {
	if len(excludedChannelIds) == 0 {
		return channelIds
	}
	filtered := make([]int, 0, len(channelIds))
	for _, channelId := range channelIds {
		if !excludedChannelIds[channelId] {
			filtered = append(filtered, channelId)
		}
	}
	return filtered
}

// BuildEffectiveRetryExcludedChannelIds 根据渠道已尝试次数与硬排除列表计算当前重试应排除的渠道集合：
// 严格遵守【一次请求，一个渠道只能请求一次】原则，任何已尝试过的渠道（triedCounts[id] > 0）及硬排除渠道均直接排除，
// 坚决避免同渠道被多次重试，确保下游严格按【优先级从高到低 -> 权重从高到低】依次遍历所有不同候选渠道；
// 分组内所有不同渠道尝试完毕后即刻停止重试，绝不开启回环重复请求。
func BuildEffectiveRetryExcludedChannelIds(
	group string,
	modelName string,
	userId int,
	filters []dto.ChannelFilter,
	hardExcluded map[int]bool,
	triedCounts map[int]int,
	lastTriedId int,
	allowMultiPass bool,
	allowFullWrap bool,
) map[int]bool {
	if len(hardExcluded) == 0 && len(triedCounts) == 0 {
		return nil
	}
	res := make(map[int]bool, len(hardExcluded)+len(triedCounts))
	for id, v := range hardExcluded {
		if v {
			res[id] = true
		}
	}
	for id, cnt := range triedCounts {
		maxAttempts := 1
		if common.MemoryCacheEnabled && IsGeminiPooledGroup(group) {
			channelSyncLock.RLock()
			if ch, ok := channelsIDM[id]; ok && ch != nil {
				if rule := ResolveChannelModelCostRule(ch, group, modelName); rule != nil && rule.Mode == "per_call" {
					// 按次低价渠道遇到偶发非硬错误时，允许二次重试（最多尝试 2 次），避免大请求过早掉入高价按量渠道
					maxAttempts = 2
				}
			}
			channelSyncLock.RUnlock()
		}
		if cnt >= maxAttempts {
			res[id] = true
		}
	}
	return res
}

func CacheGetChannel(id int) (*Channel, error) {
	if !common.MemoryCacheEnabled {
		return GetChannelById(id, true)
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	c, ok := channelsIDM[id]
	if !ok {
		return nil, fmt.Errorf("渠道# %d，已不存在", id)
	}
	return c, nil
}

func CacheGetChannelInfo(id int) (*ChannelInfo, error) {
	if !common.MemoryCacheEnabled {
		channel, err := GetChannelById(id, true)
		if err != nil {
			return nil, err
		}
		return &channel.ChannelInfo, nil
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	c, ok := channelsIDM[id]
	if !ok {
		return nil, fmt.Errorf("渠道# %d，已不存在", id)
	}
	return &c.ChannelInfo, nil
}

func CacheUpdateChannelStatus(id int, status int) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	defer channelSyncLock.Unlock()
	if channel, ok := channelsIDM[id]; ok {
		channel.Status = status
	}
	if status != common.ChannelStatusEnabled {
		// delete the channel from group2model2channels
		for group, model2channels := range group2model2channels {
			for model, channels := range model2channels {
				for i, channelId := range channels {
					if channelId == id {
						// remove the channel from the slice
						group2model2channels[group][model] = append(channels[:i], channels[i+1:]...)
						break
					}
				}
			}
		}
	}
}

func CacheUpdateChannel(channel *Channel) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	if channel == nil {
		channelSyncLock.Unlock()
		return
	}

	if channelsIDM == nil {
		channelsIDM = make(map[int]*Channel)
	}
	if oldChannel, ok := channelsIDM[channel.Id]; ok {
		logger.LogDebug(nil, "CacheUpdateChannel before: id=%d, name=%s, status=%d, polling_index=%d", channel.Id, channel.Name, channel.Status, oldChannel.ChannelInfo.MultiKeyPollingIndex)
	}
	channelsIDM[channel.Id] = channel
	if channel2advancedCustomConfig == nil {
		channel2advancedCustomConfig = make(map[int]*kitdto.AdvancedCustomConfig)
	}
	delete(channel2advancedCustomConfig, channel.Id)
	if channel.Type == constant.ChannelTypeAdvancedCustom {
		if config := channel.GetOtherSettings().AdvancedCustom; config != nil {
			channel2advancedCustomConfig[channel.Id] = config
		}
	}
	logger.LogDebug(nil, "CacheUpdateChannel after: id=%d, name=%s, status=%d, polling_index=%d", channel.Id, channel.Name, channel.Status, channel.ChannelInfo.MultiKeyPollingIndex)
	// Lock ordering: do NOT hold channelSyncLock while calling
	// InvalidatePricingCache. GetPricing acquires updatePricingLock first and then
	// channelSyncLock.RLock (via loadPricingAdvancedCustomConfigs); acquiring
	// updatePricingLock while holding channelSyncLock would be an AB-BA deadlock.
	channelSyncLock.Unlock()
	InvalidatePricingCache()
}

// DisableChannelModel 当某个渠道明确返回某模型不存在/不支持（如 404_not_found / not supported by any configured account）时，
// 立即从内存路由缓存（公共池与专属用户池）及数据库 channels.models / abilities 中移除该渠道对该模型的绑定，
// 彻底防止没有该模型的渠道继续被调度请求并报错。
func DisableChannelModel(channelId int, modelNames ...string) {
	if channelId <= 0 || len(modelNames) == 0 {
		return
	}
	targetSet := make(map[string]bool, len(modelNames))
	for _, m := range modelNames {
		m = strings.TrimSpace(m)
		if m != "" {
			targetSet[m] = true
		}
	}
	if len(targetSet) == 0 {
		return
	}

	if common.MemoryCacheEnabled {
		channelSyncLock.Lock()
		for group, model2channels := range group2model2channels {
			for m := range targetSet {
				if chs, ok := model2channels[m]; ok && len(chs) > 0 {
					filtered := make([]int, 0, len(chs))
					for _, cid := range chs {
						if cid != channelId {
							filtered = append(filtered, cid)
						}
					}
					group2model2channels[group][m] = filtered
				}
			}
		}
		for group, userMap := range group2userModel2channels {
			for uid, model2channels := range userMap {
				for m := range targetSet {
					if chs, ok := model2channels[m]; ok && len(chs) > 0 {
						filtered := make([]int, 0, len(chs))
						for _, cid := range chs {
							if cid != channelId {
								filtered = append(filtered, cid)
							}
						}
						group2userModel2channels[group][uid][m] = filtered
					}
				}
			}
		}
		if ch, ok := channelsIDM[channelId]; ok && ch != nil {
			oldModels := ch.GetModels()
			kept := make([]string, 0, len(oldModels))
			for _, om := range oldModels {
				om = strings.TrimSpace(om)
				if om != "" && !targetSet[om] {
					kept = append(kept, om)
				}
			}
			ch.Models = strings.Join(kept, ",")
			mappingStr := strings.TrimSpace(ch.GetModelMapping())
			if mappingStr != "" && mappingStr != "{}" {
				var mappingMap map[string]string
				if err := common.Unmarshal([]byte(mappingStr), &mappingMap); err == nil && len(mappingMap) > 0 {
					mappingModified := false
					for m := range targetSet {
						if _, exists := mappingMap[m]; exists {
							delete(mappingMap, m)
							mappingModified = true
						}
					}
					if mappingModified {
						if newMappingBytes, err := common.Marshal(mappingMap); err == nil {
							newMappingStr := string(newMappingBytes)
							ch.ModelMapping = &newMappingStr
						}
					}
				}
			}
		}
		channelSyncLock.Unlock()
	}

	if DB == nil {
		return
	}
	go func() {
		var ch Channel
		if err := DB.Select("id", "models", "model_mapping").Where("id = ?", channelId).First(&ch).Error; err != nil {
			return
		}
		oldModels := strings.Split(ch.Models, ",")
		kept := make([]string, 0, len(oldModels))
		removed := make([]string, 0, len(targetSet))
		for _, om := range oldModels {
			om = strings.TrimSpace(om)
			if om == "" {
				continue
			}
			if targetSet[om] {
				removed = append(removed, om)
				continue
			}
			kept = append(kept, om)
		}
		mappingStr := strings.TrimSpace(ch.GetModelMapping())
		var mappingMap map[string]string
		mappingModified := false
		if mappingStr != "" && mappingStr != "{}" {
			if err := common.Unmarshal([]byte(mappingStr), &mappingMap); err == nil && len(mappingMap) > 0 {
				for m := range targetSet {
					if _, exists := mappingMap[m]; exists {
						delete(mappingMap, m)
						removed = append(removed, m)
						mappingModified = true
					}
				}
			}
		}
		if len(removed) == 0 {
			return
		}
		updates := map[string]any{
			"models": strings.Join(kept, ","),
		}
		if mappingModified {
			if newMappingBytes, err := common.Marshal(mappingMap); err == nil {
				updates["model_mapping"] = string(newMappingBytes)
			}
		}
		_ = DB.Model(&Channel{}).Where("id = ?", channelId).Updates(updates).Error
		_ = DB.Where("channel_id = ? AND model IN ?", channelId, removed).Delete(&Ability{}).Error
		common.SysLog(fmt.Sprintf("渠道 #%d 因上游返回模型不存在(404/unsupported)，已自动移除不支持的模型: %s", channelId, strings.Join(removed, ", ")))
	}()
}

var (
	channelModel404StreakMu sync.Mutex
	channelModel404Streak   = make(map[string]int)
)

func RecordChannelModelSuccess(channelId int, modelNames ...string) {
	if channelId <= 0 || len(modelNames) == 0 {
		return
	}
	channelModel404StreakMu.Lock()
	for _, m := range modelNames {
		m = strings.TrimSpace(m)
		if m != "" {
			delete(channelModel404Streak, fmt.Sprintf("%d:%s", channelId, m))
		}
	}
	channelModel404StreakMu.Unlock()
}

// RecordChannelModelUnsupportedFailure 已禁用永久删模型逻辑：不再调用 DisableChannelModel 从 channels.models/model_mapping/abilities 删除模型，
// 单请求内由重试机制直接排除当前渠道并顺延后续渠道，长期不可用由 10 分钟全报错爆红 + 3 分钟测活机制统一管理。
func RecordChannelModelUnsupportedFailure(channelId int, immediate bool, modelNames ...string) {
	return
}

// RemoveChannelModelFromMemoryCache 仅在内存中即时摘除单个 (channelId, modelName) 路由绑定，避免持锁全表重建。
func RemoveChannelModelFromMemoryCache(channelId int, modelName string) {
	modelName = strings.TrimSpace(modelName)
	if !common.MemoryCacheEnabled || channelId <= 0 || modelName == "" {
		return
	}
	channelSyncLock.Lock()
	defer channelSyncLock.Unlock()
	for group, model2channels := range group2model2channels {
		if chs, ok := model2channels[modelName]; ok && len(chs) > 0 {
			filtered := make([]int, 0, len(chs))
			for _, cid := range chs {
				if cid != channelId {
					filtered = append(filtered, cid)
				}
			}
			group2model2channels[group][modelName] = filtered
		}
	}
	for group, userMap := range group2userModel2channels {
		for uid, model2channels := range userMap {
			if chs, ok := model2channels[modelName]; ok && len(chs) > 0 {
				filtered := make([]int, 0, len(chs))
				for _, cid := range chs {
					if cid != channelId {
						filtered = append(filtered, cid)
					}
				}
				group2userModel2channels[group][uid][modelName] = filtered
			}
		}
	}
}

var (
	debouncedCacheRefreshMu      sync.Mutex
	debouncedCacheRefreshPending bool
)

// ScheduleInitChannelCacheRefresh 异步去抖刷新全量渠道缓存（1s 合并窗口），避免高并发爆红时反复全表重载。
func ScheduleInitChannelCacheRefresh() {
	if !common.MemoryCacheEnabled || DB == nil {
		return
	}
	debouncedCacheRefreshMu.Lock()
	if debouncedCacheRefreshPending {
		debouncedCacheRefreshMu.Unlock()
		return
	}
	debouncedCacheRefreshPending = true
	debouncedCacheRefreshMu.Unlock()

	time.AfterFunc(1*time.Second, func() {
		debouncedCacheRefreshMu.Lock()
		debouncedCacheRefreshPending = false
		debouncedCacheRefreshMu.Unlock()
		InitChannelCache()
	})
}
