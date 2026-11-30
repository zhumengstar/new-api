package common

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	kitreasoning "github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/samber/lo"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

var negativeIndexRegexp = regexp.MustCompile(`\.(-\d+)`)

const (
	paramOverrideContextRequestHeaders = "request_headers"
	paramOverrideContextHeaderOverride = "header_override"
	paramOverrideContextAuditRecorder  = "__param_override_audit_recorder"
)

var errSourceHeaderNotFound = errors.New("source header does not exist")

var paramOverrideSensitivePathPrefixes = []string{
	"model",
	"original_model",
	"upstream_model",
	"reasoning",
	"reasoning_effort",
	"output_config",
	"generationConfig.thinkingConfig",
	"generation_config.thinking_config",
	"service_tier",
	"inference_geo",
	"speed",
	"messages",
	"input",
	"instructions",
	"system",
	"contents",
	"systemInstruction",
	"system_instruction",
}

type paramOverrideAuditRecorder struct {
	lines []string
}

type ConditionOperation struct {
	Path           string `json:"path"`             // JSON路径
	Mode           string `json:"mode"`             // full, prefix, suffix, contains, gt, gte, lt, lte
	Value          any    `json:"value"`            // 匹配的值
	Invert         bool   `json:"invert"`           // 反选功能，true表示取反结果
	PassMissingKey bool   `json:"pass_missing_key"` // 未获取到json key时的行为
}

type ParamOperation struct {
	Path       string               `json:"path"`
	Mode       string               `json:"mode"` // delete, set, move, copy, prepend, append, trim_prefix, trim_suffix, ensure_prefix, ensure_suffix, trim_space, to_lower, to_upper, replace, regex_replace, return_error, prune_objects, ensure_tool_ids, set_header, delete_header, copy_header, move_header, pass_headers, sync_fields
	Value      any                  `json:"value"`
	KeepOrigin bool                 `json:"keep_origin"`
	From       string               `json:"from,omitempty"`
	To         string               `json:"to,omitempty"`
	Conditions []ConditionOperation `json:"conditions,omitempty"` // 条件列表
	Logic      string               `json:"logic,omitempty"`      // AND, OR (默认OR)
	Recursive  bool                 `json:"recursive,omitempty"`  // 支持递归匹配/删除
}

type ParamOverrideReturnError struct {
	Message    string
	StatusCode int
	Code       string
	Type       string
	SkipRetry  bool
}

func (e *ParamOverrideReturnError) Error() string {
	if e == nil {
		return "param override return error"
	}
	if e.Message == "" {
		return "param override return error"
	}
	return e.Message
}

func AsParamOverrideReturnError(err error) (*ParamOverrideReturnError, bool) {
	if err == nil {
		return nil, false
	}
	var target *ParamOverrideReturnError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

func NewAPIErrorFromParamOverride(err *ParamOverrideReturnError) *types.NewAPIError {
	if err == nil {
		return types.NewError(
			errors.New("param override return error is nil"),
			types.ErrorCodeChannelParamOverrideInvalid,
			types.ErrOptionWithSkipRetry(),
		)
	}

	statusCode := err.StatusCode
	if statusCode < http.StatusContinue || statusCode > http.StatusNetworkAuthenticationRequired {
		statusCode = http.StatusBadRequest
	}

	errorCode := err.Code
	if strings.TrimSpace(errorCode) == "" {
		errorCode = string(types.ErrorCodeInvalidRequest)
	}

	errorType := err.Type
	if strings.TrimSpace(errorType) == "" {
		errorType = "invalid_request_error"
	}

	message := strings.TrimSpace(err.Message)
	if message == "" {
		message = "request blocked by param override"
	}

	opts := make([]types.NewAPIErrorOptions, 0, 1)
	if err.SkipRetry {
		opts = append(opts, types.ErrOptionWithSkipRetry())
	}

	return types.WithOpenAIError(types.OpenAIError{
		Message: message,
		Type:    errorType,
		Code:    errorCode,
	}, statusCode, opts...)
}

func ApplyParamOverride(jsonData []byte, paramOverride map[string]any, conditionContext map[string]any) ([]byte, error) {
	if len(paramOverride) == 0 {
		return jsonData, nil
	}
	auditRecorder := getParamOverrideAuditRecorder(conditionContext)

	// 尝试断言为操作格式
	if operations, ok := tryParseOperations(paramOverride); ok {
		legacyOverride := buildLegacyParamOverride(paramOverride)
		workingJSON := jsonData
		var err error
		if len(legacyOverride) > 0 {
			workingJSON, err = applyOperationsLegacy(workingJSON, legacyOverride, auditRecorder)
			if err != nil {
				return nil, err
			}
		}

		// 使用新方法（基于 []byte，避免整包 string 拷贝）
		return applyOperations(workingJSON, operations, conditionContext)
	}

	// 直接使用旧方法
	return applyOperationsLegacy(jsonData, paramOverride, auditRecorder)
}

func buildLegacyParamOverride(paramOverride map[string]any) map[string]any {
	if len(paramOverride) == 0 {
		return nil
	}
	legacy := make(map[string]any, len(paramOverride))
	for key, value := range paramOverride {
		if strings.EqualFold(strings.TrimSpace(key), "operations") {
			continue
		}
		legacy[key] = value
	}
	return legacy
}

func ApplyParamOverrideWithRelayInfo(jsonData []byte, info *RelayInfo) ([]byte, error) {
	paramOverride := getParamOverrideMap(info)
	if len(paramOverride) == 0 {
		return jsonData, nil
	}

	overrideCtx := BuildParamOverrideContext(info)
	var recorder *paramOverrideAuditRecorder
	if shouldEnableParamOverrideAudit(paramOverride) {
		recorder = &paramOverrideAuditRecorder{}
		overrideCtx[paramOverrideContextAuditRecorder] = recorder
	}
	result, err := ApplyParamOverride(jsonData, paramOverride, overrideCtx)
	if err != nil {
		return nil, err
	}
	syncReasoningEffortAfterParamOverride(info, jsonData, result)
	syncRuntimeHeaderOverrideFromContext(info, overrideCtx)
	if info != nil {
		if recorder != nil {
			info.ParamOverrideAudit = recorder.lines
		} else {
			info.ParamOverrideAudit = nil
		}
	}
	return result, nil
}

func syncReasoningEffortAfterParamOverride(info *RelayInfo, before, after []byte) {
	if info == nil {
		return
	}
	_, existedBefore := extractReasoningEffortFromJSON(info.GetFinalRequestRelayFormat(), before)
	effort, existsAfter := extractReasoningEffortFromJSON(info.GetFinalRequestRelayFormat(), after)
	if existsAfter {
		info.SetReasoningEffort(effort)
		return
	}
	if existedBefore {
		info.SetReasoningEffort("")
	}
}

func extractReasoningEffortFromJSON(format types.RelayFormat, data []byte) (string, bool) {
	switch format {
	case types.RelayFormatOpenAI:
		if effort, exists := firstStringValue(data, "reasoning_effort"); exists && effort != "" {
			return effort, true
		}
		if enabled := gjson.GetBytes(data, "reasoning.enabled"); enabled.Exists() {
			if enabled.Type != gjson.True && enabled.Type != gjson.False {
				return "", true
			}
			if !enabled.Bool() {
				return string(kitreasoning.EffortNone), true
			}
			if effort, exists := firstStringValue(data, "reasoning.effort"); exists && effort != "" {
				return effort, true
			}
			if budget := gjson.GetBytes(data, "reasoning.max_tokens"); budget.Exists() {
				return reasoningEffortFromBudgetValue(budget)
			}
			return string(kitreasoning.EffortHigh), true
		}
		if effort, exists := firstStringValue(data, "reasoning.effort"); exists && effort != "" {
			return effort, true
		}
		if budget := gjson.GetBytes(data, "reasoning.max_tokens"); budget.Exists() {
			return reasoningEffortFromBudgetValue(budget)
		}
		return "", false
	case types.RelayFormatOpenAIResponses:
		return firstStringValue(data, "reasoning.effort")
	case types.RelayFormatClaude:
		if effort, exists := firstStringValue(data, "output_config.effort"); exists && effort != "" {
			return effort, true
		}
		thinkingType, hasThinkingType := firstStringValue(data, "thinking.type")
		if thinkingType == "disabled" {
			return string(kitreasoning.EffortNone), true
		}
		if budget := gjson.GetBytes(data, "thinking.budget_tokens"); budget.Exists() {
			return reasoningEffortFromBudgetValue(budget)
		}
		if thinkingType == "enabled" || thinkingType == "adaptive" {
			return string(kitreasoning.EffortHigh), true
		}
		return "", hasThinkingType
	case types.RelayFormatGemini:
		level, hasLevel := firstStringValue(data,
			"generationConfig.thinkingConfig.thinkingLevel",
			"generation_config.thinking_config.thinking_level",
		)
		if level != "" {
			return level, true
		}
		for _, path := range []string{
			"generationConfig.thinkingConfig.thinkingBudget",
			"generation_config.thinking_config.thinking_budget",
		} {
			if budget := gjson.GetBytes(data, path); budget.Exists() {
				return reasoningEffortFromBudgetValue(budget)
			}
		}
		return "", hasLevel
	default:
		return "", false
	}
}

func firstStringValue(data []byte, paths ...string) (string, bool) {
	for _, path := range paths {
		value := gjson.GetBytes(data, path)
		if !value.Exists() {
			continue
		}
		if value.Type != gjson.String {
			return "", true
		}
		return strings.TrimSpace(value.String()), true
	}
	return "", false
}

func reasoningEffortFromBudgetValue(value gjson.Result) (string, bool) {
	if value.Type != gjson.Number {
		return "", true
	}
	budget := value.Float()
	switch {
	case budget == 0:
		return string(kitreasoning.EffortNone), true
	case budget < 0:
		return string(kitreasoning.EffortHigh), true
	case budget <= 1024:
		return string(kitreasoning.EffortLow), true
	case budget <= 8192:
		return string(kitreasoning.EffortMedium), true
	default:
		return string(kitreasoning.EffortHigh), true
	}
}

func shouldEnableParamOverrideAudit(paramOverride map[string]any) bool {
	if common.DebugEnabled {
		return true
	}
	if len(paramOverride) == 0 {
		return false
	}
	if operations, ok := tryParseOperations(paramOverride); ok {
		for _, operation := range operations {
			if shouldAuditParamPath(strings.TrimSpace(operation.Path)) ||
				shouldAuditParamPath(strings.TrimSpace(operation.From)) ||
				shouldAuditParamPath(strings.TrimSpace(operation.To)) {
				return true
			}
		}
		for key := range buildLegacyParamOverride(paramOverride) {
			if shouldAuditParamPath(strings.TrimSpace(key)) {
				return true
			}
		}
		return false
	}
	for key := range paramOverride {
		if shouldAuditParamPath(strings.TrimSpace(key)) {
			return true
		}
	}
	return false
}

func getParamOverrideAuditRecorder(context map[string]any) *paramOverrideAuditRecorder {
	if context == nil {
		return nil
	}
	recorder, _ := context[paramOverrideContextAuditRecorder].(*paramOverrideAuditRecorder)
	return recorder
}

func (r *paramOverrideAuditRecorder) recordOperation(mode, path, from, to string, value any) {
	if r == nil {
		return
	}
	line := buildParamOverrideAuditLine(mode, path, from, to, value)
	if line == "" {
		return
	}
	if lo.Contains(r.lines, line) {
		return
	}
	r.lines = append(r.lines, line)
}

func shouldAuditParamPath(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	if common.DebugEnabled {
		return true
	}
	for _, prefix := range paramOverrideSensitivePathPrefixes {
		if path == prefix || strings.HasPrefix(path, prefix+".") {
			return true
		}
	}
	return false
}

func shouldAuditOperation(mode, path, from, to string) bool {
	if common.DebugEnabled {
		return true
	}
	return slices.ContainsFunc([]string{path, from, to}, shouldAuditParamPath)
}

func formatParamOverrideAuditValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return "<empty>"
	case string:
		return typed
	default:
		return common.GetJsonString(typed)
	}
}

func buildParamOverrideAuditLine(mode, path, from, to string, value any) string {
	mode = strings.TrimSpace(mode)
	path = strings.TrimSpace(path)
	from = strings.TrimSpace(from)
	to = strings.TrimSpace(to)

	if !shouldAuditOperation(mode, path, from, to) {
		return ""
	}

	switch mode {
	case "set":
		if path == "" {
			return ""
		}
		return fmt.Sprintf("set %s = %s", path, formatParamOverrideAuditValue(value))
	case "delete":
		if path == "" {
			return ""
		}
		return fmt.Sprintf("delete %s", path)
	case "copy":
		if from == "" || to == "" {
			return ""
		}
		return fmt.Sprintf("copy %s -> %s", from, to)
	case "move":
		if from == "" || to == "" {
			return ""
		}
		return fmt.Sprintf("move %s -> %s", from, to)
	case "prepend":
		if path == "" {
			return ""
		}
		return fmt.Sprintf("prepend %s with %s", path, formatParamOverrideAuditValue(value))
	case "append":
		if path == "" {
			return ""
		}
		return fmt.Sprintf("append %s with %s", path, formatParamOverrideAuditValue(value))
	case "trim_prefix", "trim_suffix", "ensure_prefix", "ensure_suffix":
		if path == "" {
			return ""
		}
		return fmt.Sprintf("%s %s with %s", mode, path, formatParamOverrideAuditValue(value))
	case "trim_space", "to_lower", "to_upper":
		if path == "" {
			return ""
		}
		return fmt.Sprintf("%s %s", mode, path)
	case "replace", "regex_replace":
		if path == "" {
			return ""
		}
		return fmt.Sprintf("%s %s from %s to %s", mode, path, from, to)
	case "set_header":
		if path == "" {
			return ""
		}
		return fmt.Sprintf("set_header %s = %s", path, formatParamOverrideAuditValue(value))
	case "delete_header":
		if path == "" {
			return ""
		}
		return fmt.Sprintf("delete_header %s", path)
	case "copy_header", "move_header":
		if from == "" || to == "" {
			return ""
		}
		return fmt.Sprintf("%s %s -> %s", mode, from, to)
	case "pass_headers":
		return fmt.Sprintf("pass_headers %s", formatParamOverrideAuditValue(value))
	case "sync_fields":
		if from == "" || to == "" {
			return ""
		}
		return fmt.Sprintf("sync_fields %s -> %s", from, to)
	case "return_error":
		return fmt.Sprintf("return_error %s", formatParamOverrideAuditValue(value))
	default:
		if path == "" {
			return mode
		}
		return fmt.Sprintf("%s %s", mode, path)
	}
}

func getParamOverrideMap(info *RelayInfo) map[string]any {
	if info == nil || info.ChannelMeta == nil {
		return nil
	}
	return info.ChannelMeta.ParamOverride
}

func getHeaderOverrideMap(info *RelayInfo) map[string]any {
	if info == nil || info.ChannelMeta == nil {
		return nil
	}
	return info.ChannelMeta.HeadersOverride
}

func sanitizeHeaderOverrideMap(source map[string]any) map[string]any {
	if len(source) == 0 {
		return map[string]any{}
	}
	target := make(map[string]any, len(source))
	for key, value := range source {
		normalizedKey := normalizeHeaderContextKey(key)
		if normalizedKey == "" {
			continue
		}
		normalizedValue := strings.TrimSpace(fmt.Sprintf("%v", value))
		if normalizedValue == "" {
			if isHeaderPassthroughRuleKeyForOverride(normalizedKey) {
				target[normalizedKey] = ""
			}
			continue
		}
		target[normalizedKey] = normalizedValue
	}
	return target
}

func isHeaderPassthroughRuleKeyForOverride(key string) bool {
	key = strings.TrimSpace(strings.ToLower(key))
	if key == "" {
		return false
	}
	if key == "*" {
		return true
	}
	return strings.HasPrefix(key, "re:") || strings.HasPrefix(key, "regex:")
}

func GetEffectiveHeaderOverride(info *RelayInfo) map[string]any {
	if info == nil {
		return map[string]any{}
	}
	if info.UseRuntimeHeadersOverride {
		return sanitizeHeaderOverrideMap(info.RuntimeHeadersOverride)
	}
	return sanitizeHeaderOverrideMap(getHeaderOverrideMap(info))
}

func tryParseOperations(paramOverride map[string]any) ([]ParamOperation, bool) {
	// 检查是否包含 "operations" 字段
	opsValue, exists := paramOverride["operations"]
	if !exists {
		return nil, false
	}

	var opMaps []map[string]any
	switch ops := opsValue.(type) {
	case []any:
		opMaps = make([]map[string]any, 0, len(ops))
		for _, op := range ops {
			opMap, ok := op.(map[string]any)
			if !ok {
				return nil, false
			}
			opMaps = append(opMaps, opMap)
		}
	case []map[string]any:
		opMaps = ops
	default:
		return nil, false
	}

	operations := make([]ParamOperation, 0, len(opMaps))
	for _, opMap := range opMaps {
		operation := ParamOperation{}

		// 断言必要字段
		if path, ok := opMap["path"].(string); ok {
			operation.Path = path
		}
		if mode, ok := opMap["mode"].(string); ok {
			operation.Mode = mode
		} else {
			return nil, false // mode 是必需的
		}

		// 可选字段
		if value, exists := opMap["value"]; exists {
			operation.Value = value
		}
		if keepOrigin, ok := opMap["keep_origin"].(bool); ok {
			operation.KeepOrigin = keepOrigin
		}
		if recursive, ok := opMap["recursive"].(bool); ok {
			operation.Recursive = recursive
		}
		if from, ok := opMap["from"].(string); ok {
			operation.From = from
		}
		if to, ok := opMap["to"].(string); ok {
			operation.To = to
		}
		if logic, ok := opMap["logic"].(string); ok {
			operation.Logic = logic
		} else {
			operation.Logic = "OR" // 默认为OR
		}

		// 解析条件
		if conditions, exists := opMap["conditions"]; exists {
			parsedConditions, err := parseConditionOperations(conditions)
			if err != nil {
				return nil, false
			}
			operation.Conditions = append(operation.Conditions, parsedConditions...)
		}

		operations = append(operations, operation)
	}
	return operations, true
}

func checkConditions(data []byte, contextJSON string, conditions []ConditionOperation, logic string) (bool, error) {
	if len(conditions) == 0 {
		return true, nil // 没有条件，直接通过
	}
	results := make([]bool, len(conditions))
	for i, condition := range conditions {
		result, err := checkSingleCondition(data, contextJSON, condition)
		if err != nil {
			return false, err
		}
		results[i] = result
	}

	if strings.ToUpper(logic) == "AND" {
		return lo.EveryBy(results, func(item bool) bool { return item }), nil
	}
	return lo.SomeBy(results, func(item bool) bool { return item }), nil
}

func checkSingleCondition(data []byte, contextJSON string, condition ConditionOperation) (bool, error) {
	// 处理负数索引
	path := processNegativeIndex(data, condition.Path)
	value := gjson.GetBytes(data, path)
	if !value.Exists() && contextJSON != "" {
		value = gjson.Get(contextJSON, condition.Path)
	}
	if !value.Exists() {
		if condition.PassMissingKey {
			return true, nil
		}
		return false, nil
	}

	// 利用gjson的类型解析
	targetBytes, err := common.Marshal(condition.Value)
	if err != nil {
		return false, fmt.Errorf("failed to marshal condition value: %v", err)
	}
	targetValue := gjson.ParseBytes(targetBytes)

	result, err := compareGjsonValues(value, targetValue, strings.ToLower(condition.Mode))
	if err != nil {
		return false, fmt.Errorf("comparison failed for path %s: %v", condition.Path, err)
	}

	if condition.Invert {
		result = !result
	}
	return result, nil
}

func processNegativeIndex(data []byte, path string) string {
	matches := negativeIndexRegexp.FindAllStringSubmatch(path, -1)

	if len(matches) == 0 {
		return path
	}

	result := path
	for _, match := range matches {
		negIndex := match[1]
		index, _ := strconv.Atoi(negIndex)

		arrayPath := strings.Split(path, negIndex)[0]
		if strings.HasSuffix(arrayPath, ".") {
			arrayPath = arrayPath[:len(arrayPath)-1]
		}

		array := gjson.GetBytes(data, arrayPath)
		if array.IsArray() {
			length := len(array.Array())
			actualIndex := length + index
			if actualIndex >= 0 && actualIndex < length {
				result = strings.Replace(result, match[0], "."+strconv.Itoa(actualIndex), 1)
			}
		}
	}

	return result
}

// compareGjsonValues 直接比较两个gjson.Result，支持所有比较模式
func compareGjsonValues(jsonValue, targetValue gjson.Result, mode string) (bool, error) {
	switch mode {
	case "full":
		return compareEqual(jsonValue, targetValue)
	case "prefix":
		return strings.HasPrefix(jsonValue.String(), targetValue.String()), nil
	case "suffix":
		return strings.HasSuffix(jsonValue.String(), targetValue.String()), nil
	case "contains":
		return strings.Contains(jsonValue.String(), targetValue.String()), nil
	case "gt":
		return compareNumeric(jsonValue, targetValue, "gt")
	case "gte":
		return compareNumeric(jsonValue, targetValue, "gte")
	case "lt":
		return compareNumeric(jsonValue, targetValue, "lt")
	case "lte":
		return compareNumeric(jsonValue, targetValue, "lte")
	default:
		return false, fmt.Errorf("unsupported comparison mode: %s", mode)
	}
}

func compareEqual(jsonValue, targetValue gjson.Result) (bool, error) {
	// 对null值特殊处理：两个都是null返回true，一个是null另一个不是返回false
	if jsonValue.Type == gjson.Null || targetValue.Type == gjson.Null {
		return jsonValue.Type == gjson.Null && targetValue.Type == gjson.Null, nil
	}

	// 对布尔值特殊处理
	if (jsonValue.Type == gjson.True || jsonValue.Type == gjson.False) &&
		(targetValue.Type == gjson.True || targetValue.Type == gjson.False) {
		return jsonValue.Bool() == targetValue.Bool(), nil
	}

	// 如果类型不同，报错
	if jsonValue.Type != targetValue.Type {
		return false, fmt.Errorf("compare for different types, got %v and %v", jsonValue.Type, targetValue.Type)
	}

	switch jsonValue.Type {
	case gjson.True, gjson.False:
		return jsonValue.Bool() == targetValue.Bool(), nil
	case gjson.Number:
		return jsonValue.Num == targetValue.Num, nil
	case gjson.String:
		return jsonValue.String() == targetValue.String(), nil
	default:
		return jsonValue.String() == targetValue.String(), nil
	}
}

func compareNumeric(jsonValue, targetValue gjson.Result, operator string) (bool, error) {
	// 只有数字类型才支持数值比较
	if jsonValue.Type != gjson.Number || targetValue.Type != gjson.Number {
		return false, fmt.Errorf("numeric comparison requires both values to be numbers, got %v and %v", jsonValue.Type, targetValue.Type)
	}

	jsonNum := jsonValue.Num
	targetNum := targetValue.Num

	switch operator {
	case "gt":
		return jsonNum > targetNum, nil
	case "gte":
		return jsonNum >= targetNum, nil
	case "lt":
		return jsonNum < targetNum, nil
	case "lte":
		return jsonNum <= targetNum, nil
	default:
		return false, fmt.Errorf("unsupported numeric operator: %s", operator)
	}
}

// applyOperationsLegacy 原参数覆盖方法。
//
// 旧实现把整个 jsonData unmarshal 成 map[string]interface{} 再 marshal 回来，
// 对包含大 base64 字段（如 Gemini inlineData.data）的请求会放大数倍内存
// （interface 装箱、map bucket、再次 marshal）。
// 这里改成在 []byte 上直接调用 sjson.SetBytes，按顶层 key 逐个写入，
// 不再把 payload 解码到 map[string]interface{}。
//
// 语义保持：每个 paramOverride 顶层 key 视为字面 key（不解析点号路径），
// 与旧的 reqMap[key] = value 一致。包含 `.` `*` `?` `\` 的 key 会被转义，
// 防止被 sjson 当作嵌套路径或通配符。
func applyOperationsLegacy(jsonData []byte, paramOverride map[string]any, auditRecorder *paramOverrideAuditRecorder) ([]byte, error) {
	if len(paramOverride) == 0 {
		return jsonData, nil
	}

	result := jsonData
	for key, value := range paramOverride {
		escaped := escapeSjsonLiteralKey(key)
		next, err := sjson.SetBytes(result, escaped, value)
		if err != nil {
			return nil, err
		}
		result = next
		auditRecorder.recordOperation("set", key, "", "", value)
	}

	return result, nil
}

// escapeSjsonLiteralKey 把可能被 sjson 误判为路径或通配符的字符转义，
// 用于把字面 key 安全地传给 sjson.SetBytes / sjson.DeleteBytes。
func escapeSjsonLiteralKey(key string) string {
	if !strings.ContainsAny(key, ".*?\\") {
		return key
	}
	var sb strings.Builder
	sb.Grow(len(key) + 4)
	for i := 0; i < len(key); i++ {
		c := key[i]
		switch c {
		case '.', '*', '?', '\\':
			sb.WriteByte('\\')
		}
		sb.WriteByte(c)
	}
	return sb.String()
}

// applyOperations 在 []byte 上原地应用所有 param override 操作。
//
// 旧实现走 string-based gjson/sjson，在 ApplyParamOverride 入口会做
// string(jsonData) 与最终 []byte(result) 各一次整包拷贝，对大 base64
// payload 来说每次重试都额外多花 2 倍 body 体积的临时内存。
// 这里改成全程在 []byte 上工作，sjson.SetBytes / gjson.GetBytes 都是
// 直接读写 []byte，每个操作只会产生一份新 buffer。
func applyOperations(jsonData []byte, operations []ParamOperation, conditionContext map[string]any) ([]byte, error) {
	context := ensureContextMap(conditionContext)
	auditRecorder := getParamOverrideAuditRecorder(context)
	contextJSON, err := marshalContextJSON(context)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal condition context: %v", err)
	}

	result := jsonData
	for _, op := range operations {
		// 检查条件是否满足
		ok, err := checkConditions(result, contextJSON, op.Conditions, op.Logic)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue // 条件不满足，跳过当前操作
		}
		// 处理路径中的负数索引
		opPath := processNegativeIndex(result, op.Path)
		var opPaths []string
		if isPathBasedOperation(op.Mode) {
			if op.Mode == "delete" && (op.Recursive || strings.HasPrefix(op.Path, "**.") || strings.HasPrefix(op.Path, "**")) {
				opPaths = []string{op.Path}
			} else {
				opPaths, err = resolveOperationPaths(result, opPath)
				if err != nil {
					return nil, err
				}
				if len(opPaths) == 0 {
					continue
				}
			}
		}

		switch op.Mode {
		case "delete":
			if op.Recursive || strings.HasPrefix(op.Path, "**.") || strings.HasPrefix(op.Path, "**") {
				targetKey := strings.TrimPrefix(op.Path, "**.")
				targetKey = strings.TrimPrefix(targetKey, "**")
				targetKey = strings.TrimSpace(targetKey)
				if targetKey != "" {
					result, err = deleteKeyRecursively(result, targetKey)
					if err == nil {
						auditRecorder.recordOperation("delete", op.Path, "", "", nil)
					}
					break
				}
			}
			for _, path := range opPaths {
				result, err = deleteValue(result, path)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("delete", path, "", "", nil)
			}
		case "set":
			for _, path := range opPaths {
				if op.KeepOrigin && gjson.GetBytes(result, path).Exists() {
					continue
				}
				result, err = sjson.SetBytes(result, path, op.Value)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("set", path, "", "", op.Value)
			}
		case "move":
			opFrom := processNegativeIndex(result, op.From)
			opTo := processNegativeIndex(result, op.To)
			result, err = moveValue(result, opFrom, opTo)
			if err == nil {
				auditRecorder.recordOperation("move", "", opFrom, opTo, nil)
			}
		case "copy":
			if op.From == "" || op.To == "" {
				return nil, fmt.Errorf("copy from/to is required")
			}
			opFrom := processNegativeIndex(result, op.From)
			opTo := processNegativeIndex(result, op.To)
			result, err = copyValue(result, opFrom, opTo)
			if err == nil {
				auditRecorder.recordOperation("copy", "", opFrom, opTo, nil)
			}
		case "prepend":
			for _, path := range opPaths {
				result, err = modifyValue(result, path, op.Value, op.KeepOrigin, true)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("prepend", path, "", "", op.Value)
			}
		case "append":
			for _, path := range opPaths {
				result, err = modifyValue(result, path, op.Value, op.KeepOrigin, false)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("append", path, "", "", op.Value)
			}
		case "trim_prefix":
			for _, path := range opPaths {
				result, err = trimStringValue(result, path, op.Value, true)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("trim_prefix", path, "", "", op.Value)
			}
		case "trim_suffix":
			for _, path := range opPaths {
				result, err = trimStringValue(result, path, op.Value, false)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("trim_suffix", path, "", "", op.Value)
			}
		case "ensure_prefix":
			for _, path := range opPaths {
				result, err = ensureStringAffix(result, path, op.Value, true)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("ensure_prefix", path, "", "", op.Value)
			}
		case "ensure_suffix":
			for _, path := range opPaths {
				result, err = ensureStringAffix(result, path, op.Value, false)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("ensure_suffix", path, "", "", op.Value)
			}
		case "trim_space":
			for _, path := range opPaths {
				result, err = transformStringValue(result, path, strings.TrimSpace)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("trim_space", path, "", "", nil)
			}
		case "to_lower":
			for _, path := range opPaths {
				result, err = transformStringValue(result, path, strings.ToLower)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("to_lower", path, "", "", nil)
			}
		case "to_upper":
			for _, path := range opPaths {
				result, err = transformStringValue(result, path, strings.ToUpper)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("to_upper", path, "", "", nil)
			}
		case "replace":
			for _, path := range opPaths {
				result, err = replaceStringValue(result, path, op.From, op.To)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("replace", path, op.From, op.To, nil)
			}
		case "regex_replace":
			for _, path := range opPaths {
				result, err = regexReplaceStringValue(result, path, op.From, op.To)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("regex_replace", path, op.From, op.To, nil)
			}
		case "return_error":
			auditRecorder.recordOperation("return_error", op.Path, "", "", op.Value)
			returnErr, parseErr := parseParamOverrideReturnError(op.Value)
			if parseErr != nil {
				return nil, parseErr
			}
			return nil, returnErr
		case "prune_objects":
			for _, path := range opPaths {
				result, err = pruneObjects(result, path, contextJSON, op.Value)
				if err != nil {
					break
				}
			}
		case "ensure_tool_ids", "fix_tool_ids":
			for _, path := range opPaths {
				result, err = ensureToolIDs(result, path)
				if err != nil {
					break
				}
				auditRecorder.recordOperation("ensure_tool_ids", path, "", "", nil)
			}
		case "set_header":
			err = setHeaderOverrideInContext(context, op.Path, op.Value, op.KeepOrigin)
			if err == nil {
				auditRecorder.recordOperation("set_header", op.Path, "", "", op.Value)
				contextJSON, err = marshalContextJSON(context)
			}
		case "delete_header":
			err = deleteHeaderOverrideInContext(context, op.Path)
			if err == nil {
				auditRecorder.recordOperation("delete_header", op.Path, "", "", nil)
				contextJSON, err = marshalContextJSON(context)
			}
		case "copy_header":
			sourceHeader := strings.TrimSpace(op.From)
			targetHeader := strings.TrimSpace(op.To)
			if sourceHeader == "" {
				sourceHeader = strings.TrimSpace(op.Path)
			}
			if targetHeader == "" {
				targetHeader = strings.TrimSpace(op.Path)
			}
			err = copyHeaderInContext(context, sourceHeader, targetHeader, op.KeepOrigin)
			if errors.Is(err, errSourceHeaderNotFound) {
				err = nil
			}
			if err == nil {
				auditRecorder.recordOperation("copy_header", "", sourceHeader, targetHeader, nil)
				contextJSON, err = marshalContextJSON(context)
			}
		case "move_header":
			sourceHeader := strings.TrimSpace(op.From)
			targetHeader := strings.TrimSpace(op.To)
			if sourceHeader == "" {
				sourceHeader = strings.TrimSpace(op.Path)
			}
			if targetHeader == "" {
				targetHeader = strings.TrimSpace(op.Path)
			}
			err = moveHeaderInContext(context, sourceHeader, targetHeader, op.KeepOrigin)
			if errors.Is(err, errSourceHeaderNotFound) {
				err = nil
			}
			if err == nil {
				auditRecorder.recordOperation("move_header", "", sourceHeader, targetHeader, nil)
				contextJSON, err = marshalContextJSON(context)
			}
		case "pass_headers":
			headerNames, parseErr := parseHeaderPassThroughNames(op.Value)
			if parseErr != nil {
				return nil, parseErr
			}
			for _, headerName := range headerNames {
				if err = copyHeaderInContext(context, headerName, headerName, op.KeepOrigin); err != nil {
					if errors.Is(err, errSourceHeaderNotFound) {
						err = nil
						continue
					}
					break
				}
			}
			if err == nil {
				auditRecorder.recordOperation("pass_headers", "", "", "", headerNames)
				contextJSON, err = marshalContextJSON(context)
			}
		case "sync_fields":
			result, err = syncFieldsBetweenTargets(result, context, op.From, op.To)
			if err == nil {
				auditRecorder.recordOperation("sync_fields", "", op.From, op.To, nil)
				contextJSON, err = marshalContextJSON(context)
			}
		default:
			return nil, fmt.Errorf("unknown operation: %s", op.Mode)
		}
		if err != nil {
			return nil, fmt.Errorf("operation %s failed: %w", op.Mode, err)
		}
	}
	return result, nil
}

func parseParamOverrideReturnError(value any) (*ParamOverrideReturnError, error) {
	result := &ParamOverrideReturnError{
		StatusCode: http.StatusBadRequest,
		Code:       string(types.ErrorCodeInvalidRequest),
		Type:       "invalid_request_error",
		SkipRetry:  true,
	}

	switch raw := value.(type) {
	case nil:
		return nil, fmt.Errorf("return_error value is required")
	case string:
		result.Message = strings.TrimSpace(raw)
	case map[string]any:
		if message, ok := raw["message"].(string); ok {
			result.Message = strings.TrimSpace(message)
		}
		if result.Message == "" {
			if message, ok := raw["msg"].(string); ok {
				result.Message = strings.TrimSpace(message)
			}
		}

		if code, exists := raw["code"]; exists {
			codeStr := strings.TrimSpace(fmt.Sprintf("%v", code))
			if codeStr != "" {
				result.Code = codeStr
			}
		}
		if errType, ok := raw["type"].(string); ok {
			errType = strings.TrimSpace(errType)
			if errType != "" {
				result.Type = errType
			}
		}
		if skipRetry, ok := raw["skip_retry"].(bool); ok {
			result.SkipRetry = skipRetry
		}

		if statusCodeRaw, exists := raw["status_code"]; exists {
			statusCode, ok := parseOverrideInt(statusCodeRaw)
			if !ok {
				return nil, fmt.Errorf("return_error status_code must be an integer")
			}
			result.StatusCode = statusCode
		} else if statusRaw, exists := raw["status"]; exists {
			statusCode, ok := parseOverrideInt(statusRaw)
			if !ok {
				return nil, fmt.Errorf("return_error status must be an integer")
			}
			result.StatusCode = statusCode
		}
	default:
		return nil, fmt.Errorf("return_error value must be string or object")
	}

	if result.Message == "" {
		return nil, fmt.Errorf("return_error message is required")
	}
	if result.StatusCode < http.StatusContinue || result.StatusCode > http.StatusNetworkAuthenticationRequired {
		return nil, fmt.Errorf("return_error status code out of range: %d", result.StatusCode)
	}

	return result, nil
}

func parseOverrideInt(v any) (int, bool) {
	switch value := v.(type) {
	case int:
		return value, true
	case float64:
		if value != float64(int(value)) {
			return 0, false
		}
		return int(value), true
	default:
		return 0, false
	}
}

func ensureContextMap(conditionContext map[string]any) map[string]any {
	if conditionContext != nil {
		return conditionContext
	}
	return make(map[string]any)
}

func marshalContextJSON(context map[string]any) (string, error) {
	if context == nil || len(context) == 0 {
		return "", nil
	}
	ctxBytes, err := common.Marshal(context)
	if err != nil {
		return "", err
	}
	return string(ctxBytes), nil
}

func setHeaderOverrideInContext(context map[string]any, headerName string, value any, keepOrigin bool) error {
	headerName = normalizeHeaderContextKey(headerName)
	if headerName == "" {
		return fmt.Errorf("header name is required")
	}

	rawHeaders := ensureMapKeyInContext(context, paramOverrideContextHeaderOverride)
	if keepOrigin {
		if existing, ok := rawHeaders[headerName]; ok {
			existingValue := strings.TrimSpace(fmt.Sprintf("%v", existing))
			if existingValue != "" {
				return nil
			}
		}
	}

	headerValue, hasValue, err := resolveHeaderOverrideValue(context, headerName, value)
	if err != nil {
		return err
	}
	if !hasValue {
		delete(rawHeaders, headerName)
		return nil
	}

	rawHeaders[headerName] = headerValue
	return nil
}

func resolveHeaderOverrideValue(context map[string]any, headerName string, value any) (string, bool, error) {
	if value == nil {
		return "", false, fmt.Errorf("header value is required")
	}

	if mapping, ok := value.(map[string]any); ok {
		return resolveHeaderOverrideValueByMapping(context, headerName, mapping)
	}
	if mapping, ok := value.(map[string]string); ok {
		converted := make(map[string]any, len(mapping))
		for key, item := range mapping {
			converted[key] = item
		}
		return resolveHeaderOverrideValueByMapping(context, headerName, converted)
	}

	headerValue := strings.TrimSpace(fmt.Sprintf("%v", value))
	if headerValue == "" {
		return "", false, nil
	}
	return headerValue, true, nil
}

func resolveHeaderOverrideValueByMapping(context map[string]any, headerName string, mapping map[string]any) (string, bool, error) {
	if len(mapping) == 0 {
		return "", false, fmt.Errorf("header value mapping cannot be empty")
	}

	appendTokens, err := parseHeaderAppendTokens(mapping)
	if err != nil {
		return "", false, err
	}
	keepOnlyDeclared := parseHeaderKeepOnlyDeclared(mapping)

	sourceValue, exists := getHeaderValueFromContext(context, headerName)
	sourceTokens := make([]string, 0)
	if exists {
		sourceTokens = splitHeaderListValue(sourceValue)
	}

	wildcardValue, hasWildcard := mapping["*"]
	resultTokens := make([]string, 0, len(sourceTokens)+len(appendTokens))
	for _, token := range sourceTokens {
		replacementRaw, hasReplacement := mapping[token]
		if !hasReplacement && hasWildcard && !keepOnlyDeclared {
			replacementRaw = wildcardValue
			hasReplacement = true
		}
		if !hasReplacement {
			if keepOnlyDeclared {
				continue
			}
			resultTokens = append(resultTokens, token)
			continue
		}
		replacementTokens, err := parseHeaderReplacementTokens(replacementRaw)
		if err != nil {
			return "", false, err
		}
		resultTokens = append(resultTokens, replacementTokens...)
	}

	resultTokens = append(resultTokens, appendTokens...)
	resultTokens = lo.Uniq(resultTokens)
	if len(resultTokens) == 0 {
		return "", false, nil
	}
	return strings.Join(resultTokens, ","), true, nil
}

func parseHeaderAppendTokens(mapping map[string]any) ([]string, error) {
	appendRaw, ok := mapping["$append"]
	if !ok {
		return nil, nil
	}
	return parseHeaderReplacementTokens(appendRaw)
}

func parseHeaderKeepOnlyDeclared(mapping map[string]any) bool {
	keepOnlyDeclaredRaw, ok := mapping["$keep_only_declared"]
	if !ok {
		return false
	}
	keepOnlyDeclared, ok := keepOnlyDeclaredRaw.(bool)
	if !ok {
		return false
	}
	return keepOnlyDeclared
}

func parseHeaderReplacementTokens(value any) ([]string, error) {
	switch raw := value.(type) {
	case nil:
		return nil, nil
	case string:
		return splitHeaderListValue(raw), nil
	case []string:
		tokens := make([]string, 0, len(raw))
		for _, item := range raw {
			tokens = append(tokens, splitHeaderListValue(item)...)
		}
		return lo.Uniq(tokens), nil
	case []any:
		tokens := make([]string, 0, len(raw))
		for _, item := range raw {
			itemTokens, err := parseHeaderReplacementTokens(item)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, itemTokens...)
		}
		return lo.Uniq(tokens), nil
	case map[string]any, map[string]string:
		return nil, fmt.Errorf("header replacement value must be string, array or null")
	default:
		token := strings.TrimSpace(fmt.Sprintf("%v", raw))
		if token == "" {
			return nil, nil
		}
		return []string{token}, nil
	}
}

func splitHeaderListValue(raw string) []string {
	items := strings.Split(raw, ",")
	return lo.FilterMap(items, func(item string, _ int) (string, bool) {
		token := strings.TrimSpace(item)
		if token == "" {
			return "", false
		}
		return token, true
	})
}

func copyHeaderInContext(context map[string]any, fromHeader, toHeader string, keepOrigin bool) error {
	fromHeader = normalizeHeaderContextKey(fromHeader)
	toHeader = normalizeHeaderContextKey(toHeader)
	if fromHeader == "" || toHeader == "" {
		return fmt.Errorf("copy_header from/to is required")
	}
	value, exists := getHeaderValueFromContext(context, fromHeader)
	if !exists {
		return fmt.Errorf("%w: %s", errSourceHeaderNotFound, fromHeader)
	}
	return setHeaderOverrideInContext(context, toHeader, value, keepOrigin)
}

func moveHeaderInContext(context map[string]any, fromHeader, toHeader string, keepOrigin bool) error {
	fromHeader = normalizeHeaderContextKey(fromHeader)
	toHeader = normalizeHeaderContextKey(toHeader)
	if fromHeader == "" || toHeader == "" {
		return fmt.Errorf("move_header from/to is required")
	}
	if err := copyHeaderInContext(context, fromHeader, toHeader, keepOrigin); err != nil {
		return err
	}
	if strings.EqualFold(fromHeader, toHeader) {
		return nil
	}
	return deleteHeaderOverrideInContext(context, fromHeader)
}

func deleteHeaderOverrideInContext(context map[string]any, headerName string) error {
	headerName = normalizeHeaderContextKey(headerName)
	if headerName == "" {
		return fmt.Errorf("header name is required")
	}
	rawHeaders := ensureMapKeyInContext(context, paramOverrideContextHeaderOverride)
	delete(rawHeaders, headerName)
	return nil
}

func parseHeaderPassThroughNames(value any) ([]string, error) {
	normalizeNames := func(values []string) []string {
		names := lo.FilterMap(values, func(item string, _ int) (string, bool) {
			headerName := normalizeHeaderContextKey(item)
			if headerName == "" {
				return "", false
			}
			return headerName, true
		})
		return lo.Uniq(names)
	}

	switch raw := value.(type) {
	case nil:
		return nil, fmt.Errorf("pass_headers value is required")
	case string:
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, fmt.Errorf("pass_headers value is required")
		}
		if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
			var parsed any
			if err := common.UnmarshalJsonStr(trimmed, &parsed); err == nil {
				return parseHeaderPassThroughNames(parsed)
			}
		}
		names := normalizeNames(strings.Split(trimmed, ","))
		if len(names) == 0 {
			return nil, fmt.Errorf("pass_headers value is invalid")
		}
		return names, nil
	case []any:
		names := lo.FilterMap(raw, func(item any, _ int) (string, bool) {
			headerName := normalizeHeaderContextKey(fmt.Sprintf("%v", item))
			if headerName == "" {
				return "", false
			}
			return headerName, true
		})
		names = lo.Uniq(names)
		if len(names) == 0 {
			return nil, fmt.Errorf("pass_headers value is invalid")
		}
		return names, nil
	case []string:
		names := lo.FilterMap(raw, func(item string, _ int) (string, bool) {
			headerName := normalizeHeaderContextKey(item)
			if headerName == "" {
				return "", false
			}
			return headerName, true
		})
		names = lo.Uniq(names)
		if len(names) == 0 {
			return nil, fmt.Errorf("pass_headers value is invalid")
		}
		return names, nil
	case map[string]any:
		candidates := make([]string, 0, 8)
		if headersRaw, ok := raw["headers"]; ok {
			names, err := parseHeaderPassThroughNames(headersRaw)
			if err == nil {
				candidates = append(candidates, names...)
			}
		}
		if namesRaw, ok := raw["names"]; ok {
			names, err := parseHeaderPassThroughNames(namesRaw)
			if err == nil {
				candidates = append(candidates, names...)
			}
		}
		if headerRaw, ok := raw["header"]; ok {
			names, err := parseHeaderPassThroughNames(headerRaw)
			if err == nil {
				candidates = append(candidates, names...)
			}
		}
		names := normalizeNames(candidates)
		if len(names) == 0 {
			return nil, fmt.Errorf("pass_headers value is invalid")
		}
		return names, nil
	default:
		return nil, fmt.Errorf("pass_headers value must be string, array or object")
	}
}

type syncTarget struct {
	kind string
	key  string
}

func parseSyncTarget(spec string) (syncTarget, error) {
	raw := strings.TrimSpace(spec)
	if raw == "" {
		return syncTarget{}, fmt.Errorf("sync_fields target is required")
	}

	before, after, ok := strings.Cut(raw, ":")
	if !ok {
		// Backward compatibility: treat bare value as JSON path.
		return syncTarget{
			kind: "json",
			key:  raw,
		}, nil
	}

	kind := strings.ToLower(strings.TrimSpace(before))
	key := strings.TrimSpace(after)
	if key == "" {
		return syncTarget{}, fmt.Errorf("sync_fields target key is required: %s", raw)
	}

	switch kind {
	case "json", "body":
		return syncTarget{
			kind: "json",
			key:  key,
		}, nil
	case "header":
		return syncTarget{
			kind: "header",
			key:  key,
		}, nil
	default:
		return syncTarget{}, fmt.Errorf("sync_fields target prefix is invalid: %s", raw)
	}
}

func readSyncTargetValue(data []byte, context map[string]any, target syncTarget) (any, bool, error) {
	switch target.kind {
	case "json":
		path := processNegativeIndex(data, target.key)
		value := gjson.GetBytes(data, path)
		if !value.Exists() || value.Type == gjson.Null {
			return nil, false, nil
		}
		if value.Type == gjson.String && strings.TrimSpace(value.String()) == "" {
			return nil, false, nil
		}
		return value.Value(), true, nil
	case "header":
		value, ok := getHeaderValueFromContext(context, target.key)
		if !ok || strings.TrimSpace(value) == "" {
			return nil, false, nil
		}
		return value, true, nil
	default:
		return nil, false, fmt.Errorf("unsupported sync_fields target kind: %s", target.kind)
	}
}

func writeSyncTargetValue(data []byte, context map[string]any, target syncTarget, value any) ([]byte, error) {
	switch target.kind {
	case "json":
		path := processNegativeIndex(data, target.key)
		nextJSON, err := sjson.SetBytes(data, path, value)
		if err != nil {
			return nil, err
		}
		return nextJSON, nil
	case "header":
		if err := setHeaderOverrideInContext(context, target.key, value, false); err != nil {
			return nil, err
		}
		return data, nil
	default:
		return nil, fmt.Errorf("unsupported sync_fields target kind: %s", target.kind)
	}
}

func syncFieldsBetweenTargets(data []byte, context map[string]any, fromSpec string, toSpec string) ([]byte, error) {
	fromTarget, err := parseSyncTarget(fromSpec)
	if err != nil {
		return nil, err
	}
	toTarget, err := parseSyncTarget(toSpec)
	if err != nil {
		return nil, err
	}

	fromValue, fromExists, err := readSyncTargetValue(data, context, fromTarget)
	if err != nil {
		return nil, err
	}
	toValue, toExists, err := readSyncTargetValue(data, context, toTarget)
	if err != nil {
		return nil, err
	}

	// If one side exists and the other side is missing, sync the missing side.
	if fromExists && !toExists {
		return writeSyncTargetValue(data, context, toTarget, fromValue)
	}
	if toExists && !fromExists {
		return writeSyncTargetValue(data, context, fromTarget, toValue)
	}
	return data, nil
}

func ensureMapKeyInContext(context map[string]any, key string) map[string]any {
	if context == nil {
		return map[string]any{}
	}
	if existing, ok := context[key]; ok {
		if mapVal, ok := existing.(map[string]any); ok {
			return mapVal
		}
	}
	result := make(map[string]any)
	context[key] = result
	return result
}

func getHeaderValueFromContext(context map[string]any, headerName string) (string, bool) {
	headerName = normalizeHeaderContextKey(headerName)
	if headerName == "" {
		return "", false
	}
	for _, key := range []string{paramOverrideContextHeaderOverride, paramOverrideContextRequestHeaders} {
		source := ensureMapKeyInContext(context, key)
		raw, ok := source[headerName]
		if !ok {
			continue
		}
		value := strings.TrimSpace(fmt.Sprintf("%v", raw))
		if value != "" {
			return value, true
		}
	}
	return "", false
}

func normalizeHeaderContextKey(key string) string {
	return strings.TrimSpace(strings.ToLower(key))
}

func buildRequestHeadersContext(headers map[string]string) map[string]any {
	if len(headers) == 0 {
		return map[string]any{}
	}
	entries := lo.Entries(headers)
	normalizedEntries := lo.FilterMap(entries, func(item lo.Entry[string, string], _ int) (lo.Entry[string, string], bool) {
		normalized := normalizeHeaderContextKey(item.Key)
		value := strings.TrimSpace(item.Value)
		if normalized == "" || value == "" {
			return lo.Entry[string, string]{}, false
		}
		return lo.Entry[string, string]{Key: normalized, Value: value}, true
	})
	return lo.SliceToMap(normalizedEntries, func(item lo.Entry[string, string]) (string, any) {
		return item.Key, item.Value
	})
}

func syncRuntimeHeaderOverrideFromContext(info *RelayInfo, context map[string]any) {
	if info == nil || context == nil {
		return
	}
	raw, exists := context[paramOverrideContextHeaderOverride]
	if !exists {
		return
	}
	rawMap, ok := raw.(map[string]any)
	if !ok {
		return
	}
	info.RuntimeHeadersOverride = sanitizeHeaderOverrideMap(rawMap)
	info.UseRuntimeHeadersOverride = true
}

func moveValue(data []byte, fromPath, toPath string) ([]byte, error) {
	sourceValue := gjson.GetBytes(data, fromPath)
	if !sourceValue.Exists() {
		return data, fmt.Errorf("source path does not exist: %s", fromPath)
	}
	result, err := sjson.SetBytes(data, toPath, sourceValue.Value())
	if err != nil {
		return nil, err
	}
	return sjson.DeleteBytes(result, fromPath)
}

func copyValue(data []byte, fromPath, toPath string) ([]byte, error) {
	sourceValue := gjson.GetBytes(data, fromPath)
	if !sourceValue.Exists() {
		return data, fmt.Errorf("source path does not exist: %s", fromPath)
	}
	return sjson.SetBytes(data, toPath, sourceValue.Value())
}

func isPathBasedOperation(mode string) bool {
	switch mode {
	case "delete", "set", "prepend", "append", "trim_prefix", "trim_suffix", "ensure_prefix", "ensure_suffix", "trim_space", "to_lower", "to_upper", "replace", "regex_replace", "prune_objects", "ensure_tool_ids", "fix_tool_ids":
		return true
	default:
		return false
	}
}

func resolveOperationPaths(data []byte, path string) ([]string, error) {
	if !strings.Contains(path, "*") {
		return []string{path}, nil
	}
	return expandWildcardPaths(data, path)
}

func expandWildcardPaths(data []byte, path string) ([]string, error) {
	var root any
	if err := common.Unmarshal(data, &root); err != nil {
		return nil, err
	}

	segments := strings.Split(path, ".")
	paths := collectWildcardPaths(root, segments, nil)
	return lo.Uniq(paths), nil
}

func collectWildcardPaths(node any, segments []string, prefix []string) []string {
	if len(segments) == 0 {
		return []string{strings.Join(prefix, ".")}
	}

	segment := strings.TrimSpace(segments[0])
	if segment == "" {
		return nil
	}
	isLast := len(segments) == 1

	if segment == "*" {
		switch typed := node.(type) {
		case map[string]any:
			keys := lo.Keys(typed)
			sort.Strings(keys)
			return lo.FlatMap(keys, func(key string, _ int) []string {
				return collectWildcardPaths(typed[key], segments[1:], append(prefix, key))
			})
		case []any:
			return lo.FlatMap(lo.Range(len(typed)), func(index int, _ int) []string {
				return collectWildcardPaths(typed[index], segments[1:], append(prefix, strconv.Itoa(index)))
			})
		default:
			return nil
		}
	}

	switch typed := node.(type) {
	case map[string]any:
		if isLast {
			return []string{strings.Join(append(prefix, segment), ".")}
		}
		next, exists := typed[segment]
		if !exists {
			return nil
		}
		return collectWildcardPaths(next, segments[1:], append(prefix, segment))
	case []any:
		index, err := strconv.Atoi(segment)
		if err != nil || index < 0 || index >= len(typed) {
			return nil
		}
		if isLast {
			return []string{strings.Join(append(prefix, segment), ".")}
		}
		return collectWildcardPaths(typed[index], segments[1:], append(prefix, segment))
	default:
		return nil
	}
}

func deleteValue(data []byte, path string) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		return data, nil
	}
	return sjson.DeleteBytes(data, path)
}

func deleteKeyRecursively(data []byte, targetKey string) ([]byte, error) {
	if len(data) == 0 || targetKey == "" {
		return data, nil
	}
	var root any
	if err := common.Unmarshal(data, &root); err != nil {
		return data, err
	}
	cleaned, modified := removeKeyInJSONNode(root, targetKey)
	if !modified {
		return data, nil
	}
	return common.Marshal(cleaned)
}

func removeKeyInJSONNode(node any, targetKey string) (any, bool) {
	modified := false
	switch val := node.(type) {
	case map[string]any:
		if _, exists := val[targetKey]; exists {
			delete(val, targetKey)
			modified = true
		}
		for k, child := range val {
			cleaned, m := removeKeyInJSONNode(child, targetKey)
			if m {
				val[k] = cleaned
				modified = true
			}
		}
		return val, modified
	case []any:
		for i, item := range val {
			cleaned, m := removeKeyInJSONNode(item, targetKey)
			if m {
				val[i] = cleaned
				modified = true
			}
		}
		return val, modified
	default:
		return node, false
	}
}

func modifyValue(data []byte, path string, value any, keepOrigin, isPrepend bool) ([]byte, error) {
	current := gjson.GetBytes(data, path)
	switch {
	case current.IsArray():
		return modifyArray(data, path, value, isPrepend)
	case current.Type == gjson.String:
		return modifyString(data, path, value, isPrepend)
	case current.Type == gjson.JSON:
		return mergeObjects(data, path, value, keepOrigin)
	}
	return data, fmt.Errorf("operation not supported for type: %v", current.Type)
}

func modifyArray(data []byte, path string, value any, isPrepend bool) ([]byte, error) {
	current := gjson.GetBytes(data, path)
	var newArray []any
	// 添加新值
	addValue := func() {
		if arr, ok := value.([]any); ok {
			newArray = append(newArray, arr...)
		} else {
			newArray = append(newArray, value)
		}
	}
	// 添加原值
	addOriginal := func() {
		current.ForEach(func(_, val gjson.Result) bool {
			newArray = append(newArray, val.Value())
			return true
		})
	}
	if isPrepend {
		addValue()
		addOriginal()
	} else {
		addOriginal()
		addValue()
	}
	return sjson.SetBytes(data, path, newArray)
}

func modifyString(data []byte, path string, value any, isPrepend bool) ([]byte, error) {
	current := gjson.GetBytes(data, path)
	valueStr := fmt.Sprintf("%v", value)
	var newStr string
	if isPrepend {
		newStr = valueStr + current.String()
	} else {
		newStr = current.String() + valueStr
	}
	return sjson.SetBytes(data, path, newStr)
}

func trimStringValue(data []byte, path string, value any, isPrefix bool) ([]byte, error) {
	current := gjson.GetBytes(data, path)
	if current.Type != gjson.String {
		return data, fmt.Errorf("operation not supported for type: %v", current.Type)
	}

	if value == nil {
		return data, fmt.Errorf("trim value is required")
	}
	valueStr := fmt.Sprintf("%v", value)

	var newStr string
	if isPrefix {
		newStr = strings.TrimPrefix(current.String(), valueStr)
	} else {
		newStr = strings.TrimSuffix(current.String(), valueStr)
	}
	return sjson.SetBytes(data, path, newStr)
}

func ensureStringAffix(data []byte, path string, value any, isPrefix bool) ([]byte, error) {
	current := gjson.GetBytes(data, path)
	if current.Type != gjson.String {
		return data, fmt.Errorf("operation not supported for type: %v", current.Type)
	}

	if value == nil {
		return data, fmt.Errorf("ensure value is required")
	}
	valueStr := fmt.Sprintf("%v", value)
	if valueStr == "" {
		return data, fmt.Errorf("ensure value is required")
	}

	currentStr := current.String()
	if isPrefix {
		if strings.HasPrefix(currentStr, valueStr) {
			return data, nil
		}
		return sjson.SetBytes(data, path, valueStr+currentStr)
	}

	if strings.HasSuffix(currentStr, valueStr) {
		return data, nil
	}
	return sjson.SetBytes(data, path, currentStr+valueStr)
}

func transformStringValue(data []byte, path string, transform func(string) string) ([]byte, error) {
	current := gjson.GetBytes(data, path)
	if current.Type != gjson.String {
		return data, fmt.Errorf("operation not supported for type: %v", current.Type)
	}
	return sjson.SetBytes(data, path, transform(current.String()))
}

func replaceStringValue(data []byte, path, from, to string) ([]byte, error) {
	current := gjson.GetBytes(data, path)
	if current.Type != gjson.String {
		return data, fmt.Errorf("operation not supported for type: %v", current.Type)
	}
	if from == "" {
		return data, fmt.Errorf("replace from is required")
	}
	return sjson.SetBytes(data, path, strings.ReplaceAll(current.String(), from, to))
}

func regexReplaceStringValue(data []byte, path, pattern, replacement string) ([]byte, error) {
	current := gjson.GetBytes(data, path)
	if current.Type != gjson.String {
		return data, fmt.Errorf("operation not supported for type: %v", current.Type)
	}
	if pattern == "" {
		return data, fmt.Errorf("regex pattern is required")
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return data, err
	}
	return sjson.SetBytes(data, path, re.ReplaceAllString(current.String(), replacement))
}

type pruneObjectsOptions struct {
	conditions []ConditionOperation
	logic      string
	recursive  bool
}

func pruneObjects(data []byte, path, contextJSON string, value any) ([]byte, error) {
	options, err := parsePruneObjectsOptions(value)
	if err != nil {
		return nil, err
	}

	if path == "" {
		var root any
		if err := common.Unmarshal(data, &root); err != nil {
			return nil, err
		}
		cleaned, _, err := pruneObjectsNode(root, options, contextJSON, true)
		if err != nil {
			return nil, err
		}
		return common.Marshal(cleaned)
	}

	target := gjson.GetBytes(data, path)
	if !target.Exists() {
		return data, nil
	}

	var targetNode any
	if target.Type == gjson.JSON {
		if err := common.UnmarshalJsonStr(target.Raw, &targetNode); err != nil {
			return nil, err
		}
	} else {
		targetNode = target.Value()
	}

	cleaned, _, err := pruneObjectsNode(targetNode, options, contextJSON, true)
	if err != nil {
		return nil, err
	}
	cleanedBytes, err := common.Marshal(cleaned)
	if err != nil {
		return nil, err
	}
	return sjson.SetRawBytes(data, path, cleanedBytes)
}

func parsePruneObjectsOptions(value any) (pruneObjectsOptions, error) {
	opts := pruneObjectsOptions{
		logic:     "AND",
		recursive: true,
	}

	switch raw := value.(type) {
	case nil:
		return opts, fmt.Errorf("prune_objects value is required")
	case string:
		v := strings.TrimSpace(raw)
		if v == "" {
			return opts, fmt.Errorf("prune_objects value is required")
		}
		opts.conditions = []ConditionOperation{
			{
				Path:  "type",
				Mode:  "full",
				Value: v,
			},
		}
	case map[string]any:
		if logic, ok := raw["logic"].(string); ok && strings.TrimSpace(logic) != "" {
			opts.logic = logic
		}
		if recursive, ok := raw["recursive"].(bool); ok {
			opts.recursive = recursive
		}

		if condRaw, exists := raw["conditions"]; exists {
			conditions, err := parseConditionOperations(condRaw)
			if err != nil {
				return opts, err
			}
			opts.conditions = append(opts.conditions, conditions...)
		}

		if whereRaw, exists := raw["where"]; exists {
			whereMap, ok := whereRaw.(map[string]any)
			if !ok {
				return opts, fmt.Errorf("prune_objects where must be object")
			}
			for key, val := range whereMap {
				key = strings.TrimSpace(key)
				if key == "" {
					continue
				}
				opts.conditions = append(opts.conditions, ConditionOperation{
					Path:  key,
					Mode:  "full",
					Value: val,
				})
			}
		}

		if matchType, exists := raw["type"]; exists {
			opts.conditions = append(opts.conditions, ConditionOperation{
				Path:  "type",
				Mode:  "full",
				Value: matchType,
			})
		}
	default:
		return opts, fmt.Errorf("prune_objects value must be string or object")
	}

	if len(opts.conditions) == 0 {
		return opts, fmt.Errorf("prune_objects conditions are required")
	}
	return opts, nil
}

func parseConditionOperations(raw any) ([]ConditionOperation, error) {
	switch typed := raw.(type) {
	case map[string]any:
		entries := lo.Entries(typed)
		conditions := lo.FilterMap(entries, func(item lo.Entry[string, any], _ int) (ConditionOperation, bool) {
			path := strings.TrimSpace(item.Key)
			if path == "" {
				return ConditionOperation{}, false
			}
			return ConditionOperation{
				Path:  path,
				Mode:  "full",
				Value: item.Value,
			}, true
		})
		if len(conditions) == 0 {
			return nil, fmt.Errorf("conditions object must contain at least one key")
		}
		return conditions, nil
	case []any:
		items := typed
		result := make([]ConditionOperation, 0, len(items))
		for _, item := range items {
			itemMap, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("condition must be object")
			}
			path, _ := itemMap["path"].(string)
			mode, _ := itemMap["mode"].(string)
			if strings.TrimSpace(path) == "" || strings.TrimSpace(mode) == "" {
				return nil, fmt.Errorf("condition path/mode is required")
			}
			condition := ConditionOperation{
				Path: path,
				Mode: mode,
			}
			if value, exists := itemMap["value"]; exists {
				condition.Value = value
			}
			if invert, ok := itemMap["invert"].(bool); ok {
				condition.Invert = invert
			}
			if passMissingKey, ok := itemMap["pass_missing_key"].(bool); ok {
				condition.PassMissingKey = passMissingKey
			}
			result = append(result, condition)
		}
		return result, nil
	default:
		return nil, fmt.Errorf("conditions must be an array or object")
	}
}

func pruneObjectsNode(node any, options pruneObjectsOptions, contextJSON string, isRoot bool) (any, bool, error) {
	switch value := node.(type) {
	case []any:
		result := make([]any, 0, len(value))
		for _, item := range value {
			next, drop, err := pruneObjectsNode(item, options, contextJSON, false)
			if err != nil {
				return nil, false, err
			}
			if drop {
				continue
			}
			result = append(result, next)
		}
		return result, false, nil
	case map[string]any:
		shouldDrop, err := shouldPruneObject(value, options, contextJSON)
		if err != nil {
			return nil, false, err
		}
		if shouldDrop && !isRoot {
			return nil, true, nil
		}
		if !options.recursive {
			return value, false, nil
		}
		for key, child := range value {
			next, drop, err := pruneObjectsNode(child, options, contextJSON, false)
			if err != nil {
				return nil, false, err
			}
			if drop {
				delete(value, key)
				continue
			}
			value[key] = next
		}
		return value, false, nil
	default:
		return node, false, nil
	}
}

func shouldPruneObject(node map[string]any, options pruneObjectsOptions, contextJSON string) (bool, error) {
	nodeBytes, err := common.Marshal(node)
	if err != nil {
		return false, err
	}
	return checkConditions(nodeBytes, contextJSON, options.conditions, options.logic)
}

func mergeObjects(data []byte, path string, value any, keepOrigin bool) ([]byte, error) {
	current := gjson.GetBytes(data, path)
	var currentMap, newMap map[string]any

	// 解析当前值（current.Raw 是 data 的子串，避免再分配一份）
	if err := common.UnmarshalJsonStr(current.Raw, &currentMap); err != nil {
		return nil, err
	}
	// 解析新值
	switch v := value.(type) {
	case map[string]any:
		newMap = v
	default:
		jsonBytes, _ := common.Marshal(v)
		if err := common.Unmarshal(jsonBytes, &newMap); err != nil {
			return nil, err
		}
	}
	// 合并
	result := make(map[string]any)
	maps.Copy(result, currentMap)
	for k, v := range newMap {
		if !keepOrigin || result[k] == nil {
			result[k] = v
		}
	}
	return sjson.SetBytes(data, path, result)
}

// BuildParamOverrideContext 提供 ApplyParamOverride 可用的上下文信息。
// 目前内置以下字段：
//   - upstream_model/model：始终为通道映射后的上游模型名。
//   - original_model：请求最初指定的模型名。
//   - user_id：已认证用户 ID。
//   - user_group：用户所属分组。
//   - token_group：令牌指定的分组；未指定时回退为用户分组。
//   - using_group：当前实际使用的分组，自动跨分组重试时可能变化。
//   - request_path：请求路径
//   - is_channel_test：是否为渠道测试请求（同 is_test）。
func BuildParamOverrideContext(info *RelayInfo) map[string]any {
	if info == nil {
		return nil
	}

	ctx := make(map[string]any)
	ctx["user_id"] = info.UserId
	ctx["user_group"] = info.UserGroup
	ctx["token_group"] = info.TokenGroup
	ctx["using_group"] = info.UsingGroup
	if info.ChannelMeta != nil && info.ChannelMeta.UpstreamModelName != "" {
		ctx["model"] = info.ChannelMeta.UpstreamModelName
		ctx["upstream_model"] = info.ChannelMeta.UpstreamModelName
	}
	if info.OriginModelName != "" {
		ctx["original_model"] = info.OriginModelName
		if _, exists := ctx["model"]; !exists {
			ctx["model"] = info.OriginModelName
		}
	}

	if info.RequestURLPath != "" {
		requestPath := info.RequestURLPath
		if requestPath != "" {
			ctx["request_path"] = requestPath
		}
	}

	ctx[paramOverrideContextRequestHeaders] = buildRequestHeadersContext(info.RequestHeaders)

	headerOverrideSource := GetEffectiveHeaderOverride(info)
	ctx[paramOverrideContextHeaderOverride] = sanitizeHeaderOverrideMap(headerOverrideSource)

	ctx["retry_index"] = info.RetryIndex
	ctx["is_retry"] = info.RetryIndex > 0
	ctx["retry"] = map[string]any{
		"index":    info.RetryIndex,
		"is_retry": info.RetryIndex > 0,
	}

	if info.LastError != nil {
		code := string(info.LastError.GetErrorCode())
		errorType := string(info.LastError.GetErrorType())
		lastError := map[string]any{
			"status_code": info.LastError.StatusCode,
			"message":     info.LastError.Error(),
			"code":        code,
			"error_code":  code,
			"type":        errorType,
			"error_type":  errorType,
			"skip_retry":  types.IsSkipRetryError(info.LastError),
		}
		ctx["last_error"] = lastError
		ctx["last_error_status_code"] = info.LastError.StatusCode
		ctx["last_error_message"] = info.LastError.Error()
		ctx["last_error_code"] = code
		ctx["last_error_type"] = errorType
	}

	ctx["is_channel_test"] = info.IsChannelTest
	return ctx
}

func EnsureClaudeToolIDs(data []byte) ([]byte, error) {
	var err error
	data, err = ensureToolIDs(data, "messages")
	if err != nil {
		return data, err
	}
	if gjson.GetBytes(data, "contents").Exists() {
		data, err = ensureToolIDs(data, "contents")
		if err != nil {
			return data, err
		}
		if cleaned, cerr := EnsureGeminiSchemaCleanliness(data); cerr == nil && len(cleaned) > 0 {
			data = cleaned
		}
	}
	if gjson.GetBytes(data, "tools").Exists() {
		data, err = ensureToolIDs(data, "tools")
		if err != nil {
			return data, err
		}
	}
	if cleaned, cerr := EnsureClaudeRequestCleanliness(data); cerr == nil && len(cleaned) > 0 {
		data = cleaned
	}
	return data, nil
}

func ensureToolIDs(data []byte, path string) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		path = "messages"
	}
	target := gjson.GetBytes(data, path)
	if !target.Exists() {
		return data, nil
	}
	var targetNode any
	if err := common.UnmarshalJsonStr(target.Raw, &targetNode); err != nil {
		targetNode = target.Value()
	}

	repaired, modified := repairToolIDsInNode(targetNode)
	if !modified {
		return data, nil
	}
	repairedBytes, err := common.Marshal(repaired)
	if err != nil {
		return nil, err
	}
	return sjson.SetRawBytes(data, path, repairedBytes)
}

func repairToolIDsInNode(node any) (any, bool) {
	modified := false
	switch val := node.(type) {
	case []any:
		if reconcileGeminiFunctionCallsAndResponses(val, nil, true) {
			modified = true
		}
		if reconcileMessagesToolCallsAndResults(val) {
			modified = true
		}
		for i, item := range val {
			repaired, m := repairToolIDsInNode(item)
			if m {
				val[i] = repaired
				modified = true
			}
		}
		return val, modified
	case map[string]any:
		// 0. 剔除 LangChain 等框架注入的非标准字段 (例如 returnDirect, return_direct)
		if _, has := val["returnDirect"]; has {
			delete(val, "returnDirect")
			modified = true
		}
		if _, has := val["return_direct"]; has {
			delete(val, "return_direct")
			modified = true
		}

		// 1. 检查 Claude 协议的 tool_use block
		if blockType, ok := val["type"].(string); ok && strings.EqualFold(strings.TrimSpace(blockType), "tool_use") {
			curID := strings.TrimSpace(fmt.Sprintf("%v", val["id"]))
			if val["id"] == nil || curID == "" || curID == "<nil>" || curID == "null" {
				val["id"] = "toolu_" + common.GetUUID()[:24]
				modified = true
			}
		}
		// 1.1 检查嵌套的 tool_use 对象 (例如 messages.X.content.Y.tool_use.id)
		if tu, ok := val["tool_use"].(map[string]any); ok {
			curID := strings.TrimSpace(fmt.Sprintf("%v", tu["id"]))
			if tu["id"] == nil || curID == "" || curID == "<nil>" || curID == "null" {
				tu["id"] = "toolu_" + common.GetUUID()[:24]
				modified = true
			}
		}
		// 1.2 检查 Claude 协议的 tool_result block (解决 tool_result.tool_use_id: Field required)
		if blockType, ok := val["type"].(string); ok && strings.EqualFold(strings.TrimSpace(blockType), "tool_result") {
			curID := strings.TrimSpace(fmt.Sprintf("%v", val["tool_use_id"]))
			if val["tool_use_id"] == nil || curID == "" || curID == "<nil>" || curID == "null" {
				val["tool_use_id"] = "toolu_" + common.GetUUID()[:24]
				modified = true
			}
		}
		// 1.3 检查嵌套的 tool_result 对象 (例如 messages.X.content.Y.tool_result.tool_use_id)
		if tr, ok := val["tool_result"].(map[string]any); ok {
			curID := strings.TrimSpace(fmt.Sprintf("%v", tr["tool_use_id"]))
			if tr["tool_use_id"] == nil || curID == "" || curID == "<nil>" || curID == "null" {
				tr["tool_use_id"] = "toolu_" + common.GetUUID()[:24]
				modified = true
			}
		}
		// 1.4 检查 Gemini 协议的 functionCall
		if fc, ok := val["functionCall"].(map[string]any); ok {
			curID := strings.TrimSpace(fmt.Sprintf("%v", fc["id"]))
			if fc["id"] == nil || curID == "" || curID == "<nil>" || curID == "null" {
				if pmID := strings.TrimSpace(fmt.Sprintf("%v", val["id"])); pmID != "" && pmID != "<nil>" && pmID != "null" {
					curID = pmID
				} else {
					curID = "toolu_" + common.GetUUID()[:24]
				}
				fc["id"] = curID
				modified = true
			}
			// Gemini Part 顶层绝对不能包含 id 字段，否则触发上游 400 Unknown name "id" at 'request.contents[X].parts[Y]'
			if _, hasID := val["id"]; hasID {
				delete(val, "id")
				modified = true
			}
		}
		// 1.5 检查 Gemini 协议的 functionResponse
		if fr, ok := val["functionResponse"].(map[string]any); ok {
			curID := strings.TrimSpace(fmt.Sprintf("%v", fr["id"]))
			if fr["id"] == nil || curID == "" || curID == "<nil>" || curID == "null" {
				if frName := strings.TrimSpace(fmt.Sprintf("%v", fr["name"])); frName != "" && (strings.HasPrefix(frName, "toolu_") || strings.HasPrefix(frName, "call_")) {
					curID = frName
				} else if pmID := strings.TrimSpace(fmt.Sprintf("%v", val["id"])); pmID != "" && pmID != "<nil>" && pmID != "null" {
					curID = pmID
				} else {
					curID = "toolu_" + common.GetUUID()[:24]
				}
				fr["id"] = curID
				modified = true
			}
			// Gemini Part 顶层绝对不能包含 id 字段，否则触发上游 400 Unknown name "id" at 'request.contents[X].parts[Y]'
			if _, hasID := val["id"]; hasID {
				delete(val, "id")
				modified = true
			}
		}
		// 2. 检查 OpenAI 协议的 tool_calls 列表
		if rawCalls, ok := val["tool_calls"].([]any); ok {
			for _, rc := range rawCalls {
				if callMap, ok := rc.(map[string]any); ok {
					curID := strings.TrimSpace(fmt.Sprintf("%v", callMap["id"]))
					if callMap["id"] == nil || curID == "" || curID == "<nil>" || curID == "null" {
						callMap["id"] = "call_" + common.GetUUID()[:24]
						modified = true
					}
				}
			}
		}
		// 3. 递归遍历所有子字段
		for k, child := range val {
			repaired, m := repairToolIDsInNode(child)
			if m {
				val[k] = repaired
				modified = true
			}
		}
		return val, modified
	default:
		return node, false
	}
}

// IsToolUseIDError 识别上游返回的缺少 tool_use.id / tool_result.tool_use_id / functionCall.id / functionResponse.name 等报错
func IsToolUseIDError(errMsg string) bool {
	if errMsg == "" {
		return false
	}
	s := strings.ToLower(errMsg)
	return strings.Contains(s, "tool_use.id") ||
		strings.Contains(s, "tool_use_id") ||
		strings.Contains(s, "tool_result.tool_use_id") ||
		strings.Contains(s, "缺少名称且无法唯一关联调用") ||
		(strings.Contains(s, "function result") && strings.Contains(s, "缺少名称")) ||
		(strings.Contains(s, "tool_use") && strings.Contains(s, "field required")) ||
		(strings.Contains(s, "tool_result") && strings.Contains(s, "field required")) ||
		(strings.Contains(s, "tool_use") && strings.Contains(s, "id: required")) ||
		(strings.Contains(s, "tool_use") && strings.Contains(s, "missing"))
}

type geminiFuncCallRef struct {
	id      string
	name    string
	matched bool
	fcMap   map[string]any
}

func cleanMetaStr(v any) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprintf("%v", v))
	if s == "" || s == "<nil>" || strings.EqualFold(s, "null") || strings.EqualFold(s, "undefined") {
		return ""
	}
	return s
}

func extractGeminiDeclaredToolNames(rootMap map[string]any) []string {
	if rootMap == nil {
		return nil
	}
	rawTools, ok := rootMap["tools"].([]any)
	if !ok || len(rawTools) == 0 {
		return nil
	}
	var names []string
	seen := make(map[string]struct{})
	for _, tItem := range rawTools {
		tMap, isMap := tItem.(map[string]any)
		if !isMap || tMap == nil {
			continue
		}
		for _, declKey := range []string{"functionDeclarations", "function_declarations"} {
			decls, dOk := tMap[declKey].([]any)
			if !dOk {
				continue
			}
			for _, dItem := range decls {
				dMap, dIsMap := dItem.(map[string]any)
				if !dIsMap || dMap == nil {
					continue
				}
				if name := cleanMetaStr(dMap["name"]); name != "" {
					if _, exists := seen[name]; !exists {
						seen[name] = struct{}{}
						names = append(names, name)
					}
				}
			}
		}
	}
	return names
}

// reconcileMessagesToolCallsAndResults 跨轮次扫描 OpenAI/Claude messages 数组，
// 将上一轮 assistant 的 tool_use.id / tool_calls[].id 与下一轮缺失 ID 的 tool_result.tool_use_id / tool.tool_call_id 按序严格对齐。
func reconcileMessagesToolCallsAndResults(messages []any) bool {
	if len(messages) == 0 {
		return false
	}
	cleanID := func(v any) string {
		if v == nil {
			return ""
		}
		s := strings.TrimSpace(fmt.Sprintf("%v", v))
		if s == "" || s == "<nil>" || s == "null" {
			return ""
		}
		return s
	}

	modified := false
	var pendingIDs []string
	pendingIdx := 0

	for _, rawMsg := range messages {
		msgMap, ok := rawMsg.(map[string]any)
		if !ok || msgMap == nil {
			continue
		}
		role := strings.ToLower(cleanID(msgMap["role"]))

		// 收集本条消息中的 tool_calls (OpenAI) 或 tool_use (Claude)
		var turnCallIDs []string
		if rawCalls, ok := msgMap["tool_calls"].([]any); ok {
			for _, rc := range rawCalls {
				callMap, isMap := rc.(map[string]any)
				if !isMap || callMap == nil {
					continue
				}
				id := cleanID(callMap["id"])
				if id == "" {
					id = "call_" + common.GetUUID()[:24]
					callMap["id"] = id
					modified = true
				}
				turnCallIDs = append(turnCallIDs, id)
			}
		}

		if contentBlocks, ok := msgMap["content"].([]any); ok {
			for _, rawBlock := range contentBlocks {
				bMap, isMap := rawBlock.(map[string]any)
				if !isMap || bMap == nil {
					continue
				}
				bType := strings.ToLower(cleanID(bMap["type"]))
				if bType == "tool_use" {
					id := cleanID(bMap["id"])
					if id == "" {
						id = "toolu_" + common.GetUUID()[:24]
						bMap["id"] = id
						modified = true
					}
					turnCallIDs = append(turnCallIDs, id)
				} else if tu, ok := bMap["tool_use"].(map[string]any); ok {
					id := cleanID(tu["id"])
					if id == "" {
						id = "toolu_" + common.GetUUID()[:24]
						tu["id"] = id
						modified = true
					}
					turnCallIDs = append(turnCallIDs, id)
				}
			}
		}

		if len(turnCallIDs) > 0 {
			pendingIDs = turnCallIDs
			pendingIdx = 0
		}

		// 回填缺失的 OpenAI role="tool" 的 tool_call_id
		if role == "tool" {
			if cleanID(msgMap["tool_call_id"]) == "" && pendingIdx < len(pendingIDs) {
				msgMap["tool_call_id"] = pendingIDs[pendingIdx]
				pendingIdx++
				modified = true
			} else if cleanID(msgMap["tool_call_id"]) != "" && pendingIdx < len(pendingIDs) {
				pendingIdx++
			}
		}

		// 回填缺失的 Claude tool_result.tool_use_id
		if contentBlocks, ok := msgMap["content"].([]any); ok {
			for _, rawBlock := range contentBlocks {
				bMap, isMap := rawBlock.(map[string]any)
				if !isMap || bMap == nil {
					continue
				}
				bType := strings.ToLower(cleanID(bMap["type"]))
				if bType == "tool_result" {
					if cleanID(bMap["tool_use_id"]) == "" && pendingIdx < len(pendingIDs) {
						bMap["tool_use_id"] = pendingIDs[pendingIdx]
						pendingIdx++
						modified = true
					} else if cleanID(bMap["tool_use_id"]) != "" && pendingIdx < len(pendingIDs) {
						pendingIdx++
					}
				} else if tr, ok := bMap["tool_result"].(map[string]any); ok {
					if cleanID(tr["tool_use_id"]) == "" && pendingIdx < len(pendingIDs) {
						tr["tool_use_id"] = pendingIDs[pendingIdx]
						pendingIdx++
						modified = true
					} else if cleanID(tr["tool_use_id"]) != "" && pendingIdx < len(pendingIDs) {
						pendingIdx++
					}
				}
			}
		}
	}

	return modified
}

// reconcileGeminiFunctionCallsAndResponses 跨轮次扫描 Gemini contents，完成：
// 1. 规范化 snake_case (function_call / function_response / functionResult / function_result) 到标准 camelCase
// 2. 自动为缺少 name 的 functionResponse 从前序 functionCall（按 id、同轮次序号、最近未匹配调用或声明工具列表）回填函数名，
//    彻底解决上游 AI Studio / Sub2API 报 "编码 content X: part Y: function result 缺少名称且无法唯一关联调用"
// 3. 将配对的 functionCall.id 与 functionResponse.id 严格对齐（避免独立随机生成导致 id 失配）
func reconcileGeminiFunctionCallsAndResponses(contents []any, declaredToolNames []string, ensureIDs bool) bool {
	if len(contents) == 0 {
		return false
	}
	modified := false
	allCalls := make([]*geminiFuncCallRef, 0)
	currentBatchCalls := make([]*geminiFuncCallRef, 0)
	callsByID := make(map[string]*geminiFuncCallRef)
	lastTurnHadResponse := false

	for _, item := range contents {
		cMap, ok := item.(map[string]any)
		if !ok || cMap == nil {
			continue
		}
		parts, pOk := cMap["parts"].([]any)
		if !pOk || len(parts) == 0 {
			continue
		}

		turnHasCall := false
		for _, p := range parts {
			partMap, isMap := p.(map[string]any)
			if !isMap || partMap == nil {
				continue
			}
			if fcSnake, hasSnake := partMap["function_call"].(map[string]any); hasSnake {
				if _, hasCamel := partMap["functionCall"].(map[string]any); !hasCamel {
					partMap["functionCall"] = fcSnake
				}
				delete(partMap, "function_call")
				modified = true
			}
			fc, hasFC := partMap["functionCall"].(map[string]any)
			if !hasFC || fc == nil {
				continue
			}
			if lastTurnHadResponse && !turnHasCall {
				currentBatchCalls = nil
				lastTurnHadResponse = false
			}
			turnHasCall = true

			fcName := cleanMetaStr(fc["name"])
			if fcName == "" {
				for _, altKey := range []string{"function_name", "tool_name"} {
					if alt := cleanMetaStr(fc[altKey]); alt != "" {
						fcName = alt
						delete(fc, altKey)
						modified = true
						break
					}
				}
			}
			if fcName == "" {
				if len(declaredToolNames) > 0 {
					fcName = declaredToolNames[0]
				} else {
					fcName = "tool_call"
				}
				fc["name"] = fcName
				modified = true
			}

			fcID := cleanMetaStr(fc["id"])
			if fcID == "" {
				if pmID := cleanMetaStr(partMap["id"]); pmID != "" {
					fcID = pmID
					fc["id"] = fcID
					modified = true
				} else if ensureIDs {
					fcID = "toolu_" + common.GetUUID()[:24]
					fc["id"] = fcID
					modified = true
				}
			}
			if _, hasTopID := partMap["id"]; hasTopID {
				delete(partMap, "id")
				modified = true
			}

			ref := &geminiFuncCallRef{
				id:    fcID,
				name:  fcName,
				fcMap: fc,
			}
			allCalls = append(allCalls, ref)
			currentBatchCalls = append(currentBatchCalls, ref)
			if fcID != "" {
				callsByID[fcID] = ref
			}
		}

		respOrdinal := 0
		for _, p := range parts {
			partMap, isMap := p.(map[string]any)
			if !isMap || partMap == nil {
				continue
			}
			for _, altPartKey := range []string{"function_response", "functionResult", "function_result"} {
				if frAlt, hasAlt := partMap[altPartKey].(map[string]any); hasAlt {
					if _, hasCamel := partMap["functionResponse"].(map[string]any); !hasCamel {
						partMap["functionResponse"] = frAlt
					}
					delete(partMap, altPartKey)
					modified = true
				}
			}
			fr, hasFR := partMap["functionResponse"].(map[string]any)
			if !hasFR || fr == nil {
				continue
			}
			lastTurnHadResponse = true

			frID := cleanMetaStr(fr["id"])
			for _, altIDKey := range []string{"tool_call_id", "call_id", "tool_use_id"} {
				if altID := cleanMetaStr(fr[altIDKey]); altID != "" {
					if frID == "" {
						frID = altID
						fr["id"] = frID
					}
					delete(fr, altIDKey)
					modified = true
				}
			}
			if pmID := cleanMetaStr(partMap["id"]); pmID != "" {
				if frID == "" {
					frID = pmID
					fr["id"] = frID
				}
				delete(partMap, "id")
				modified = true
			} else if _, hasTopID := partMap["id"]; hasTopID {
				delete(partMap, "id")
				modified = true
			}

			frName := cleanMetaStr(fr["name"])
			for _, altNameKey := range []string{"tool_name", "function_name"} {
				if altName := cleanMetaStr(fr[altNameKey]); altName != "" {
					if frName == "" {
						frName = altName
						fr["name"] = frName
					}
					delete(fr, altNameKey)
					modified = true
				}
			}

			// 若 frName 被客户端误填为 call_xxx / toolu_xxx 调用 ID，且能查到对应的 functionCall
			if frName != "" && (strings.HasPrefix(frName, "toolu_") || strings.HasPrefix(frName, "call_")) {
				if ref, exists := callsByID[frName]; exists && ref.name != "" {
					if frID == "" {
						frID = frName
						fr["id"] = frID
					}
					frName = ref.name
					fr["name"] = frName
					modified = true
				}
			}

			var matchedCall *geminiFuncCallRef
			// 1. 优先通过 id 精确匹配
			if frID != "" {
				if ref, exists := callsByID[frID]; exists {
					matchedCall = ref
				}
			}
			// 2. 若未按 id 匹配上，但有函数名 frName，按函数名匹配
			if matchedCall == nil && frName != "" {
				for _, ref := range currentBatchCalls {
					if !ref.matched && ref.name == frName {
						matchedCall = ref
						break
					}
				}
				if matchedCall == nil {
					for _, ref := range currentBatchCalls {
						if ref.name == frName {
							matchedCall = ref
							break
						}
					}
				}
				if matchedCall == nil {
					for i := len(allCalls) - 1; i >= 0; i-- {
						if !allCalls[i].matched && allCalls[i].name == frName {
							matchedCall = allCalls[i]
							break
						}
					}
				}
				if matchedCall == nil {
					for i := len(allCalls) - 1; i >= 0; i-- {
						if allCalls[i].name == frName {
							matchedCall = allCalls[i]
							break
						}
					}
				}
			}
			// 3. 若缺少函数名 (frName == "")，按当前批次位置/未匹配调用/最近调用依次关联
			if matchedCall == nil && frName == "" {
				if respOrdinal < len(currentBatchCalls) && !currentBatchCalls[respOrdinal].matched {
					matchedCall = currentBatchCalls[respOrdinal]
				}
				if matchedCall == nil {
					for _, ref := range currentBatchCalls {
						if !ref.matched {
							matchedCall = ref
							break
						}
					}
				}
				if matchedCall == nil && respOrdinal < len(currentBatchCalls) {
					matchedCall = currentBatchCalls[respOrdinal]
				}
				if matchedCall == nil && len(currentBatchCalls) > 0 {
					matchedCall = currentBatchCalls[len(currentBatchCalls)-1]
				}
				if matchedCall == nil {
					for i := len(allCalls) - 1; i >= 0; i-- {
						if !allCalls[i].matched {
							matchedCall = allCalls[i]
							break
						}
					}
				}
				if matchedCall == nil && len(allCalls) > 0 {
					matchedCall = allCalls[len(allCalls)-1]
				}
			}

			if matchedCall != nil {
				matchedCall.matched = true
				if frName == "" && matchedCall.name != "" {
					frName = matchedCall.name
					fr["name"] = frName
					modified = true
				}
				if matchedCall.id != "" {
					if frID != matchedCall.id {
						frID = matchedCall.id
						fr["id"] = frID
						modified = true
					}
				} else if frID != "" {
					matchedCall.id = frID
					matchedCall.fcMap["id"] = frID
					callsByID[frID] = matchedCall
					modified = true
				} else if ensureIDs {
					newID := "toolu_" + common.GetUUID()[:24]
					matchedCall.id = newID
					matchedCall.fcMap["id"] = newID
					callsByID[newID] = matchedCall
					frID = newID
					fr["id"] = newID
					modified = true
				}
			} else {
				// 没有任何前序 functionCall（例如客户端截断了历史上下文），兜底填充合法函数名
				if frName == "" {
					if respMap, rOk := fr["response"].(map[string]any); rOk {
						for _, k := range []string{"name", "tool_name", "function_name", "tool", "function"} {
							if v := cleanMetaStr(respMap[k]); v != "" {
								frName = v
								break
							}
						}
					}
					if frName == "" {
						if len(declaredToolNames) > 0 {
							frName = declaredToolNames[0]
						} else {
							frName = "tool_result"
						}
					}
					fr["name"] = frName
					modified = true
				}
				if frID == "" && ensureIDs {
					frID = "toolu_" + common.GetUUID()[:24]
					fr["id"] = frID
					modified = true
				}
			}

			// 确保 functionResponse.response 必为非空 JSON Object (Struct)
			if fr["response"] == nil {
				fr["response"] = map[string]any{"result": ""}
				modified = true
			} else if _, isObj := fr["response"].(map[string]any); !isObj {
				fr["response"] = map[string]any{"result": fr["response"]}
				modified = true
			}

			respOrdinal++
		}
	}
	return modified
}

// RepairToolIDsInRawJSON 深度扫描并修复 JSON 原生请求体中的所有工具调用 ID
func RepairToolIDsInRawJSON(data []byte) ([]byte, bool) {
	if len(data) == 0 {
		return data, false
	}
	repaired, err := EnsureClaudeToolIDs(data)
	if err == nil && len(repaired) > 0 && !bytes.Equal(repaired, data) {
		return repaired, true
	}
	return data, false
}

// EnsureGeminiSchemaCleanliness 深度清洗 Gemini 请求体中的 schema/enum（例如 generation_config.response_schema.enum 或 tools 中的 enum），
// 剔除空字符串等非法元素，防止上游 400 * response_schema...enum[x]: cannot be empty
func EnsureGeminiSchemaCleanliness(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return data, nil
	}
	var root any
	if err := common.UnmarshalJsonStr(string(data), &root); err != nil {
		return data, nil
	}
	cleaned, modified := cleanEmptyEnumsInJSONNode(root)
	partsMod := cleanGeminiContentsAndParts(cleaned)
	if !modified && !partsMod {
		return data, nil
	}
	return common.Marshal(cleaned)
}

func cleanEmptyEnumsInJSONNode(node any) (any, bool) {
	modified := false
	switch val := node.(type) {
	case []any:
		for i, item := range val {
			cleaned, m := cleanEmptyEnumsInJSONNode(item)
			if m {
				val[i] = cleaned
				modified = true
			}
		}
		return val, modified
	case map[string]any:
		// 1. 过滤当前 map 自身的无效空 key，避免 Proto fields must have a name
		for k := range val {
			if strings.TrimSpace(k) == "" {
				delete(val, k)
				modified = true
			}
		}

		// 2. 剔除 Gemini 不支持的已知非标准业务扩展字段，避免上游 400 Unknown name ...: Cannot find field 或 Python Pydantic extra inputs are not permitted
		unsupportedKeys := []string{"availableArgs", "validTargetCharacterIds", "uniqueItems", "$schema"}
		for _, key := range unsupportedKeys {
			if _, exists := val[key]; exists {
				delete(val, key)
				modified = true
			}
		}

		// 3. 深度清洗 Schema properties：剔除空属性名 "" 以及属性内部非法的 parts/contents 字段
		if rawProps, hasProps := val["properties"]; hasProps && rawProps != nil {
			if propsMap, ok := rawProps.(map[string]any); ok {
				for pName, pVal := range propsMap {
					if strings.TrimSpace(pName) == "" {
						delete(propsMap, pName)
						modified = true
						continue
					}
					if pValMap, isMap := pVal.(map[string]any); isMap {
						for _, badField := range []string{"parts", "contents"} {
							if _, hasBad := pValMap[badField]; hasBad {
								delete(pValMap, badField)
								modified = true
							}
						}
					}
				}
			}
		}

		// 4. 同步清洗 required 列表中的空字符串或已被剔除的属性
		if rawReq, hasReq := val["required"]; hasReq && rawReq != nil {
			if reqSlice, ok := rawReq.([]any); ok {
				var propsMap map[string]any
				if p, ok := val["properties"].(map[string]any); ok {
					propsMap = p
				}
				newReq := make([]any, 0, len(reqSlice))
				for _, r := range reqSlice {
					if rStr, isStr := r.(string); isStr {
						trimmed := strings.TrimSpace(rStr)
						if trimmed == "" {
							modified = true
							continue
						}
						if propsMap != nil {
							if _, inProps := propsMap[rStr]; !inProps {
								modified = true
								continue
							}
						}
						newReq = append(newReq, trimmed)
					} else if r != nil {
						newReq = append(newReq, r)
					} else {
						modified = true
					}
				}
				if len(newReq) != len(reqSlice) {
					val["required"] = newReq
					modified = true
				}
			}
		}

		if rawEnum, hasEnum := val["enum"]; hasEnum && rawEnum != nil {
			if enumSlice, ok := rawEnum.([]any); ok {
				newSlice := make([]any, 0, len(enumSlice))
				for _, item := range enumSlice {
					if s, isStr := item.(string); isStr {
						if strings.TrimSpace(s) != "" {
							newSlice = append(newSlice, s)
						} else {
							modified = true
						}
					} else if item != nil {
						newSlice = append(newSlice, item)
					} else {
						modified = true
					}
				}
				if len(newSlice) > 0 {
					val["enum"] = newSlice
				} else {
					delete(val, "enum")
					modified = true
				}
			}
		}
		for k, child := range val {
			cleaned, m := cleanEmptyEnumsInJSONNode(child)
			if m {
				val[k] = cleaned
				modified = true
			}
		}
		return val, modified
	default:
		return node, false
	}
}

func cleanGeminiContentsAndParts(root any) bool {
	modified := false
	if rootMap, ok := root.(map[string]any); ok {
		// 1. 先清理全空的 systemInstruction / system_instruction，避免后续 cleanPartsList 将空字符串转成空格 " " 发送给上游
		for _, sysKey := range []string{"systemInstruction", "system_instruction"} {
			if sysVal, exists := rootMap[sysKey]; exists && sysVal != nil {
				if sysMap, sOk := sysVal.(map[string]any); sOk {
					if isGeminiPartsAllEmpty(sysMap["parts"], false) {
						delete(rootMap, sysKey)
						modified = true
					}
				}
			}
		}
	}

	if recursiveCleanGeminiParts(root) {
		modified = true
	}

	if rootMap, ok := root.(map[string]any); ok {
		// 校准 generationConfig / generation_config 越界采样参数（防止 temperature > 2.0 或 topP > 1.0 触发 Request contains an invalid argument）
		for _, gcKey := range []string{"generationConfig", "generation_config"} {
			if gcVal, exists := rootMap[gcKey]; exists && gcVal != nil {
				if gcMap, gOk := gcVal.(map[string]any); gOk {
					if temp, tOk := parseJSONFloat64(gcMap["temperature"]); tOk {
						if temp < 0 {
							gcMap["temperature"] = 0.0
							modified = true
						} else if temp > 2.0 {
							gcMap["temperature"] = 2.0
							modified = true
						}
					}
					for _, tpKey := range []string{"topP", "top_p"} {
						if topP, pOk := parseJSONFloat64(gcMap[tpKey]); pOk {
							if topP <= 0 {
								delete(gcMap, tpKey)
								modified = true
							} else if topP > 1.0 {
								gcMap[tpKey] = 1.0
								modified = true
							}
						}
					}
					for _, tkKey := range []string{"topK", "top_k"} {
						if topK, kOk := parseJSONFloat64(gcMap[tkKey]); kOk && topK < 1 {
							delete(gcMap, tkKey)
							modified = true
						}
					}
					// 规范化 imageConfig / image_config 及其内部的 aspectRatio / imageSize
					if snakeIC, hasSnakeIC := gcMap["image_config"].(map[string]any); hasSnakeIC {
						camelIC, _ := gcMap["imageConfig"].(map[string]any)
						if camelIC == nil {
							camelIC = make(map[string]any, len(snakeIC))
						}
						for k, v := range snakeIC {
							if _, exists := camelIC[k]; !exists {
								camelIC[k] = v
							}
						}
						gcMap["imageConfig"] = camelIC
						delete(gcMap, "image_config")
						modified = true
					}
					if imgCfg, hasIC := gcMap["imageConfig"].(map[string]any); hasIC && imgCfg != nil {
						if ar, hasAR := imgCfg["aspect_ratio"]; hasAR {
							if _, hasCamel := imgCfg["aspectRatio"]; !hasCamel {
								imgCfg["aspectRatio"] = ar
							}
							delete(imgCfg, "aspect_ratio")
							modified = true
						}
						if is, hasIS := imgCfg["image_size"]; hasIS {
							if _, hasCamel := imgCfg["imageSize"]; !hasCamel {
								imgCfg["imageSize"] = is
							}
							delete(imgCfg, "image_size")
							modified = true
						}
						if is, hasIS := imgCfg["imageSize"]; hasIS && is != nil {
							normIS := dto.NormalizeGeminiImageSize(is)
							if normIS != "" && normIS != fmt.Sprintf("%v", is) {
								imgCfg["imageSize"] = normIS
								modified = true
							}
						}
					}
				}
			}
		}

		if rawContents, hasContents := rootMap["contents"]; hasContents {
			contents, cOk := rawContents.([]any)
			if !cOk || len(contents) == 0 {
				rootMap["contents"] = []any{
					map[string]any{
						"role":  "user",
						"parts": []any{map[string]any{"text": " "}},
					},
				}
				modified = true
			} else {
				for i, item := range contents {
					if cMap, mOk := item.(map[string]any); mOk {
						role := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", cMap["role"])))
						if role == "assistant" {
							cMap["role"] = "model"
							modified = true
						} else if role == "tool" {
							cMap["role"] = "user"
							modified = true
						} else if i == 0 && (role == "" || role == "<nil>") {
							cMap["role"] = "user"
							modified = true
						}
					}
				}

				// 合并连续的 model 回合（特别是 [model(text), model(functionCall)]），并确保包含 functionCall 的 model 回合前必定紧邻 user 或 functionResponse 回合，
				// 彻底消除上游 400 "Please ensure that function call turn comes immediately after a user turn or after a function response turn."
				mergedContents := make([]any, 0, len(contents)+1)
				for _, item := range contents {
					cMap, mOk := item.(map[string]any)
					if !mOk {
						mergedContents = append(mergedContents, item)
						continue
					}
					role := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", cMap["role"])))
					if role == "model" {
						if len(mergedContents) > 0 {
							if prevMap, pOk := mergedContents[len(mergedContents)-1].(map[string]any); pOk {
								prevRole := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", prevMap["role"])))
								if prevRole == "model" {
									prevParts, _ := prevMap["parts"].([]any)
									curParts, _ := cMap["parts"].([]any)
									prevMap["parts"] = append(prevParts, curParts...)
									modified = true
									continue
								}
							}
						} else if hasGeminiFunctionCallPart(cMap["parts"]) {
							// 首条消息即为 model(functionCall)，在前面补齐一条 user 消息
							mergedContents = append(mergedContents, map[string]any{
								"role":  "user",
								"parts": []any{map[string]any{"text": "Continue."}},
							})
							modified = true
						}
					}
					mergedContents = append(mergedContents, cMap)
				}
				contents = mergedContents

				// 自动关联并补齐 functionResponse 缺失的 name 与配对 id（解决 "function result 缺少名称且无法唯一关联调用"）
				if reconcileGeminiFunctionCallsAndResponses(contents, extractGeminiDeclaredToolNames(rootMap), false) {
					modified = true
				}

				// 2. 处理 contents 末尾为 role="model"（如酒馆 SillyTavern / RP 客户端的 Assistant Prefill 预填充）：
				// Google Gemini / Vertex AI / CodeAssist 严格要求多轮对话必须以 user 或 functionResponse 结尾，
				// 否则上游会报 400 (或被上游网关包装为 500 upstream service request failed)。
				// - 若末尾 model 消息为空白或占位符（"."、"..."），直接剔除（pop）；
				// - 若末尾 model 消息包含实际预填充文本，则在末尾自动追加一条 user 引导消息，既保留预填充上文又满足以 user 结尾。
				for len(contents) > 0 {
					lastIdx := len(contents) - 1
					lastMsg, mOk := contents[lastIdx].(map[string]any)
					if !mOk {
						break
					}
					role := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", lastMsg["role"])))
					if role != "model" && role != "assistant" {
						break
					}
					if hasGeminiToolOrCodePart(lastMsg["parts"]) {
						break
					}
					if isGeminiPartsAllEmpty(lastMsg["parts"], true) {
						contents = contents[:lastIdx]
						modified = true
						continue
					}
					contents = append(contents, map[string]any{
						"role":  "user",
						"parts": []any{map[string]any{"text": "Continue."}},
					})
					modified = true
					break
				}

				if len(contents) == 0 {
					contents = append(contents, map[string]any{
						"role":  "user",
						"parts": []any{map[string]any{"text": " "}},
					})
					modified = true
				}
				rootMap["contents"] = contents
			}
		}
	}

	return modified
}

func parseJSONFloat64(val any) (float64, bool) {
	switch v := val.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	default:
		return 0, false
	}
}

func hasGeminiFunctionCallPart(rawParts any) bool {
	partsList, ok := rawParts.([]any)
	if !ok {
		return false
	}
	for _, p := range partsList {
		partMap, isMap := p.(map[string]any)
		if !isMap || partMap == nil {
			continue
		}
		for _, k := range []string{"functionCall", "function_call"} {
			if v, exists := partMap[k]; exists && v != nil {
				return true
			}
		}
	}
	return false
}

func hasGeminiToolOrCodePart(rawParts any) bool {
	partsList, ok := rawParts.([]any)
	if !ok {
		return false
	}
	for _, p := range partsList {
		partMap, isMap := p.(map[string]any)
		if !isMap || partMap == nil {
			continue
		}
		for _, k := range []string{"functionCall", "function_call", "functionResponse", "function_response", "executableCode", "executable_code", "codeExecutionResult", "code_execution_result"} {
			if v, exists := partMap[k]; exists && v != nil {
				return true
			}
		}
	}
	return false
}

func isGeminiPartsAllEmpty(rawParts any, treatPlaceholdersAsEmpty bool) bool {
	partsList, ok := rawParts.([]any)
	if !ok || len(partsList) == 0 {
		return true
	}
	for _, p := range partsList {
		if pStr, isStr := p.(string); isStr {
			trimmed := strings.TrimSpace(pStr)
			if trimmed == "" {
				continue
			}
			if treatPlaceholdersAsEmpty && (trimmed == "." || trimmed == "..." || trimmed == "。") {
				continue
			}
			return false
		}
		partMap, isMap := p.(map[string]any)
		if !isMap || partMap == nil {
			continue
		}
		if hasGeminiToolOrCodePart(partsList) {
			return false
		}
		for _, ik := range []string{"inlineData", "inline_data"} {
			if idata, ok := partMap[ik].(map[string]any); ok {
				if dataStr, hasData := idata["data"].(string); hasData && strings.TrimSpace(dataStr) != "" {
					return false
				}
			}
		}
		for _, fk := range []string{"fileData", "file_data"} {
			if fdata, ok := partMap[fk].(map[string]any); ok {
				for _, uKey := range []string{"fileUri", "file_uri"} {
					if u, ok := fdata[uKey].(string); ok && strings.TrimSpace(u) != "" {
						return false
					}
				}
			}
		}
		if tVal, hasText := partMap["text"]; hasText && tVal != nil {
			trimmed := strings.TrimSpace(fmt.Sprintf("%v", tVal))
			if trimmed == "" {
				continue
			}
			if treatPlaceholdersAsEmpty && (trimmed == "." || trimmed == "..." || trimmed == "。") {
				continue
			}
			return false
		}
	}
	return true
}

func cleanPartsList(rawParts any) ([]any, bool) {
	partsList, ok := rawParts.([]any)
	if !ok || len(partsList) == 0 {
		return []any{map[string]any{"text": " "}}, true
	}
	pModified := false
	newParts := make([]any, 0, len(partsList))
	for _, p := range partsList {
		if pStr, isStr := p.(string); isStr {
			newParts = append(newParts, map[string]any{"text": pStr})
			pModified = true
			continue
		}
		partMap, isMap := p.(map[string]any)
		if !isMap || partMap == nil {
			newParts = append(newParts, map[string]any{"text": " "})
			pModified = true
			continue
		}

		// 1. 剔除 Part 顶层非法属性（如 id, availableArgs 等），避免 Unknown name "id" at 'request.contents[X].parts[Y]'
		if _, hasID := partMap["id"]; hasID {
			if fc, ok := partMap["functionCall"].(map[string]any); ok {
				if _, hasFcID := fc["id"]; !hasFcID && partMap["id"] != nil {
					fc["id"] = partMap["id"]
				}
			}
			delete(partMap, "id")
			pModified = true
		}
		for _, badKey := range []string{"availableArgs", "validTargetCharacterIds", "returnDirect", "return_direct"} {
			if _, hasBad := partMap[badKey]; hasBad {
				delete(partMap, badKey)
				pModified = true
			}
		}

		// 2. 检验 oneof data 候选：text, inlineData, functionCall, functionResponse, fileData, executableCode, codeExecutionResult
		hasValidData := false

		// 2.1 检查 functionCall / functionResponse
		if fc, ok := partMap["functionCall"].(map[string]any); ok && len(fc) > 0 {
			hasValidData = true
		}
		if fr, ok := partMap["functionResponse"].(map[string]any); ok && len(fr) > 0 {
			hasValidData = true
		}

		// 2.2 检查 inlineData / inline_data
		for _, ik := range []string{"inlineData", "inline_data"} {
			if idata, ok := partMap[ik].(map[string]any); ok {
				if dataStr, hasData := idata["data"].(string); hasData && strings.TrimSpace(dataStr) != "" {
					hasValidData = true
				} else {
					delete(partMap, ik)
					pModified = true
				}
			}
		}

		// 2.3 检查 fileData / file_data
		for _, fk := range []string{"fileData", "file_data"} {
			if fdata, ok := partMap[fk].(map[string]any); ok {
				fileURI := ""
				if u, ok := fdata["fileUri"].(string); ok {
					fileURI = u
				} else if u, ok := fdata["file_uri"].(string); ok {
					fileURI = u
				}
				if strings.TrimSpace(fileURI) != "" {
					hasValidData = true
				} else {
					delete(partMap, fk)
					pModified = true
				}
			}
		}

		// 2.4 检查 text
		if tVal, hasText := partMap["text"]; hasText {
			if tVal == nil {
				partMap["text"] = " "
				pModified = true
				hasValidData = true
			} else if s, isStr := tVal.(string); isStr {
				if !hasValidData && strings.TrimSpace(s) == "" {
					partMap["text"] = " "
					pModified = true
				}
				hasValidData = true
			} else {
				partMap["text"] = fmt.Sprintf("%v", tVal)
				pModified = true
				hasValidData = true
			}
		}

		// 2.5 核心保底：若仍没有任何有效 oneof data（例如只有 {"thought": true} 或空 map）
		if !hasValidData {
			partMap["text"] = " "
			pModified = true
		}

		newParts = append(newParts, partMap)
	}

	if len(newParts) == 0 {
		return []any{map[string]any{"text": " "}}, true
	}
	return newParts, pModified
}

func recursiveCleanGeminiParts(node any) bool {
	modified := false
	switch val := node.(type) {
	case []any:
		for _, item := range val {
			if recursiveCleanGeminiParts(item) {
				modified = true
			}
		}
	case map[string]any:
		if rawParts, hasParts := val["parts"]; hasParts {
			cleanedParts, pMod := cleanPartsList(rawParts)
			if pMod {
				val["parts"] = cleanedParts
				modified = true
			}
		}
		for _, child := range val {
			if recursiveCleanGeminiParts(child) {
				modified = true
			}
		}
	}
	return modified
}

// IsGeminiPartDataError 检测是否为 Gemini 上游返回的 Part 缺少 data、顶层非标准字段、末尾角色不合法、functionCall 顺序或 thoughtSignature 损坏错误
func IsGeminiPartDataError(errStr string) bool {
	lower := strings.ToLower(errStr)
	return strings.Contains(lower, "required oneof field 'data' must have one initialized field") ||
		strings.Contains(lower, "required oneof field \"data\" must have one initialized field") ||
		strings.Contains(lower, "unknown name \"id\" at 'request.contents") ||
		strings.Contains(lower, "unknown name \"id\" at 'contents") ||
		strings.Contains(lower, "unknown name 'id' at 'request.contents") ||
		strings.Contains(lower, "unknown name 'id' at 'contents") ||
		strings.Contains(lower, "unknown name \"thought\" at 'request.contents") ||
		strings.Contains(lower, "ends with a user role") ||
		strings.Contains(lower, "function call turn comes immediately after") ||
		strings.Contains(lower, "corrupted thought signature") ||
		strings.Contains(lower, "invalid argument") ||
		strings.Contains(lower, "validation error for generatecontentconfig") ||
		strings.Contains(lower, "extra inputs are not permitted") ||
		strings.Contains(lower, "upstream service request failed") ||
		(strings.Contains(lower, "cannot find field") && strings.Contains(lower, "contents["))
}

// IsClaudeWhitespaceTextError 检测是否为 Claude 上游返回的空白 text content block、缺少 tool ID、thinking top_p 冲突或 thinking signature 损坏报错
func IsClaudeWhitespaceTextError(errStr string) bool {
	lower := strings.ToLower(errStr)
	return strings.Contains(lower, "text content blocks must contain non-whitespace text") ||
		strings.Contains(lower, "at least one text, image, or tool_use block is required") ||
		strings.Contains(lower, "tool_use.id: field required") ||
		strings.Contains(lower, "tool_result.tool_use_id: field required") ||
		strings.Contains(lower, "top_p must be greater than or equal to 0.95") ||
		strings.Contains(lower, "invalid `signature` in `thinking` block") ||
		strings.Contains(lower, "invalid signature in thinking block") ||
		(strings.Contains(lower, "invalid") && strings.Contains(lower, "signature") && strings.Contains(lower, "thinking"))
}

// IsAssistantPrefillUnsupportedError 检测是否为上游（如 Vertex AI / 新规范 Claude / 严格上游网关）返回的不支持末尾 assistant prefill 报错
func IsAssistantPrefillUnsupportedError(errStr string) bool {
	lower := strings.ToLower(errStr)
	return strings.Contains(lower, "does not support assistant message prefill") ||
		strings.Contains(lower, "must end with a user message") ||
		strings.Contains(lower, "ends with a user role") ||
		strings.Contains(lower, "upstream service request failed")
}

// IsMessageSizeExceededError 检测是否为单包体积超过上游限制报错（如 Vertex 30MB 限制）
func IsMessageSizeExceededError(errStr string) bool {
	lower := strings.ToLower(errStr)
	return strings.Contains(lower, "exceeds 30.000mb limit") ||
		strings.Contains(lower, "exceeds 30mb limit") ||
		(strings.Contains(lower, "message size") && strings.Contains(lower, "exceeds"))
}

// EnsureClaudeRequestCleanliness 清洗 Claude 请求中的空白 text block、空内容、空白 system 以及 thinking 模式下的 top_p 冲突，
// 防止上游 Claude / Vertex 返回 400 "messages: text content blocks must contain non-whitespace text"
// 或 "top_p must be greater than or equal to 0.95 or unset when thinking is enabled"。
func EnsureClaudeRequestCleanliness(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return data, nil
	}
	var root any
	if err := common.UnmarshalJsonStr(string(data), &root); err != nil {
		return data, nil
	}
	rootMap, ok := root.(map[string]any)
	if !ok {
		return data, nil
	}
	dirty := false

	// 1. 清洗 system 字段（字符串或 block 数组）
	if sysVal, exists := rootMap["system"]; exists && sysVal != nil {
		switch s := sysVal.(type) {
		case string:
			if strings.TrimSpace(s) == "" {
				delete(rootMap, "system")
				dirty = true
			}
		case []any:
			cleanedBlocks, mod := cleanClaudeContentBlocks(s)
			if len(cleanedBlocks) > 0 {
				rootMap["system"] = cleanedBlocks
			} else {
				delete(rootMap, "system")
			}
			if mod || len(cleanedBlocks) != len(s) {
				dirty = true
			}
		}
	}

	// 2. 清洗 messages 数组
	if msgVal, exists := rootMap["messages"]; exists && msgVal != nil {
		if messages, ok := msgVal.([]any); ok && len(messages) > 0 {
			cleanedMessages := make([]any, 0, len(messages))
			for _, item := range messages {
				msgMap, ok := item.(map[string]any)
				if !ok {
					cleanedMessages = append(cleanedMessages, item)
					continue
				}
				content := msgMap["content"]
				if content == nil {
					msgMap["content"] = "."
					dirty = true
					cleanedMessages = append(cleanedMessages, msgMap)
					continue
				}
				switch c := content.(type) {
				case string:
					if strings.TrimSpace(c) == "" {
						msgMap["content"] = "."
						dirty = true
					}
					cleanedMessages = append(cleanedMessages, msgMap)
				case []any:
					cleanedBlocks, mod := cleanClaudeContentBlocks(c)
					if len(cleanedBlocks) > 0 {
						msgMap["content"] = cleanedBlocks
					} else {
						msgMap["content"] = []any{map[string]any{"type": "text", "text": "."}}
					}
					if mod || len(cleanedBlocks) != len(c) {
						dirty = true
					}
					cleanedMessages = append(cleanedMessages, msgMap)
				default:
					msgMap["content"] = "."
					dirty = true
					cleanedMessages = append(cleanedMessages, msgMap)
				}
			}
			// 3. 严格清洗并修剪末尾的 assistant 消息：
			// 对于空内容、纯空白或占位符（如 "."、"..."）的末尾 assistant 消息，直接剔除（pop），确保对话合法以 user 消息结尾，
			// 杜绝 Google Vertex AI 报 "This model does not support assistant message prefill. The conversation must end with a user message."
			for len(cleanedMessages) > 0 {
				lastIdx := len(cleanedMessages) - 1
				lastMsg, ok := cleanedMessages[lastIdx].(map[string]any)
				if !ok {
					break
				}
				role := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", lastMsg["role"])))
				if role != "assistant" {
					break
				}

				isEmptyOrPlaceholder := false
				content := lastMsg["content"]
				if content == nil {
					isEmptyOrPlaceholder = true
				} else if cStr, isStr := content.(string); isStr {
					trimmed := strings.TrimSpace(cStr)
					if trimmed == "" || trimmed == "." || trimmed == "..." || trimmed == "。" {
						isEmptyOrPlaceholder = true
					} else {
						trimmedRight := strings.TrimRightFunc(cStr, unicode.IsSpace)
						if trimmedRight != cStr {
							lastMsg["content"] = trimmedRight
							dirty = true
						}
					}
				} else if cBlocks, isBlocks := content.([]any); isBlocks {
					if len(cBlocks) == 0 {
						isEmptyOrPlaceholder = true
					} else {
						allEmpty := true
						for bIdx := len(cBlocks) - 1; bIdx >= 0; bIdx-- {
							if bMap, bOk := cBlocks[bIdx].(map[string]any); bOk {
								bType := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", bMap["type"])))
								if bType == "text" {
									tVal, _ := bMap["text"].(string)
									trimmed := strings.TrimSpace(tVal)
									if trimmed != "" && trimmed != "." && trimmed != "..." {
										allEmpty = false
										trimmedRight := strings.TrimRightFunc(tVal, unicode.IsSpace)
										if trimmedRight != tVal {
											bMap["text"] = trimmedRight
											dirty = true
										}
									}
								} else {
									allEmpty = false
								}
							}
						}
						if allEmpty {
							isEmptyOrPlaceholder = true
						}
					}
				}

				if isEmptyOrPlaceholder {
					cleanedMessages = cleanedMessages[:lastIdx]
					dirty = true
					continue
				}

				break
			}

			if len(cleanedMessages) == 0 {
				cleanedMessages = append(cleanedMessages, map[string]any{
					"role":    "user",
					"content": "...",
				})
				dirty = true
			}

			rootMap["messages"] = cleanedMessages
		}
	}

	// 4. 校验 thinking 与 top_p 冲突：
	// Anthropic 官方规范：当 thinking 启用时，top_p 必须 >= 0.95 或直接未设置；若低于 0.95 直接删除 top_p 避免 400 报错
	if thinkingVal, hasThinking := rootMap["thinking"]; hasThinking && thinkingVal != nil {
		if tMap, ok := thinkingVal.(map[string]any); ok {
			if tType, hasType := tMap["type"].(string); hasType && tType == "enabled" {
				if topPVal, hasTopP := rootMap["top_p"]; hasTopP && topPVal != nil {
					switch p := topPVal.(type) {
					case float64:
						if p < 0.95 {
							delete(rootMap, "top_p")
							dirty = true
						}
					case int:
						if float64(p) < 0.95 {
							delete(rootMap, "top_p")
							dirty = true
						}
					}
				}
			}
		}
	}

	// 5. 清理 Anthropic 不支持的 OpenAI 专有/冗余字段
	unsupportedFields := []string{"stream_options", "reasoning_effort", "frequency_penalty", "presence_penalty", "logit_bias", "seed"}
	for _, field := range unsupportedFields {
		if _, exists := rootMap[field]; exists {
			delete(rootMap, field)
			dirty = true
		}
	}

	if !dirty {
		return data, nil
	}
	return common.Marshal(rootMap)
}

func cleanClaudeContentBlocks(blocks []any) ([]any, bool) {
	result := make([]any, 0, len(blocks))
	modifiedAny := false
	for _, raw := range blocks {
		block, ok := raw.(map[string]any)
		if !ok {
			result = append(result, raw)
			continue
		}
		bType := strings.ToLower(fmt.Sprintf("%v", block["type"]))
		if bType == "text" {
			txt := strings.TrimSpace(fmt.Sprintf("%v", block["text"]))
			if txt == "" || txt == "<nil>" || txt == "null" {
				modifiedAny = true
				continue // 移除纯空白 text block
			}
		} else if bType == "thinking" {
			sig, _ := block["signature"].(string)
			if strings.TrimSpace(sig) == "" {
				modifiedAny = true
				continue // 移除缺少 signature 的历史思考块，防止 Vertex AI / Anthropic 报 400 signature: Field required
			}
		} else if bType == "redacted_thinking" {
			data, _ := block["data"].(string)
			if strings.TrimSpace(data) == "" {
				modifiedAny = true
				continue // 移除缺少 data 的 redacted_thinking 块
			}
		} else if bType == "tool_result" {
			if trContent, has := block["content"]; has && trContent != nil {
				switch tc := trContent.(type) {
				case string:
					if strings.TrimSpace(tc) == "" {
						block["content"] = "."
						modifiedAny = true
					}
				case []any:
					innerCleaned, innerMod := cleanClaudeContentBlocks(tc)
					if innerMod {
						modifiedAny = true
					}
					if len(innerCleaned) > 0 {
						block["content"] = innerCleaned
					} else {
						block["content"] = []any{map[string]any{"type": "text", "text": "."}}
						modifiedAny = true
					}
				}
			}
		} else if bType == "image" {
			if source, ok := block["source"].(map[string]any); ok && source != nil {
				if dataStr, ok := source["data"].(string); ok && len(dataStr) > 0 {
					if newData, imgMod, err := DownscaleImageBase64IfNeeded(dataStr, DefaultSafeImageDimension); err == nil && imgMod {
						source["data"] = newData
						modifiedAny = true
					}
				}
			}
		} else if bType == "image_url" {
			if imgUrl, ok := block["image_url"].(map[string]any); ok && imgUrl != nil {
				if urlStr, ok := imgUrl["url"].(string); ok && len(urlStr) > 0 {
					if newUrl, imgMod, err := DownscaleImageBase64IfNeeded(urlStr, DefaultSafeImageDimension); err == nil && imgMod {
						imgUrl["url"] = newUrl
						modifiedAny = true
					}
				}
			}
		}
		result = append(result, block)
	}
	return result, modifiedAny
}

// StripTrailingAssistantFromRawJSON 无论内容如何，直接强行剥离 messages 末尾的所有 assistant 消息，确保以 user 消息结尾
func StripTrailingAssistantFromRawJSON(data []byte) ([]byte, bool) {
	if len(data) == 0 {
		return data, false
	}
	var root any
	if err := common.UnmarshalJsonStr(string(data), &root); err != nil {
		return data, false
	}
	rootMap, ok := root.(map[string]any)
	if !ok {
		return data, false
	}
	msgVal, exists := rootMap["messages"]
	if !exists || msgVal == nil {
		return data, false
	}
	messages, ok := msgVal.([]any)
	if !ok || len(messages) == 0 {
		return data, false
	}

	modified := false
	for len(messages) > 0 {
		lastIdx := len(messages) - 1
		if msgMap, mOk := messages[lastIdx].(map[string]any); mOk {
			role := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", msgMap["role"])))
			if role == "assistant" {
				messages = messages[:lastIdx]
				modified = true
				continue
			}
		}
		break
	}

	if !modified {
		return data, false
	}

	if len(messages) == 0 {
		messages = append(messages, map[string]any{
			"role":    "user",
			"content": "...",
		})
	}
	rootMap["messages"] = messages
	repairedBytes, err := common.Marshal(rootMap)
	if err != nil {
		return data, false
	}
	return repairedBytes, true
}

// StripGeminiThoughtSignatures 剥离 Gemini 请求体中的所有历史 thoughtSignature / thought_signature 字段（用于自愈 Corrupted thought signature 报错）
func StripGeminiThoughtSignatures(data []byte) ([]byte, bool) {
	if len(data) == 0 {
		return data, false
	}
	var root any
	if err := common.UnmarshalJsonStr(string(data), &root); err != nil {
		return data, false
	}
	if !recursiveStripGeminiThoughtSig(root) {
		return data, false
	}
	repaired, err := common.Marshal(root)
	if err != nil {
		return data, false
	}
	return repaired, true
}

func recursiveStripGeminiThoughtSig(node any) bool {
	modified := false
	switch val := node.(type) {
	case []any:
		for _, item := range val {
			if recursiveStripGeminiThoughtSig(item) {
				modified = true
			}
		}
	case map[string]any:
		for _, key := range []string{"thoughtSignature", "thought_signature"} {
			if _, exists := val[key]; exists {
				delete(val, key)
				modified = true
			}
		}
		for _, child := range val {
			if recursiveStripGeminiThoughtSig(child) {
				modified = true
			}
		}
	}
	return modified
}

// StripClaudeThinkingBlocks 剥离 Claude messages 中的历史 thinking / redacted_thinking 块（用于自愈 Invalid `signature` in `thinking` block 报错）
func StripClaudeThinkingBlocks(data []byte) ([]byte, bool) {
	if len(data) == 0 {
		return data, false
	}
	var root any
	if err := common.UnmarshalJsonStr(string(data), &root); err != nil {
		return data, false
	}
	rootMap, ok := root.(map[string]any)
	if !ok {
		return data, false
	}
	messages, ok := rootMap["messages"].([]any)
	if !ok || len(messages) == 0 {
		return data, false
	}
	modified := false
	for _, m := range messages {
		msgMap, mOk := m.(map[string]any)
		if !mOk {
			continue
		}
		blocks, bOk := msgMap["content"].([]any)
		if !bOk || len(blocks) == 0 {
			continue
		}
		filtered := make([]any, 0, len(blocks))
		for _, b := range blocks {
			bMap, isMap := b.(map[string]any)
			if !isMap {
				filtered = append(filtered, b)
				continue
			}
			bType := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", bMap["type"])))
			if bType == "thinking" || bType == "redacted_thinking" {
				modified = true
				continue
			}
			filtered = append(filtered, b)
		}
		if len(filtered) != len(blocks) {
			if len(filtered) == 0 {
				filtered = []any{map[string]any{"type": "text", "text": "."}}
			}
			msgMap["content"] = filtered
		}
	}
	if !modified {
		return data, false
	}
	repaired, err := common.Marshal(rootMap)
	if err != nil {
		return data, false
	}
	return repaired, true
}



