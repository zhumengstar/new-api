package setting

import (
	"encoding/json"
	"strings"
	"sync"
)

var (
	sensitiveMutex sync.RWMutex

	CheckSensitiveEnabled = true
	CheckSensitiveOnPromptEnabled = true

	// ChargeSensitiveWordsPromptEnabled 检测到敏感词或上游安全审查时是否按输入（Prompt）Token 计费
	ChargeSensitiveWordsPromptEnabled = true

	//var CheckSensitiveOnCompletionEnabled = true

	// StopOnSensitiveEnabled 如果检测到敏感词，是否立刻停止生成，否则替换敏感词
	StopOnSensitiveEnabled = true

	// StreamCacheQueueLength 流模式缓存队列长度，0表示无缓存
	StreamCacheQueueLength = 0

	// SensitiveWords 敏感词
	SensitiveWords = []string{
		"test_sensitive",
	}

	// CheckSensitiveGroups 选中的检测生效分组。只有属于这些分组的请求才检测敏感词，未选中的不检测
	CheckSensitiveGroups = []string{}
)

func SensitiveWordsToString() string {
	sensitiveMutex.RLock()
	defer sensitiveMutex.RUnlock()
	return strings.Join(SensitiveWords, "\n")
}

func SensitiveWordsFromString(s string) {
	sensitiveMutex.Lock()
	defer sensitiveMutex.Unlock()
	SensitiveWords = []string{}
	sw := strings.Split(s, "\n")
	for _, w := range sw {
		w = strings.TrimSpace(w)
		if w != "" {
			SensitiveWords = append(SensitiveWords, w)
		}
	}
}

func CheckSensitiveGroupsToString() string {
	sensitiveMutex.RLock()
	defer sensitiveMutex.RUnlock()
	bytes, err := json.Marshal(CheckSensitiveGroups)
	if err != nil {
		return "[]"
	}
	return string(bytes)
}

func CheckSensitiveGroupsFromString(s string) {
	sensitiveMutex.Lock()
	defer sensitiveMutex.Unlock()
	CheckSensitiveGroups = []string{}
	s = strings.TrimSpace(s)
	if s == "" {
		return
	}
	var list []string
	if err := json.Unmarshal([]byte(s), &list); err == nil {
		for _, item := range list {
			item = strings.TrimSpace(item)
			if item != "" {
				CheckSensitiveGroups = append(CheckSensitiveGroups, item)
			}
		}
		return
	}
	parts := strings.Split(s, ",")
	for _, item := range parts {
		item = strings.TrimSpace(item)
		if item != "" {
			CheckSensitiveGroups = append(CheckSensitiveGroups, item)
		}
	}
}

func ShouldCheckPromptSensitive() bool {
	return CheckSensitiveEnabled && CheckSensitiveOnPromptEnabled
}

// ShouldCheckPromptSensitiveForGroup 根据请求涉及的分组判断是否需要执行敏感词检测
// 规则：只有在 CheckSensitiveGroups 中被选择的分组才检测，未选择的不检测
func ShouldCheckPromptSensitiveForGroup(groups ...string) bool {
	if !CheckSensitiveEnabled || !CheckSensitiveOnPromptEnabled {
		return false
	}
	sensitiveMutex.RLock()
	defer sensitiveMutex.RUnlock()

	// 未选择任何分组，则未选择的不检测，直接返回 false
	if len(CheckSensitiveGroups) == 0 {
		return false
	}

	for _, target := range CheckSensitiveGroups {
		if target == "*" {
			return true
		}
	}

	for _, g := range groups {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		for _, target := range CheckSensitiveGroups {
			if strings.EqualFold(target, g) {
				return true
			}
		}
	}
	return false
}

//func ShouldCheckCompletionSensitive() bool {
//	return CheckSensitiveEnabled && CheckSensitiveOnCompletionEnabled
//}
