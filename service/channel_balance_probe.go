package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
)

const (
	channelNoBalanceProbeInterval     = 60 * time.Second
	channelNoBalanceProbeInitialDelay = 20 * time.Second
	channelNoBalanceProbeTimeout      = 15 * time.Second
	channelNoBalanceProbeConcurrency  = 3
)

var (
	channelNoBalanceProbeOnce    sync.Once
	channelNoBalanceProbeRunning atomic.Bool
)

// StartChannelNoBalanceProbeTask 每 1 分钟对当前标记为“上游无余额/爆红”的启用渠道发送一次最小探测请求，
// 若上游返回 HTTP 200 且无余额不足文案，则立即清除红标。
func StartChannelNoBalanceProbeTask() {
	channelNoBalanceProbeOnce.Do(func() {
		go func() {
			time.Sleep(channelNoBalanceProbeInitialDelay)
			if model.IsScheduledTaskEnabled("channel_no_balance_probe") {
				t0 := time.Now()
				p, rec := ProbeNoBalanceChannels(context.Background())
				if p > 0 || rec > 0 {
					model.RecordScheduledTaskRun("channel_no_balance_probe", "ok", fmt.Sprintf("探测 %d 个爆红渠道，恢复 %d 个", p, rec), fmt.Sprintf(`{"probed":%d,"recovered":%d}`, p, rec), fmt.Sprintf(`{"probed":%d,"recovered":%d}`, p, rec), 0, time.Since(t0).Milliseconds())
				}
			}

			ticker := time.NewTicker(channelNoBalanceProbeInterval)
			defer ticker.Stop()
			for range ticker.C {
				if !model.IsScheduledTaskEnabled("channel_no_balance_probe") {
					continue
				}
				t0 := time.Now()
				p, rec := ProbeNoBalanceChannels(context.Background())
				if p > 0 || rec > 0 {
					model.RecordScheduledTaskRun("channel_no_balance_probe", "ok", fmt.Sprintf("探测 %d 个爆红渠道，恢复 %d 个", p, rec), fmt.Sprintf(`{"probed":%d,"recovered":%d}`, p, rec), fmt.Sprintf(`{"probed":%d,"recovered":%d}`, p, rec), 0, time.Since(t0).Milliseconds())
				}
			}
		}()
		common.SysLog("channel no-balance probe worker started (interval=1m, timeout=15s)")
	})
}

// ProbeNoBalanceChannels 遍历 GetChannelNoBalanceMap() 中的爆红渠道，并发执行最小请求测活。
// 返回 (本轮检测渠道数, 本轮恢复摘红渠道数)。
func ProbeNoBalanceChannels(ctx context.Context) (int, int) {
	if !channelNoBalanceProbeRunning.CompareAndSwap(false, true) {
		return 0, 0
	}
	defer channelNoBalanceProbeRunning.Store(false)

	noBalMap := model.GetChannelNoBalanceMap()
	if len(noBalMap) == 0 {
		return 0, 0
	}

	var (
		checked   atomic.Int32
		recovered atomic.Int32
		wg        sync.WaitGroup
		sem       = make(chan struct{}, channelNoBalanceProbeConcurrency)
	)

	for chID := range noBalMap {
		channelId := chID
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()

			ch, err := model.GetChannelById(channelId, false)
			if err != nil || ch == nil || ch.Status != common.ChannelStatusEnabled {
				return
			}
			keys := ch.GetKeys()
			if len(keys) == 0 || strings.TrimSpace(keys[0]) == "" {
				return
			}
			key := strings.TrimSpace(keys[0])
			baseURL := strings.TrimRight(strings.TrimSpace(ch.GetBaseURL()), "/")
			if baseURL == "" {
				return
			}
			reqModel := pickCheapestProbeModel(ch)
			if reqModel == "" {
				return
			}
			mappedModel := mapProbeModelName(ch.GetModelMapping(), reqModel)

			checked.Add(1)
			ok, detail := sendMinimalBalanceProbe(ctx, ch.Type, baseURL, key, mappedModel)
			if ok {
				model.ClearChannelBalanceExhausted(channelId)
				recovered.Add(1)
				common.SysLog(fmt.Sprintf("[BalanceProbe] channel #%d (%s) model %s recovered (%s), cleared no-balance red flag", channelId, baseURL, mappedModel, detail))
			} else if isBalanceExhaustedProbeText(detail) {
				model.RecordChannelBalanceExhausted(channelId, detail)
				common.SysLog(fmt.Sprintf("[BalanceProbe] channel #%d (%s) model %s still no balance: %s", channelId, baseURL, mappedModel, detail))
			} else {
				common.SysLog(fmt.Sprintf("[BalanceProbe] channel #%d (%s) model %s inconclusive: %s", channelId, baseURL, mappedModel, detail))
			}
		}()
	}
	wg.Wait()
	return int(checked.Load()), int(recovered.Load())
}

// pickCheapestProbeModel 从渠道模型列表中优先挑选成本最低的 flash-lite / flash 类模型进行最小探测。
func pickCheapestProbeModel(ch *model.Channel) string {
	models := ch.GetRoutableModels()
	if len(models) == 0 {
		models = ch.GetModels()
	}
	if len(models) == 0 {
		return ""
	}
	var fallbackFlash string
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		lm := strings.ToLower(m)
		if strings.Contains(lm, "image") || strings.Contains(lm, "banana") || strings.Contains(lm, "veo") || strings.Contains(lm, "video") {
			continue
		}
		if strings.Contains(lm, "flash-lite") {
			return m
		}
		if fallbackFlash == "" && strings.Contains(lm, "flash") {
			fallbackFlash = m
		}
	}
	if fallbackFlash != "" {
		return fallbackFlash
	}
	return strings.TrimSpace(models[0])
}

func mapProbeModelName(mappingJSON, modelName string) string {
	mappingJSON = strings.TrimSpace(mappingJSON)
	if mappingJSON == "" {
		return modelName
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(mappingJSON), &m); err != nil {
		return modelName
	}
	if mapped, ok := m[modelName]; ok && strings.TrimSpace(mapped) != "" {
		return strings.TrimSpace(mapped)
	}
	return modelName
}

func sendMinimalBalanceProbe(parentCtx context.Context, channelType int, baseURL, apiKey, modelName string) (bool, string) {
	ctx, cancel := context.WithTimeout(parentCtx, channelNoBalanceProbeTimeout)
	defer cancel()

	client := &http.Client{Timeout: channelNoBalanceProbeTimeout}

	var reqURL string
	var payload []byte
	var err error
	isGemini := channelType == constant.ChannelTypeGemini

	if isGemini {
		reqURL = fmt.Sprintf("%s/v1beta/models/%s:generateContent", baseURL, url.PathEscape(modelName))
		payload, err = json.Marshal(map[string]any{
			"contents": []map[string]any{
				{"role": "user", "parts": []map[string]string{{"text": "hi"}}},
			},
			"generationConfig": map[string]any{"maxOutputTokens": 4},
		})
	} else {
		reqURL = fmt.Sprintf("%s/v1/chat/completions", baseURL)
		payload, err = json.Marshal(map[string]any{
			"model":      modelName,
			"messages":   []map[string]string{{"role": "user", "content": "hi"}},
			"max_tokens": 4,
		})
	}
	if err != nil {
		return false, err.Error()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(payload))
	if err != nil {
		return false, err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if isGemini {
		req.Header.Set("x-goog-api-key", apiKey)
	} else {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	bodyText := strings.TrimSpace(string(bodyBytes))
	if len(bodyText) > 160 {
		bodyText = bodyText[:160]
	}

	if resp.StatusCode == http.StatusOK && !isBalanceExhaustedProbeText(bodyText) {
		return true, "HTTP 200"
	}
	if resp.StatusCode == http.StatusPaymentRequired {
		return false, fmt.Sprintf("HTTP 402 %s", bodyText)
	}
	return false, fmt.Sprintf("HTTP %d %s", resp.StatusCode, bodyText)
}

func isBalanceExhaustedProbeText(text string) bool {
	if text == "" {
		return false
	}
	if strings.Contains(text, "余额不足") || strings.Contains(text, "额度不足") {
		return true
	}
	lower := strings.ToLower(text)
	for _, kw := range []string{
		"insufficient user quota",
		"insufficient balance",
		"insufficient account balance",
		"credit balance is too low",
		"not enough quota",
		"http 402",
		"status_code=402",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}
