package openai

import (
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

type openAIChoiceAggregator struct {
	index            int
	role             string
	content          strings.Builder
	reasoning        strings.Builder
	toolCallsByIndex map[int]*dto.ToolCallResponse
	toolCallOrder    []int
	finishReason     string
	annotations      json.RawMessage
}

type OpenAIStreamAggregator struct {
	id                string
	model             string
	created           int64
	systemFingerprint string
	choices           map[int]*openAIChoiceAggregator
	choiceOrder       []int
	usage             *dto.Usage
}

func NewOpenAIStreamAggregator() *OpenAIStreamAggregator {
	return &OpenAIStreamAggregator{
		choices:     make(map[int]*openAIChoiceAggregator),
		choiceOrder: make([]int, 0),
	}
}

func (agg *OpenAIStreamAggregator) Feed(streamResp *dto.ChatCompletionsStreamResponse) {
	if streamResp == nil {
		return
	}
	if streamResp.Id != "" {
		agg.id = streamResp.Id
	}
	if streamResp.Model != "" {
		agg.model = streamResp.Model
	}
	if streamResp.Created != 0 {
		agg.created = streamResp.Created
	}
	if streamResp.SystemFingerprint != nil && *streamResp.SystemFingerprint != "" {
		agg.systemFingerprint = *streamResp.SystemFingerprint
	}
	if streamResp.Usage != nil {
		agg.usage = dto.MergeUsageNonZero(agg.usage, streamResp.Usage)
	}

	for _, choice := range streamResp.Choices {
		idx := choice.Index
		ch, exists := agg.choices[idx]
		if !exists {
			ch = &openAIChoiceAggregator{
				index:            idx,
				role:             "assistant",
				toolCallsByIndex: make(map[int]*dto.ToolCallResponse),
			}
			agg.choices[idx] = ch
			agg.choiceOrder = append(agg.choiceOrder, idx)
		}
		if choice.Delta.Role != "" {
			ch.role = choice.Delta.Role
		}
		if choice.Delta.Content != nil {
			ch.content.WriteString(*choice.Delta.Content)
		}
		if rc := choice.Delta.GetReasoningContent(); rc != "" {
			ch.reasoning.WriteString(rc)
		}
		if len(choice.Delta.Annotations) > 0 {
			ch.annotations = choice.Delta.Annotations
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" && *choice.FinishReason != "null" {
			ch.finishReason = *choice.FinishReason
		}

		for i, tc := range choice.Delta.ToolCalls {
			toolIdx := i
			if tc.Index != nil {
				toolIdx = *tc.Index
			} else if tc.ID != "" {
				found := false
				for _, existingIdx := range ch.toolCallOrder {
					if existing := ch.toolCallsByIndex[existingIdx]; existing != nil && existing.ID == tc.ID {
						toolIdx = existingIdx
						found = true
						break
					}
				}
				if !found {
					toolIdx = len(ch.toolCallOrder)
				}
			} else {
				toolIdx = len(ch.toolCallOrder)
			}

			existing, ok := ch.toolCallsByIndex[toolIdx]
			if !ok {
				callType := tc.Type
				if callType == nil || callType == "" {
					callType = "function"
				}
				existing = &dto.ToolCallResponse{
					Index: kitutil.GetPointer(toolIdx),
					ID:    tc.ID,
					Type:  callType,
					Function: dto.FunctionResponse{
						Name:      tc.Function.Name,
						Arguments: tc.Function.Arguments,
					},
				}
				ch.toolCallsByIndex[toolIdx] = existing
				ch.toolCallOrder = append(ch.toolCallOrder, toolIdx)
			} else {
				if tc.ID != "" {
					existing.ID = tc.ID
				}
				if tc.Type != nil && tc.Type != "" {
					existing.Type = tc.Type
				}
				if tc.Function.Name != "" {
					existing.Function.Name += tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					existing.Function.Arguments += tc.Function.Arguments
				}
			}
		}
	}
}

func (agg *OpenAIStreamAggregator) HasMeaningfulContent() bool {
	if agg == nil || len(agg.choiceOrder) == 0 {
		return false
	}
	for _, idx := range agg.choiceOrder {
		ch := agg.choices[idx]
		if ch == nil {
			continue
		}
		if strings.TrimSpace(ch.content.String()) != "" {
			return true
		}
		if strings.TrimSpace(ch.reasoning.String()) != "" {
			return true
		}
		if len(ch.toolCallOrder) > 0 {
			return true
		}
		if len(ch.annotations) > 0 {
			return true
		}
	}
	return false
}

