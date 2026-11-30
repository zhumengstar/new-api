package model

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
)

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

// ResolveAutoChannelModelMapping 已彻底移除代码级自动模型映射逻辑，始终返回 false。
func ResolveAutoChannelModelMapping(channelID int, originModel string) (string, bool) {
	return "", false
}

// MatchBestUpstreamModel 已禁用代码中自动替换/降级模型，始终请求原生模型。
func MatchBestUpstreamModel(originModel string, attemptedModel string, upstreamModels []string) (targetModel string, verifiedFromUpstreamList bool) {
	return "", false
}

// SaveAutoDiscoveredModelMapping 已禁用自动写入渠道 model_mapping。
func SaveAutoDiscoveredModelMapping(channelID int, originModel string, targetModel string) string {
	return ""
}
