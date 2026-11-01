package model

import (
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
	"github.com/bytedance/gopkg/util/gopool"
)

var (
	autoDiscoveredMapMu         sync.RWMutex
	autoDiscoveredModelMappings = make(map[int]map[string]string) // channelID -> originModel -> targetModel
)

// normalizeAutoMapBaseURL 归一化渠道 BaseURL，以便同源站点（如 www.apiloop.top 与 direct.apiloop.top）能够共享已配置的模型映射。
func normalizeAutoMapBaseURL(raw string) string {
	trimmed := strings.TrimSpace(strings.ToLower(raw))
	trimmed = strings.TrimRight(trimmed, "/")
	trimmed = strings.TrimSuffix(trimmed, "/v1")
	trimmed = strings.TrimRight(trimmed, "/")
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return trimmed
	}
	host := parsed.Host
	for _, prefix := range []string{"www.", "direct."} {
		if strings.HasPrefix(host, prefix) && strings.Count(host, ".") >= 2 {
			host = strings.TrimPrefix(host, prefix)
			break
		}
	}
	return host + strings.TrimRight(parsed.Path, "/")
}

func parseChannelModelMapJSON(raw string) map[string]string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return nil
	}
	parsed := make(map[string]string)
	if err := common.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return nil
	}
	out := make(map[string]string, len(parsed))
	for k, v := range parsed {
		ks := strings.TrimSpace(k)
		vs := strings.TrimSpace(v)
		if ks != "" && vs != "" {
			out[ks] = vs
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func resolveChainedMapping(modelMap map[string]string, originModel string) (string, bool) {
	if len(modelMap) == 0 || originModel == "" {
		return "", false
	}
	current := originModel
	visited := map[string]bool{current: true}
	mapped := false
	for {
		next, exists := modelMap[current]
		base := hostreasoning.BaseModelName(current)
		if (!exists || next == "") && base != current {
			next, exists = modelMap[base]
		}
		if !exists || next == "" || next == current {
			break
		}
		if visited[next] {
			break
		}
		visited[next] = true
		current = next
		mapped = true
	}
	if mapped && current != "" && current != originModel {
		return current, true
	}
	return "", false
}

// ResolveAutoChannelModelMapping 在当前渠道未显式配置 originModel 的 model_mapping 时，自动识别目标模型：
// 1. 优先命中运行时 404 自愈已探测出的模型映射缓存；
// 2. 复用相同 BaseURL 兄弟渠道已配置的显式 model_mapping；
// 3. 基于当前渠道自身的 models 列表识别同族真实模型（如去 -c 计费后缀、图像模型别名、本地调度器 -tiered/-preview 变体）。
func ResolveAutoChannelModelMapping(channelID int, originModel string) (string, bool) {
	originModel = strings.TrimSpace(originModel)
	if channelID <= 0 || originModel == "" {
		return "", false
	}

	// 1. 检查运行时已自动探测出的映射缓存
	autoDiscoveredMapMu.RLock()
	if chMap, ok := autoDiscoveredModelMappings[channelID]; ok {
		if target, ok := chMap[originModel]; ok && target != "" && target != originModel {
			autoDiscoveredMapMu.RUnlock()
			return target, true
		}
	}
	autoDiscoveredMapMu.RUnlock()

	if !common.MemoryCacheEnabled {
		return "", false
	}

	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	ch, ok := channelsIDM[channelID]
	if !ok || ch == nil {
		return "", false
	}

	// 若当前渠道自身已有显式映射，直接返回
	if ownMap := parseChannelModelMapJSON(ch.GetModelMapping()); len(ownMap) > 0 {
		if target, found := resolveChainedMapping(ownMap, originModel); found {
			return target, true
		}
	}

	normURL := normalizeAutoMapBaseURL(ch.GetBaseURL())

	// 2. 相同 BaseURL 的兄弟渠道映射共享
	if normURL != "" {
		for peerID, peer := range channelsIDM {
			if peerID == channelID || peer == nil || peer.Status != common.ChannelStatusEnabled {
				continue
			}
			if normalizeAutoMapBaseURL(peer.GetBaseURL()) != normURL {
				continue
			}
			peerMap := parseChannelModelMapJSON(peer.GetModelMapping())
			if len(peerMap) == 0 {
				continue
			}
			if target, found := resolveChainedMapping(peerMap, originModel); found {
				return target, true
			}
		}
	}

	// 3. 当前渠道自身 models 列表内同族真实模型推断
	localModels := ch.GetModels()
	if len(localModels) == 0 {
		return "", false
	}
	localSet := make(map[string]struct{}, len(localModels))
	for _, m := range localModels {
		trimmed := strings.TrimSpace(m)
		if trimmed != "" {
			localSet[trimmed] = struct{}{}
		}
	}

	if target, found := inferSiblingFromChannelModels(originModel, localSet, normURL); found {
		return target, true
	}

	return "", false
}

func inferSiblingFromChannelModels(originModel string, localSet map[string]struct{}, normURL string) (string, bool) {
	hasLocal := func(name string) bool {
		if name == "" || name == originModel {
			return false
		}
		_, ok := localSet[name]
		return ok
	}

	// 规则 A：按次计费后缀 -c 自动剥离与同渠道对齐
	if strings.HasSuffix(originModel, "-c") {
		stripped := strings.TrimSuffix(originModel, "-c")
		if hasLocal(stripped) {
			return stripped, true
		}
		if strings.HasSuffix(stripped, "-thinking") {
			noThinking := strings.TrimSuffix(stripped, "-thinking")
			if hasLocal(noThinking) {
				return noThinking, true
			}
		}
		if strings.HasSuffix(stripped, "-preview") {
			noPreview := strings.TrimSuffix(stripped, "-preview")
			if hasLocal(noPreview) {
				return noPreview, true
			}
		} else if hasLocal(stripped + "-preview") {
			return stripped + "-preview", true
		}
		// 图像模型同渠道别名自动对齐（如 gemini-3.1-flash-image-preview-c -> gemini-nano-banana-2.1 / nano-banana-2 / gemini-3.1-flash-image）
		if strings.HasPrefix(stripped, "gemini-3.1-flash-image") {
			for _, cand := range []string{
				"gemini-3.1-flash-image-preview",
				"gemini-3.1-flash-image",
				"gemini-nano-banana-2.1",
				"nano-banana-2",
				"gemini-2.5-flash-image",
			} {
				if hasLocal(cand) {
					return cand, true
				}
			}
		}
		if strings.HasPrefix(stripped, "gemini-3-pro-image") || strings.HasPrefix(stripped, "gemini-3.0-pro-image") {
			for _, cand := range []string{
				"gemini-3-pro-image-preview",
				"gemini-3-pro-image",
				"gemini-3.0-pro-image",
				"nano-banana-pro",
			} {
				if hasLocal(cand) {
					return cand, true
				}
			}
		}
	}

	// 规则 B：本地调度器（18331 / 18333）或仅配置了变体模型的渠道自动对齐
	isLocalScheduler := strings.Contains(normURL, ":18331") || strings.Contains(normURL, ":18333")
	_, originInLocal := localSet[originModel]

	if isLocalScheduler || !originInLocal {
		if (originModel == "gemini-3.8-flash" || originModel == "gemini-3.7-flash" || originModel == "gemini-3.6-flash") && hasLocal("gemini-3.8-flash-tiered") {
			return "gemini-3.8-flash-tiered", true
		}
		if strings.HasSuffix(originModel, "-preview") {
			noPreview := strings.TrimSuffix(originModel, "-preview")
			if hasLocal(noPreview) {
				return noPreview, true
			}
		} else if hasLocal(originModel + "-preview") {
			return originModel + "-preview", true
		}
	}

	return "", false
}

// MatchBestUpstreamModel 根据上游 /v1/models 真实返回的模型列表（upstreamModels），
// 为请求模型 originModel 匹配最合适的上游真实模型名（排除刚刚触发 404 的 attemptedModel）。
func MatchBestUpstreamModel(originModel string, attemptedModel string, upstreamModels []string) (targetModel string, verifiedFromUpstreamList bool) {
	originModel = strings.TrimSpace(originModel)
	attemptedModel = strings.TrimSpace(attemptedModel)
	if originModel == "" {
		return "", false
	}

	candidates := buildAutoModelCandidates(originModel)

	if len(upstreamModels) > 0 {
		exactSet := make(map[string]string, len(upstreamModels))
		lowerSet := make(map[string]string, len(upstreamModels))
		for _, m := range upstreamModels {
			trimmed := strings.TrimSpace(m)
			if trimmed == "" || strings.EqualFold(trimmed, attemptedModel) {
				continue
			}
			exactSet[trimmed] = trimmed
			lowerSet[strings.ToLower(trimmed)] = trimmed
		}

		// 1. 精确或忽略大小写匹配候选模型
		for _, cand := range candidates {
			if cand == "" || strings.EqualFold(cand, attemptedModel) {
				continue
			}
			if hit, ok := exactSet[cand]; ok {
				return hit, true
			}
			if hit, ok := lowerSet[strings.ToLower(cand)]; ok {
				return hit, true
			}
		}

		// 2. 前缀匹配（如上游模型带 a/、models/、【cli】 等渠道前缀）
		for _, cand := range candidates {
			if cand == "" || strings.EqualFold(cand, attemptedModel) {
				continue
			}
			candLower := strings.ToLower(cand)
			for _, upModel := range upstreamModels {
				upTrimmed := strings.TrimSpace(upModel)
				if upTrimmed == "" || strings.EqualFold(upTrimmed, attemptedModel) {
					continue
				}
				upLower := strings.ToLower(upTrimmed)
				if strings.HasSuffix(upLower, "/"+candLower) || strings.HasSuffix(upLower, "】"+candLower) {
					return upTrimmed, true
				}
			}
		}
		return "", false
	}

	// 当上游不支持 /v1/models 接口时，仅尝试高确定性的直接变体回退（去 -c 后缀、或 -preview 互转）
	deterministic := make([]string, 0, 4)
	if strings.HasSuffix(originModel, "-c") {
		stripped := strings.TrimSuffix(originModel, "-c")
		deterministic = append(deterministic, stripped)
		if strings.HasSuffix(stripped, "-preview") {
			deterministic = append(deterministic, strings.TrimSuffix(stripped, "-preview"))
		}
	} else if strings.HasSuffix(originModel, "-preview") {
		deterministic = append(deterministic, strings.TrimSuffix(originModel, "-preview"))
	} else if strings.HasPrefix(originModel, "gemini-3") {
		deterministic = append(deterministic, originModel+"-preview")
	}

	for _, cand := range deterministic {
		if cand != "" && cand != originModel && cand != attemptedModel {
			return cand, false
		}
	}
	return "", false
}

func buildAutoModelCandidates(originModel string) []string {
	var list []string
	seen := make(map[string]struct{})
	add := func(m string) {
		m = strings.TrimSpace(m)
		if m == "" {
			return
		}
		if _, ok := seen[m]; ok {
			return
		}
		seen[m] = struct{}{}
		list = append(list, m)
	}

	// 保留原始名称（以防前一次尝试的是错误映射，而上游本身支持 originModel）
	add(originModel)

	base := strings.TrimSuffix(originModel, "-c")
	add(base)

	// 剥离已知渠道前缀（如 a/、【cli】）
	if idx := strings.LastIndex(base, "/"); idx >= 0 && idx+1 < len(base) {
		add(base[idx+1:])
	}
	if idx := strings.LastIndex(base, "】"); idx >= 0 && idx+len("】") < len(base) {
		add(base[idx+len("】"):])
	}

	// -preview 互转
	if strings.HasSuffix(base, "-preview") {
		noPreview := strings.TrimSuffix(base, "-preview")
		add(noPreview)
		add(noPreview + "-tiered")
		add(noPreview + "-latest")
	} else {
		add(base + "-preview")
		add(base + "-tiered")
		add(base + "-latest")
	}

	// 剥离推理/档位后缀并同时生成 -preview 互转候选
	root := base
	for _, suffix := range []string{
		"-maxthinking-search",
		"-maxthinking",
		"-thinking",
		"-nothinking",
		"-extra-low",
		"-tiered",
		"-medium",
		"-high",
		"-low",
		"-agent",
	} {
		if strings.HasSuffix(root, suffix) {
			root = strings.TrimSuffix(root, suffix)
			add(root)
			if strings.HasSuffix(root, "-preview") {
				add(strings.TrimSuffix(root, "-preview"))
			} else {
				add(root + "-preview")
			}
		}
	}

	// 同模型族标准等价回退链
	switch {
	case strings.HasPrefix(root, "gemini-3.1-flash-image"):
		for _, m := range []string{
			"gemini-3.1-flash-image-preview",
			"gemini-3.1-flash-image",
			"gemini-nano-banana-2.1",
			"nano-banana-2",
			"gemini-2.5-flash-image",
		} {
			add(m)
		}
	case strings.HasPrefix(root, "gemini-3-pro-image") || strings.HasPrefix(root, "gemini-3.0-pro-image"):
		for _, m := range []string{
			"gemini-3-pro-image-preview",
			"gemini-3-pro-image",
			"gemini-3.0-pro-image",
			"nano-banana-pro",
		} {
			add(m)
		}
	case strings.HasPrefix(root, "gemini-3.8-flash") || strings.HasPrefix(root, "gemini-3.7-flash") || strings.HasPrefix(root, "gemini-3.6-flash"):
		for _, m := range []string{
			"gemini-3.8-flash-tiered",
			"gemini-3.8-flash",
			"gemini-3.8-flash-high",
			"gemini-3.8-flash-medium",
			"gemini-3.8-flash-low",
			"gemini-3.5-flash",
			"gemini-3-flash-preview",
			"gemini-3-flash",
			"gemini-2.5-flash",
		} {
			add(m)
		}
	case strings.HasPrefix(root, "gemini-3.1-flash-lite") || strings.HasPrefix(root, "gemini-3.5-flash-lite"):
		for _, m := range []string{
			"gemini-3.1-flash-lite",
			"gemini-3.1-flash-lite-preview",
			"gemini-3.5-flash-lite",
			"gemini-2.5-flash-lite",
			"gemini-2.5-flash",
		} {
			add(m)
		}
	case strings.HasPrefix(root, "gemini-3-flash") || strings.HasPrefix(root, "gemini-3.5-flash"):
		for _, m := range []string{
			"gemini-3-flash-preview",
			"gemini-3-flash",
			"gemini-3.5-flash",
			"gemini-3.8-flash-tiered",
			"gemini-3.8-flash",
			"gemini-2.5-flash",
		} {
			add(m)
		}
	case strings.HasPrefix(root, "gemini-4-argon") || strings.HasPrefix(root, "gemini-3.1-pro"):
		for _, m := range []string{
			"gemini-4-argon",
			"gemini-3.1-pro-preview",
			"gemini-3.1-pro",
			"gemini-3-pro-preview",
		} {
			add(m)
		}
	}

	return list
}

// SaveAutoDiscoveredModelMapping 将自动识别并验证有效的模型映射写入运行时缓存、渠道内存缓存以及数据库 model_mapping 字段。
func SaveAutoDiscoveredModelMapping(channelID int, originModel string, targetModel string) string {
	originModel = strings.TrimSpace(originModel)
	targetModel = strings.TrimSpace(targetModel)
	if channelID <= 0 || originModel == "" || targetModel == "" || originModel == targetModel {
		return ""
	}

	autoDiscoveredMapMu.Lock()
	if autoDiscoveredModelMappings[channelID] == nil {
		autoDiscoveredModelMappings[channelID] = make(map[string]string)
	}
	autoDiscoveredModelMappings[channelID][originModel] = targetModel
	autoDiscoveredMapMu.Unlock()

	var encodedStr string
	channelSyncLock.Lock()
	if ch, ok := channelsIDM[channelID]; ok && ch != nil {
		currentMap := parseChannelModelMapJSON(ch.GetModelMapping())
		if currentMap == nil {
			currentMap = make(map[string]string)
		}
		if existing, exists := currentMap[originModel]; !exists || existing == "" {
			currentMap[originModel] = targetModel
			if encoded, err := common.Marshal(currentMap); err == nil {
				encodedStr = string(encoded)
				ch.ModelMapping = &encodedStr
			}
		} else if encoded, err := common.Marshal(currentMap); err == nil {
			encodedStr = string(encoded)
		}
	}
	channelSyncLock.Unlock()

	if encodedStr == "" {
		fallbackMap := map[string]string{originModel: targetModel}
		if encoded, err := common.Marshal(fallbackMap); err == nil {
			encodedStr = string(encoded)
		}
	}

	// 异步持久化到数据库 channels.model_mapping，使后台界面直接可见且重启不丢失
	gopool.Go(func() {
		if DB == nil {
			return
		}
		existingCh, err := GetChannelById(channelID, true)
		if err != nil || existingCh == nil {
			return
		}
		dbMap := parseChannelModelMapJSON(existingCh.GetModelMapping())
		if dbMap == nil {
			dbMap = make(map[string]string)
		}
		if existing, exists := dbMap[originModel]; exists && existing != "" {
			return
		}
		dbMap[originModel] = targetModel
		encoded, err := common.Marshal(dbMap)
		if err != nil {
			return
		}
		newMappingStr := string(encoded)
		if err := DB.Model(&Channel{}).Where("id = ?", channelID).Update("model_mapping", newMappingStr).Error; err != nil {
			logger.LogWarn(nil, fmt.Sprintf("自动保存渠道 #%d 模型映射 (%s -> %s) 失败: %v", channelID, originModel, targetModel, err))
			return
		}
		logger.LogInfo(nil, fmt.Sprintf("已自动识别并持久化渠道 #%d 模型映射: %s -> %s", channelID, originModel, targetModel))
	})

	return encodedStr
}
