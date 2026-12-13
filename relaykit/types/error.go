package types

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

type OpenAIError struct {
	Message  string          `json:"message"`
	Type     string          `json:"type"`
	Param    string          `json:"param"`
	Code     any             `json:"code"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
}

type ClaudeError struct {
	Type    string `json:"type,omitempty"`
	Message string `json:"message,omitempty"`
}

type ErrorType string

const (
	ErrorTypeNewAPIError     ErrorType = "new_api_error"
	ErrorTypeOpenAIError     ErrorType = "openai_error"
	ErrorTypeClaudeError     ErrorType = "claude_error"
	ErrorTypeMidjourneyError ErrorType = "midjourney_error"
	ErrorTypeGeminiError     ErrorType = "gemini_error"
	ErrorTypeRerankError     ErrorType = "rerank_error"
	ErrorTypeUpstreamError   ErrorType = "upstream_error"
)

type ErrorCode string

const (
	ErrorCodeInvalidRequest         ErrorCode = "invalid_request"
	ErrorCodeSensitiveWordsDetected ErrorCode = "sensitive_words_detected"
	ErrorCodeViolationFeeGrokCSAM   ErrorCode = "violation_fee.grok.csam"

	// new api error
	ErrorCodeCountTokenFailed   ErrorCode = "count_token_failed"
	ErrorCodeModelPriceError    ErrorCode = "model_price_error"
	ErrorCodeInvalidApiType     ErrorCode = "invalid_api_type"
	ErrorCodeJsonMarshalFailed  ErrorCode = "json_marshal_failed"
	ErrorCodeDoRequestFailed    ErrorCode = "do_request_failed"
	ErrorCodeGetChannelFailed   ErrorCode = "get_channel_failed"
	ErrorCodeGenRelayInfoFailed ErrorCode = "gen_relay_info_failed"

	// channel error
	ErrorCodeChannelNoAvailableKey        ErrorCode = "channel:no_available_key"
	ErrorCodeChannelParamOverrideInvalid  ErrorCode = "channel:param_override_invalid"
	ErrorCodeChannelHeaderOverrideInvalid ErrorCode = "channel:header_override_invalid"
	ErrorCodeChannelModelMappedError      ErrorCode = "channel:model_mapped_error"
	ErrorCodeChannelAwsClientError        ErrorCode = "channel:aws_client_error"
	ErrorCodeChannelInvalidKey            ErrorCode = "channel:invalid_key"
	ErrorCodeChannelResponseTimeExceeded  ErrorCode = "channel:response_time_exceeded"

	// client request error
	ErrorCodeReadRequestBodyFailed ErrorCode = "read_request_body_failed"
	ErrorCodeConvertRequestFailed  ErrorCode = "convert_request_failed"
	ErrorCodeAccessDenied          ErrorCode = "access_denied"

	// request error
	ErrorCodeBadRequestBody ErrorCode = "bad_request_body"

	// response error
	ErrorCodeReadResponseBodyFailed ErrorCode = "read_response_body_failed"
	ErrorCodeBadResponseStatusCode  ErrorCode = "bad_response_status_code"
	ErrorCodeBadResponse            ErrorCode = "bad_response"
	ErrorCodeBadResponseBody        ErrorCode = "bad_response_body"
	ErrorCodeEmptyResponse          ErrorCode = "empty_response"
	ErrorCodeAwsInvokeError         ErrorCode = "aws_invoke_error"
	ErrorCodeModelNotFound          ErrorCode = "model_not_found"
	ErrorCodePromptBlocked          ErrorCode = "prompt_blocked"

	// sql error
	ErrorCodeQueryDataError  ErrorCode = "query_data_error"
	ErrorCodeUpdateDataError ErrorCode = "update_data_error"

	// quota error
	ErrorCodeInsufficientUserQuota      ErrorCode = "insufficient_user_quota"
	ErrorCodePreConsumeTokenQuotaFailed ErrorCode = "pre_consume_token_quota_failed"
)

type NewAPIError struct {
	Err            error
	RelayError     any
	skipRetry      bool
	recordErrorLog *bool
	errorType      ErrorType
	errorCode      ErrorCode
	StatusCode     int
	Metadata       json.RawMessage
	// RetryAfter is populated from an upstream Retry-After header and is not
	// serialized to clients. Controllers use it to pace channel failover.
	RetryAfter time.Duration `json:"-"`
}

// Unwrap enables errors.Is / errors.As to work with NewAPIError by exposing the underlying error.
func (e *NewAPIError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *NewAPIError) GetErrorCode() ErrorCode {
	if e == nil {
		return ""
	}
	return e.errorCode
}

func (e *NewAPIError) GetErrorType() ErrorType {
	if e == nil {
		return ""
	}
	return e.errorType
}

func (e *NewAPIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		// fallback message when underlying error is missing
		return string(e.errorCode)
	}
	if e.errorCode == ErrorCodeCountTokenFailed {
		return e.Err.Error()
	}
	return kitutil.MaskSensitiveInfo(e.Err.Error())
}

func (e *NewAPIError) ErrorWithStatusCode() string {
	if e == nil {
		return ""
	}
	msg := e.Error()
	if e.StatusCode == 0 {
		return msg
	}
	if msg == "" {
		return fmt.Sprintf("status_code=%d", e.StatusCode)
	}
	return fmt.Sprintf("status_code=%d, %s", e.StatusCode, msg)
}

func (e *NewAPIError) MaskSensitiveError() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return string(e.errorCode)
	}
	errStr := e.Err.Error()
	if e.errorCode == ErrorCodeCountTokenFailed {
		return errStr
	}
	return kitutil.MaskSensitiveInfo(errStr)
}

func (e *NewAPIError) MaskSensitiveErrorWithStatusCode() string {
	if e == nil {
		return ""
	}
	msg := e.MaskSensitiveError()
	if e.StatusCode == 0 {
		return msg
	}
	if msg == "" {
		return fmt.Sprintf("status_code=%d", e.StatusCode)
	}
	return fmt.Sprintf("status_code=%d, %s", e.StatusCode, msg)
}

func (e *NewAPIError) SetMessage(message string) {
	e.Err = errors.New(message)
	switch relayErr := e.RelayError.(type) {
	case OpenAIError:
		relayErr.Message = message
		e.RelayError = relayErr
	case ClaudeError:
		relayErr.Message = message
		e.RelayError = relayErr
	}
}

// ResetAsSensitiveWordsError 将错误归一化为标准的敏感词拦截错误（统一 400，统一 sensitive_words_detected）
func (e *NewAPIError) ResetAsSensitiveWordsError() {
	if e == nil {
		return
	}
	e.StatusCode = http.StatusBadRequest
	e.errorType = ErrorTypeNewAPIError
	e.errorCode = ErrorCodeSensitiveWordsDetected
	e.Err = errors.New("sensitive_words_detected")
	e.RelayError = OpenAIError{
		Message: "sensitive_words_detected",
		Type:    string(ErrorTypeNewAPIError),
		Code:    ErrorCodeSensitiveWordsDetected,
	}
}

func (e *NewAPIError) IsLocalUserQuotaError() bool {
	if e == nil {
		return false
	}
	if e.errorType != ErrorTypeNewAPIError {
		return false
	}
	return e.errorCode == ErrorCodeInsufficientUserQuota || e.errorCode == ErrorCodePreConsumeTokenQuotaFailed
}

func (e *NewAPIError) ToOpenAIError() OpenAIError {
	var result OpenAIError
	switch e.errorType {
	case ErrorTypeOpenAIError:
		if openAIError, ok := e.RelayError.(OpenAIError); ok {
			result = openAIError
		}
	case ErrorTypeClaudeError:
		if claudeError, ok := e.RelayError.(ClaudeError); ok {
			result = OpenAIError{
				Message: e.Error(),
				Type:    claudeError.Type,
				Param:   "",
				Code:    e.errorCode,
			}
		}
	default:
		result = OpenAIError{
			Message: e.Error(),
			Type:    string(e.errorType),
			Param:   "",
			Code:    e.errorCode,
		}
	}
	if e.errorCode != ErrorCodeCountTokenFailed {
		if !e.IsLocalUserQuotaError() {
			if e.StatusCode == http.StatusPaymentRequired || e.errorCode == ErrorCodeInsufficientUserQuota || IsUpstreamInternalErrorMessage(result.Message) || (e.StatusCode >= 500 && (e.errorType == ErrorTypeNewAPIError || e.errorType == ErrorTypeUpstreamError || IsChannelError(e))) {
				result.Message = MaskUpstreamErrorInString(result.Message)
				if result.Code == ErrorCodeInsufficientUserQuota || result.Code == string(ErrorCodeInsufficientUserQuota) {
					result.Code = "service_unavailable"
				}
			}
		}
		result.Message = kitutil.MaskSensitiveInfo(result.Message)
	}
	if result.Message == "" {
		result.Message = string(e.errorType)
	}
	return result
}

func (e *NewAPIError) ToClaudeError() ClaudeError {
	var result ClaudeError
	switch e.errorType {
	case ErrorTypeOpenAIError:
		if openAIError, ok := e.RelayError.(OpenAIError); ok {
			result = ClaudeError{
				Message: e.Error(),
				Type:    fmt.Sprintf("%v", openAIError.Code),
			}
		}
	case ErrorTypeClaudeError:
		if claudeError, ok := e.RelayError.(ClaudeError); ok {
			result = claudeError
		}
	default:
		result = ClaudeError{
			Message: e.Error(),
			Type:    string(e.errorType),
		}
	}
	if e.errorCode != ErrorCodeCountTokenFailed {
		if !e.IsLocalUserQuotaError() {
			if e.StatusCode == http.StatusPaymentRequired || e.errorCode == ErrorCodeInsufficientUserQuota || IsUpstreamInternalErrorMessage(result.Message) || (e.StatusCode >= 500 && (e.errorType == ErrorTypeNewAPIError || e.errorType == ErrorTypeUpstreamError || IsChannelError(e))) {
				result.Message = MaskUpstreamErrorInString(result.Message)
				if result.Type == string(ErrorCodeInsufficientUserQuota) {
					result.Type = "api_error"
				}
			}
		}
		result.Message = kitutil.MaskSensitiveInfo(result.Message)
	}
	if result.Message == "" {
		result.Message = string(e.errorType)
	}
	return result
}

type NewAPIErrorOptions func(*NewAPIError)

func NewError(err error, errorCode ErrorCode, ops ...NewAPIErrorOptions) *NewAPIError {
	var newErr *NewAPIError
	// 保留深层传递的 new err
	if errors.As(err, &newErr) {
		for _, op := range ops {
			op(newErr)
		}
		return newErr
	}
	e := &NewAPIError{
		Err:        err,
		RelayError: nil,
		errorType:  ErrorTypeNewAPIError,
		StatusCode: http.StatusInternalServerError,
		errorCode:  errorCode,
	}
	for _, op := range ops {
		op(e)
	}
	return e
}

func NewOpenAIError(err error, errorCode ErrorCode, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	var newErr *NewAPIError
	// 保留深层传递的 new err
	if errors.As(err, &newErr) {
		if newErr.RelayError == nil {
			openaiError := OpenAIError{
				Message: newErr.Error(),
				Type:    string(errorCode),
				Code:    errorCode,
			}
			newErr.RelayError = openaiError
		}
		for _, op := range ops {
			op(newErr)
		}
		return newErr
	}
	openaiError := OpenAIError{
		Message: err.Error(),
		Type:    string(errorCode),
		Code:    errorCode,
	}
	return WithOpenAIError(openaiError, statusCode, ops...)
}

func InitOpenAIError(errorCode ErrorCode, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	openaiError := OpenAIError{
		Type: string(errorCode),
		Code: errorCode,
	}
	return WithOpenAIError(openaiError, statusCode, ops...)
}

func NewErrorWithStatusCode(err error, errorCode ErrorCode, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	e := &NewAPIError{
		Err: err,
		RelayError: OpenAIError{
			Message: err.Error(),
			Type:    string(errorCode),
		},
		errorType:  ErrorTypeNewAPIError,
		StatusCode: statusCode,
		errorCode:  errorCode,
	}
	for _, op := range ops {
		op(e)
	}

	return e
}

func WithOpenAIError(openAIError OpenAIError, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	code, ok := openAIError.Code.(string)
	if !ok {
		if openAIError.Code != nil {
			code = fmt.Sprintf("%v", openAIError.Code)
		} else {
			code = "unknown_error"
		}
	}
	if openAIError.Type == "" {
		openAIError.Type = "upstream_error"
	}
	e := &NewAPIError{
		RelayError: openAIError,
		errorType:  ErrorTypeOpenAIError,
		StatusCode: statusCode,
		Err:        errors.New(openAIError.Message),
		errorCode:  ErrorCode(code),
	}
	// OpenRouter
	if len(openAIError.Metadata) > 0 {
		openAIError.Message = fmt.Sprintf("%s (%s)", openAIError.Message, openAIError.Metadata)
		e.Metadata = openAIError.Metadata
		e.RelayError = openAIError
		e.Err = errors.New(openAIError.Message)
	}
	for _, op := range ops {
		op(e)
	}
	return e
}

func WithClaudeError(claudeError ClaudeError, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	if claudeError.Type == "" {
		claudeError.Type = "upstream_error"
	}
	e := &NewAPIError{
		RelayError: claudeError,
		errorType:  ErrorTypeClaudeError,
		StatusCode: statusCode,
		Err:        errors.New(claudeError.Message),
		errorCode:  ErrorCode(claudeError.Type),
	}
	for _, op := range ops {
		op(e)
	}
	return e
}

func IsChannelError(err *NewAPIError) bool {
	if err == nil {
		return false
	}
	return strings.HasPrefix(string(err.errorCode), "channel:")
}

func IsSkipRetryError(err *NewAPIError) bool {
	if err == nil {
		return false
	}

	return err.skipRetry
}

func ErrOptionWithSkipRetry() NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.skipRetry = true
	}
}

func ErrOptionWithNoRecordErrorLog() NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.recordErrorLog = kitutil.GetPointer(false)
	}
}

func ErrOptionWithStatusCode(statusCode int) NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.StatusCode = statusCode
	}
}

func ErrOptionWithHideErrMsg(replaceStr string) NewAPIErrorOptions {
	return func(e *NewAPIError) {
		if kitutil.Debug.Load() {
			fmt.Printf("ErrOptionWithHideErrMsg: %s, origin error: %s", replaceStr, e.Err)
		}
		e.Err = errors.New(replaceStr)
	}
}

func IsRecordErrorLog(e *NewAPIError) bool {
	if e == nil {
		return false
	}
	if e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden {
		return false
	}
	if e.StatusCode == http.StatusServiceUnavailable || e.StatusCode == http.StatusBadRequest {
		errStr := e.Error()
		lower := strings.ToLower(errStr)
		if strings.Contains(errStr, "无可用渠道") ||
			strings.Contains(lower, "no available channel") ||
			strings.Contains(lower, "no available gemini account") ||
			strings.Contains(errStr, "渠道已禁用") ||
			strings.Contains(lower, "channel disabled") {
			return false
		}
	}
	if e.recordErrorLog == nil {
		// default to true if not set
		return true
	}
	return *e.recordErrorLog
}

const ChannelBalanceExhaustedMaskedMessage = "The service is temporarily unavailable. Please try again shortly."

// IsChannelBalanceExhaustedMessage detects whether an error message from an upstream
// channel indicates that the channel/account/group quota or balance is exhausted.
func IsChannelBalanceExhaustedMessage(msg string) bool {
	if msg == "" {
		return false
	}
	lower := strings.ToLower(msg)

	// Google Gemini 的标准 429 限流报错 "Resource has been exhausted (e.g. check quota)."
	// 以及按模型账号池冷却/每日配额限流 "All available accounts for model ... are cooling down; Daily limit: You exceeded your current quota"
	// 均属于上游并发/模型速率资源耗尽，而非账户余额不足，避免误报红为无余额。
	if (strings.Contains(lower, "resource has been exhausted") ||
		strings.Contains(lower, "resource_exhausted") ||
		strings.Contains(lower, "all available accounts") ||
		strings.Contains(lower, "are cooling down") ||
		strings.Contains(lower, "you exceeded your current quota") ||
		strings.Contains(lower, "exceeded your current quota")) &&
		!strings.Contains(lower, "balance") && !strings.Contains(lower, "credit") &&
		!strings.Contains(lower, "funds") && !strings.Contains(lower, "insufficient user quota") &&
		!strings.Contains(lower, "remaining quota") {
		return false
	}

	chineseMarkers := []string{
		"余额不足",
		"额度不足",
		"余额已用完",
		"额度已用完",
		"余额已用尽",
		"额度已用尽",
		"无可用额度",
		"可用额度不足",
		"账户余额不足",
		"账号余额不足",
		"分组余额不足",
		"当前分组余额不足",
		"渠道余额不足",
		"渠道额度不足",
		"余额不够",
		"额度不够",
		"已经欠费",
		"账号已欠费",
		"账户已欠费",
	}
	for _, m := range chineseMarkers {
		if strings.Contains(lower, m) {
			return true
		}
	}

	englishMarkers := []string{
		"payment required",
		"insufficient balance",
		"insufficient account balance",
		"insufficient funds",
		"insufficient credit",
		"insufficient credits",
		"insufficient quota",
		"insufficient_quota",
		"insufficient_user_quota",
		"insufficient_balance",
		"credit balance is too low",
		"credit balance",
		"no credits",
		"out of credits",
		"run out of credits",
		"billing hard limit",
		"balance is not enough",
		"not enough balance",
		"quota is not enough",
		"user quota is not enough",
		"not enough quota",
		"quota not enough",
		"you exceeded your current quota",
		"exceeded your current quota",
		"quota reached. please upgrade",
	}
	for _, m := range englishMarkers {
		if strings.Contains(lower, m) {
			return true
		}
	}

	hasInsufficient := strings.Contains(lower, "insufficient") || strings.Contains(lower, "exceeded") || strings.Contains(lower, "exhausted") || strings.Contains(lower, "out of") || strings.Contains(lower, "not enough")
	hasBalanceOrQuota := strings.Contains(lower, "balance") || strings.Contains(lower, "quota") || strings.Contains(lower, "credit") || strings.Contains(lower, "funds")
	if hasInsufficient && hasBalanceOrQuota {
		return true
	}

	return false
}

// IsUpstreamInternalErrorMessage 检查报错是否属于上游渠道/供应商的私有报错或限流提示，严禁透传下游
func IsUpstreamInternalErrorMessage(msg string) bool {
	if msg == "" {
		return false
	}
	if IsChannelBalanceExhaustedMessage(msg) {
		return true
	}
	lower := strings.ToLower(msg)
	upstreamMarkers := []string{
		"请求数限制",
		"最多请求",
		"1分钟内最多",
		"每分钟最多",
		"user has been banned",
		"upstream service request failed",
		"upstream service temporarily unavailable",
		"upstream error",
		"upstream connect error",
		"service temporarily unavailable, please retry later",
		"no available gemini account",
		"no available accounts",
		"dispatch exhausted",
		"rate limit reached",
		"tpm limit",
		"rpm limit",
		"requests per minute",
		"tokens per minute",
		"429 too many requests",
		"ratelimit",
		"upstream",
	}
	for _, m := range upstreamMarkers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

// MaskUpstreamErrorInString 将上游私有报错或限流脱敏替换为统一中立的默认报错，保留已有 request id
func MaskUpstreamErrorInString(msg string) string {
	if !IsUpstreamInternalErrorMessage(msg) {
		return msg
	}
	idx := strings.Index(msg, "(request id:")
	if idx != -1 {
		reqIdPart := strings.TrimSpace(msg[idx:])
		return ChannelBalanceExhaustedMaskedMessage + " " + reqIdPart
	}
	return ChannelBalanceExhaustedMaskedMessage
}

// MaskChannelBalanceInString replaces upstream channel balance error messages with a neutral,
// client-friendly unavailable message while preserving any request id already appended.
func MaskChannelBalanceInString(msg string) string {
	return MaskUpstreamErrorInString(msg)
}

