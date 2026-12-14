package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/types"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	"github.com/gin-gonic/gin"

	"gorm.io/gorm"
)

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		condition, pattern, err := buildLogLikeCondition(column, value)
		if err != nil {
			return nil, err
		}
		return tx.Where(condition, pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

func buildLogLikeCondition(column string, value string) (string, string, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		pattern, err := sanitizeClickHouseLikePattern(value)
		if err != nil {
			return "", "", err
		}
		return column + " LIKE ?", pattern, nil
	}

	pattern, err := sanitizeLikePattern(value)
	if err != nil {
		return "", "", err
	}
	likeOp := logLikeOp()
	return column + " " + likeOp + " ? ESCAPE '!'", pattern, nil
}

func sanitizeClickHouseLikePattern(input string) (string, error) {
	input = strings.ReplaceAll(input, `\`, `\\`)
	input = strings.ReplaceAll(input, `_`, `\_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}
	return input, nil
}

type Log struct {
	Id                int    `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId            int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type;index:idx_channel_type_created_at,priority:3"`
	Type              int    `json:"type" gorm:"index:idx_created_at_type;index:idx_channel_type_created_at,priority:2"`
	Content           string `json:"content"`
	Username          string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName         string `json:"token_name" gorm:"index;default:''"`
	ModelName         string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota             int    `json:"quota" gorm:"default:0"`
	PromptTokens      int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens  int    `json:"completion_tokens" gorm:"default:0"`
	UseTime           int    `json:"use_time" gorm:"default:0"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int      `json:"channel" gorm:"index;index:idx_channel_type_created_at,priority:1"`
	ChannelName       string   `json:"channel_name" gorm:"->"`
	ChannelRatio      *float64 `json:"channel_ratio,omitempty" gorm:"-"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string   `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string   `json:"other"`
	CostQuota         *int64   `json:"cost_quota,omitempty" gorm:"column:cost_quota;type:bigint"`
	ProfitQuota       *int64   `json:"profit_quota,omitempty" gorm:"column:profit_quota;type:bigint"`
	MarginPct         *float32 `json:"margin_pct,omitempty" gorm:"column:margin_pct;type:real"`
	CostMode          *string  `json:"cost_mode,omitempty" gorm:"column:cost_mode;type:varchar(16)"`
	CacheHit          *bool    `json:"cache_hit,omitempty" gorm:"column:cache_hit;type:boolean"`
	IsRetried         *bool    `json:"is_retried,omitempty" gorm:"column:is_retried;type:boolean"`
}

const maxListRequestBodyPreviewBytes = 8 << 10

func compactLogsForList(logs []*Log) {
	for _, log := range logs {
		compactLogOtherForList(log)
	}
}

func compactLogOtherForList(log *Log) {
	if log == nil || log.Other == "" || len(log.Other) <= maxListRequestBodyPreviewBytes || !strings.Contains(log.Other, `"request_body"`) {
		return
	}
	var other map[string]interface{}
	if err := common.UnmarshalJsonStr(log.Other, &other); err != nil || other == nil {
		return
	}
	requestBody, ok := other["request_body"].(map[string]interface{})
	if !ok {
		return
	}
	body, exists := requestBody["body"]
	if !exists {
		return
	}
	bodyPreview := fmt.Sprintf("%v", body)
	if len(bodyPreview) <= maxListRequestBodyPreviewBytes {
		return
	}
	requestBody["body_preview"] = truncateLoggedLogListString(bodyPreview, maxListRequestBodyPreviewBytes)
	requestBody["body_omitted"] = true
	requestBody["body_omitted_reason"] = "large request body is omitted from list response"
	delete(requestBody, "body")
	other["request_body"] = requestBody
	log.Other = common.MapToJsonStr(other)
}

func truncateLoggedLogListString(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[:limit] + "...(truncated)"
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown       = 0
	LogTypeTopup         = 1
	LogTypeConsume       = 2
	LogTypeManage        = 3
	LogTypeSystem        = 4
	LogTypeError         = 5
	LogTypeRefund        = 6
	LogTypeLogin            = 7
	LogTypeEmptyResponse    = 8  // 虚拟筛选类型：空回请求 (type=2 且 completion_tokens=0)
	LogTypeNonEmptyResponse = 9  // 虚拟筛选类型：非空回请求 (type=2 且 completion_tokens>0)
	LogTypeProfitPositive   = 10 // 虚拟筛选类型：利润正 (type=2 且 收入 > 成本)
	LogTypeProfitNegative   = 11 // 虚拟筛选类型：利润负 (type=2 且 收入 < 成本)
)

func ensureLogRequestId(log *Log) {
	if log != nil && log.RequestId == "" {
		log.RequestId = common.NewRequestId()
	}
}

func createLog(log *Log) error {
	ensureLogRequestId(log)
	return LOG_DB.Create(log).Error
}

func clickHouseLogOrder(prefix string) string {
	return prefix + "created_at desc, " + prefix + "request_id desc"
}

func assignDisplayLogIds(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].Id = startIdx + i + 1
	}
}

func formatUserLogs(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].ChannelId = 0
		logs[i].ChannelName = ""
		logs[i].ChannelRatio = nil
		logs[i].UpstreamRequestId = ""
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityUser)
	}
	assignDisplayLogIds(logs, startIdx)
}

// FormatAdminLogs removes root-only diagnostics while retaining operational
// admin_info. Root callers must not pass their results through this formatter.
func FormatAdminLogs(logs []*Log) {
	for i := range logs {
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityAdmin)
	}
}

// FormatRootLogs normalizes legacy metadata into the current scoped shape
// without removing root-only diagnostics.
func FormatRootLogs(logs []*Log) {
	for i := range logs {
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityRoot)
	}
}

func GetLogByTokenId(tokenId int, minTimestamp ...int64) (logs []*Log, err error) {
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	tx := LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId)
	if len(minTimestamp) > 0 && minTimestamp[0] > 0 {
		tx = tx.Where("created_at >= ?", minTimestamp[0])
	}
	err = tx.Order(order).Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

func RecordLog(userId int, logType int, content string) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLogWithAdminInfo stores operator metadata under other.admin_info and
// an optional, user-visible operation descriptor under other.op for localization.
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo *AuditAdminInfo, operation *AuditOperation, request ...*gin.Context) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if logType == LogTypeManage {
		var c *gin.Context
		if len(request) > 0 {
			c = request[0]
		}
		actorRole := 0
		if c != nil {
			actorRole = c.GetInt("role")
		}
		RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryOperation, Content: content, Other: AuditOther{AdminInfo: adminInfo, Op: operation}, Success: true})
		return
	}
	if len(request) > 0 && request[0] != nil {
		log.RequestId = request[0].GetString(common.RequestIdKey)
	}
	if adminInfo != nil || operation != nil {
		data, err := common.Marshal(AuditOther{AdminInfo: adminInfo, Op: operation})
		if err != nil {
			common.SysError("failed to encode log admin info: " + err.Error())
			return
		}
		log.Other = string(data)
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLoginLog writes new login events to the independent audit table.
// username 由调用方传入（登录流程已持有用户对象），避免额外的数据库查询。
// content 为英文兜底文本（用于导出）；action+params 供前端本地化渲染。
// other 包含 login_method、user_agent 等结构化信息。
func RecordLoginLog(userId, actorRole int, username string, content string, ip string, action string, params map[string]any, other AuditOther, request ...*gin.Context) {
	other.Op = &AuditOperation{Action: action, Params: params}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryLogin, Action: action, Content: content, Ip: ip, Other: other, Success: true})
}

// RecordOperationAuditLog writes new operation/security events to the audit table.
// logUserId 为日志归属者，管理审计日志应归属实际操作者；目标资源/用户放入
// action params。username 内部按 logUserId 查询。content 为英文兜底文本（供导出使用）。
// action+params 写入 Other.op，供前端本地化渲染（普通用户可见，不含敏感信息）。
// adminInfo 存放操作者身份（写入 Other.admin_info，普通用户查询时剥离）；
// auditInfo 存放路由/方法/结果等中间件兜底信息（写入 Other.audit_info，普通用户查询时剥离）。
func RecordOperationAuditLog(logUserId, actorRole int, content string, ip string, action string, params map[string]any, adminInfo *AuditAdminInfo, auditInfo *AuditRequestInfo, request ...*gin.Context) {
	username, _ := GetUsernameById(logUserId, false)
	other := AuditOther{
		Op:        &AuditOperation{Action: action, Params: params},
		AdminInfo: adminInfo,
		AuditInfo: auditInfo,
	}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	category := AuditCategoryOperation
	if adminInfo == nil {
		category = AuditCategorySecurity
	}
	status, success := 200, true
	if auditInfo != nil {
		status = auditInfo.Status
		success = auditInfo.Success
	}
	RecordAuditLog(c, AuditLog{UserId: logUserId, Username: username, ActorRole: actorRole, Category: category, Action: action, Content: content, Ip: ip, Status: status, Success: success, Other: other})
}

func RecordTopupLog(userId int, content string, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	other := NewLogOther()
	other.MergeAdmin(map[string]any{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	})
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   content,
		Ip:        callerIp,
		Other:     other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record topup log: " + err.Error())
	}
}

func shouldFilterErrorLog(channelId int, content string) bool {
	// 1. 渠道本身处于禁用状态：对已禁用渠道发起的调用报错绝不入库
	if channelId > 0 {
		channelSyncLock.RLock()
		if channelsIDM != nil {
			if ch, ok := channelsIDM[channelId]; ok && ch != nil {
				if ch.Status != common.ChannelStatusEnabled {
					channelSyncLock.RUnlock()
					return true
				}
			}
		}
		channelSyncLock.RUnlock()
	}
	lower := strings.ToLower(content)
	// 2. 403 权限/分组禁用/渠道禁用/封禁阻断
	if strings.Contains(lower, "status_code=403") {
		return true
	}
	// 3. 503 / 400 / 404 无可用渠道或账号已耗尽/未就绪/渠道已禁用
	if strings.Contains(lower, "status_code=503") || strings.Contains(lower, "status_code=400") || strings.Contains(lower, "status_code=404") {
		if strings.Contains(content, "无可用渠道") ||
			strings.Contains(lower, "no available channel") ||
			strings.Contains(lower, "no available gemini account") ||
			strings.Contains(content, "渠道已禁用") ||
			strings.Contains(lower, "channel disabled") ||
			strings.Contains(lower, "origin_task_channel_disabled") ||
			strings.Contains(content, "已被弃用") ||
			strings.Contains(lower, "model_not_found") {
			return true
		}
	}
	return false
}

// OnChannelModelHungTimeoutFunc 在单模型出现长期挂起/空输出超时（如 >=60s 且 0 输出）时触发模型级爆红与金丝雀复活。
var OnChannelModelHungTimeoutFunc func(channelId int, modelName string, useTimeSeconds int)

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other *LogOther) {
	// 401 鉴权失败、无效 Token、禁用策略或预期内无可用渠道阻断绝不入库，防止死循环垃圾流水打爆数据库 logs 表引发 502
	if (userId <= 0 && tokenId <= 0) ||
		strings.Contains(content, "status_code=401") ||
		strings.Contains(content, "Invalid token") ||
		shouldFilterErrorLog(channelId, content) {
		return
	}
	logger.LogInfo(c, fmt.Sprintf("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, common.LocalLogPreview(content)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := other.JSONString()
	// 判断是否需要记录 IP
	needRecordIp := false
	if settingMap, err := GetUserSetting(userId, false); err == nil {
		if settingMap.RecordIpLog {
			needRecordIp = true
		}
	}
	estimatedPromptTokens := 0
	if c != nil {
		if est := c.GetInt("routing_estimated_input_tokens"); est > 0 {
			estimatedPromptTokens = est
		}
	}
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeError,
		Content:          content,
		PromptTokens:     estimatedPromptTokens,
		CompletionTokens: 0,
		TokenName:        tokenName,
		ModelName:        modelName,
		Quota:            0,
		ChannelId:        channelId,
		TokenId:          tokenId,
		UseTime:          useTimeSeconds,
		IsStream:         isStream,
		Group:            group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	populateLogPrecomputedFields(log)
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int       `json:"channel_id"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	ModelName        string    `json:"model_name"`
	TokenName        string    `json:"token_name"`
	Quota            int       `json:"quota"`
	Content          string    `json:"content"`
	TokenId          int       `json:"token_id"`
	UseTimeSeconds   int       `json:"use_time_seconds"`
	IsStream         bool      `json:"is_stream"`
	Group            string    `json:"group"`
	Other            *LogOther `json:"other"`
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	if !common.LogConsumeEnabled {
		return
	}
	logger.LogInfo(c, fmt.Sprintf("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	createdAt := common.GetTimestamp()
	if c != nil {
		if mismatch := c.GetString("upstream_model_mismatch"); mismatch != "" {
			if params.Other == nil {
				params.Other = NewLogOther()
			}
			params.Other.SetAdmin("upstream_model_mismatch", mismatch)
			if respModel := c.GetString("upstream_response_model"); respModel != "" {
				params.Other.SetAdmin("upstream_response_model", respModel)
			}
		}
	}
	otherStr := params.Other.JSONString()
	// 判断是否需要记录 IP
	needRecordIp := false
	if settingMap, err := GetUserSetting(userId, false); err == nil {
		if settingMap.RecordIpLog {
			needRecordIp = true
		}
	}
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        createdAt,
		Type:             LogTypeConsume,
		Content:          params.Content,
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		TokenName:        params.TokenName,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		UseTime:          params.UseTimeSeconds,
		IsStream:         params.IsStream,
		Group:            params.Group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	populateLogPrecomputedFields(log)
	if log.CostQuota != nil && *log.CostQuota > 0 && log.ChannelId > 0 {
		go DeductChannelBalanceByCost(log.ChannelId, float64(*log.CostQuota)/500000.0)
	}
	ClearChannelBalanceExhausted(log.ChannelId)
	if log.CompletionTokens == 0 && log.UseTime >= 60 && OnChannelModelHungTimeoutFunc != nil {
		OnChannelModelHungTimeoutFunc(log.ChannelId, log.ModelName, log.UseTime)
	}
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
	if common.DataExportEnabled {
		LogQuotaData(QuotaDataLogParams{
			UserID:    userId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CreatedAt: createdAt,
			TokenUsed: params.PromptTokens + params.CompletionTokens,
			UseGroup:  params.Group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  common.NodeName,
		})
	}
}

type RecordTaskBillingLogParams struct {
	UserId    int
	LogType   int
	Content   string
	ChannelId int
	ModelName string
	Quota     int
	TokenId   int
	Group     string
	Other     *LogOther
	NodeName  string // 任务发起节点；为空时回退当前节点
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := ""
	if params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	createdAt := common.GetTimestamp()
	log := &Log{
		UserId:    params.UserId,
		Username:  username,
		CreatedAt: createdAt,
		Type:      params.LogType,
		Content:   params.Content,
		TokenName: tokenName,
		ModelName: params.ModelName,
		Quota:     params.Quota,
		ChannelId: params.ChannelId,
		TokenId:   params.TokenId,
		Group:     params.Group,
		Other:     params.Other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record task billing log: " + err.Error())
	}
	if params.LogType == LogTypeConsume && common.DataExportEnabled {
		nodeName := params.NodeName
		if nodeName == "" {
			nodeName = common.NodeName
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:    params.UserId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CreatedAt: createdAt,
			UseGroup:  params.Group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  nodeName,
		})
	}
}

func getChannelIdsByBaseURL(baseURL string) ([]int, error) {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return nil, nil
	}
	trimmedURL := strings.TrimRight(baseURL, "/")
	cleanURL := strings.TrimPrefix(trimmedURL, "https://")
	cleanURL = strings.TrimPrefix(cleanURL, "http://")
	cleanURL = strings.TrimRight(cleanURL, "/")
	lowerClean := strings.ToLower(cleanURL)
	lowerTrimmed := strings.ToLower(trimmedURL)
	targetSiteKey := ExtractCanonicalSiteKey(trimmedURL, "")

	if common.MemoryCacheEnabled && lowerClean != "" {
		channelSyncLock.RLock()
		if len(channelsIDM) > 0 {
			ids := make([]int, 0, 8)
			for id, ch := range channelsIDM {
				if ch == nil {
					continue
				}
				raw := strings.TrimSpace(ch.GetBaseURL())
				lowerRaw := strings.ToLower(strings.TrimRight(raw, "/"))
				lowerName := strings.ToLower(ch.Name)
				chSiteKey := ExtractCanonicalSiteKey(raw, "")
				if lowerRaw == lowerTrimmed ||
					strings.HasPrefix(lowerRaw, lowerTrimmed+"/") ||
					strings.Contains(lowerRaw, lowerClean) ||
					strings.Contains(lowerName, lowerClean) ||
					(targetSiteKey != "" && chSiteKey == targetSiteKey) {
					ids = append(ids, id)
				}
			}
			channelSyncLock.RUnlock()
			return ids, nil
		}
		channelSyncLock.RUnlock()
	}

	var ids []int
	pattern := "%" + cleanURL + "%"
	sitePattern := pattern
	if targetSiteKey != "" && !strings.HasPrefix(targetSiteKey, "http") {
		sitePattern = "%" + targetSiteKey + "%"
	}
	err := DB.Model(&Channel{}).
		Where("base_url = ? OR base_url = ? OR base_url LIKE ? OR base_url LIKE ? OR base_url LIKE ? OR name LIKE ?",
			baseURL, trimmedURL, trimmedURL+"/%", pattern, sitePattern, pattern).
		Pluck("id", &ids).Error
	return ids, err
}

func GetAllLogs(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, channel int, group string, requestId string, upstreamRequestId string, extra ...string) (logs []*Log, total int64, err error) {
	excludeError := len(extra) > 2 && extra[2] == "exclude_error"
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB
		if excludeError {
			tx = tx.Where("logs.type <> ?", LogTypeError)
		}
	} else if logType == LogTypeEmptyResponse {
		tx = LOG_DB.Where("logs.type = ? AND logs.completion_tokens = 0", LogTypeConsume)
	} else if logType == LogTypeNonEmptyResponse {
		tx = LOG_DB.Where("logs.type = ? AND logs.completion_tokens > 0", LogTypeConsume)
	} else if logType == LogTypeProfitPositive || logType == LogTypeProfitNegative {
		tx = LOG_DB.Where("logs.type = ?", LogTypeConsume)
		tx = applyLogProfitFilter(tx, logType == LogTypeProfitPositive, "logs.")
	} else {
		tx = LOG_DB.Where("logs.type = ?", logType)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", username); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	var code string
	if len(extra) > 0 {
		code = strings.TrimSpace(extra[0])
	}
	if code != "" {
		if logType == LogTypeUnknown {
			tx = tx.Where("logs.type = ?", LogTypeError)
		}
		statusPattern := "%status_code=" + code + "%"
		otherPattern := "%\"status_code\":" + code + "%"
		tx = tx.Where("(logs.content LIKE ? OR logs.other LIKE ?)", statusPattern, otherPattern)
	}
	var baseURL string
	if len(extra) > 1 {
		baseURL = strings.TrimSpace(extra[1])
	}
	if baseURL != "" {
		channelIDs, channelErr := getChannelIdsByBaseURL(baseURL)
		if channelErr != nil {
			return nil, 0, channelErr
		}
		if len(channelIDs) > 0 {
			tx = tx.Where("logs.channel_id IN (?)", channelIDs)
		} else {
			tx = tx.Where("1 = 0")
		}
	}
	var extraFilterKey string
	if len(extra) > 3 {
		extraFilterKey = strings.TrimSpace(extra[3])
	}
	if extraFilterKey != "" {
		ef := ParseLogExtraFiltersString(extraFilterKey)
		tx = ApplyLogExtraFilters(tx, ef, "logs.", logType)
	}
	order := "logs.created_at desc, logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	excludeTag := ""
	if excludeError {
		excludeTag = "noerr"
	}
	countKey := buildLogCountCacheKey(
		"all",
		strconv.Itoa(logType), normalizeTimestampForCountCache(startTimestamp), normalizeTimestampForCountCache(endTimestamp),
		modelName, username, tokenName, strconv.Itoa(channel), group, requestId, upstreamRequestId, code, baseURL, excludeTag, extraFilterKey,
	)
	countTx := tx.Session(&gorm.Session{})
	listTx := tx.Session(&gorm.Session{})
	fetchLogsList := func() error {
		if !common.UsingLogDatabase(common.DatabaseTypeClickHouse) && code == "" && num > 0 {
			var pageIDs []int
			if err := listTx.Model(&Log{}).Select("logs.id").Order(order).Limit(num).Offset(startIdx).Pluck("logs.id", &pageIDs).Error; err != nil {
				return err
			}
			if len(pageIDs) == 0 {
				logs = []*Log{}
				return nil
			}
			return LOG_DB.Where("logs.id IN ?", pageIDs).Order(order).Find(&logs).Error
		}
		return listTx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	}

	queryGroup := new(errgroup.Group)
	queryGroup.Go(func() error {
		var countErr error
		total, countErr = getCachedLogCount(countKey, func() (int64, error) {
			var count int64
			countErr := countTx.Model(&Log{}).Count(&count).Error
			return count, countErr
		})
		return countErr
	})
	queryGroup.Go(fetchLogsList)
	if err = queryGroup.Wait(); err != nil {
		return nil, 0, err
	}
	if num > 0 && startIdx == 0 && int64(len(logs)) < int64(num) {
		total = int64(len(logs))
		setCachedLogCount(countKey, total)
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		assignDisplayLogIds(logs, startIdx)
	}
	compactLogsForList(logs)

	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}

	if channelIds.Len() > 0 {
		var channels []struct {
			Id           int      `gorm:"column:id"`
			Name         string   `gorm:"column:name"`
			ChannelRatio *float64 `gorm:"column:channel_ratio"`
		}
		if common.MemoryCacheEnabled {
			// Cache get channel
			for _, channelId := range channelIds.Items() {
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id           int      `gorm:"column:id"`
						Name         string   `gorm:"column:name"`
						ChannelRatio *float64 `gorm:"column:channel_ratio"`
					}{
						Id:           channelId,
						Name:         cacheChannel.Name,
						ChannelRatio: cacheChannel.ChannelRatio,
					})
				}
			}
		} else {
			// Bulk query channels from DB
			if err = DB.Table("channels").Select("id, name, channel_ratio").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
				return logs, total, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		channelRatioMap := make(map[int]*float64, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
			channelRatioMap[channel.Id] = channel.ChannelRatio
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
			logs[i].ChannelRatio = channelRatioMap[logs[i].ChannelId]
		}
	}

	return logs, total, err
}

const logSearchCountLimit = 10000

func GetUserLogs(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, upstreamRequestId string, statusCode ...string) (logs []*Log, total int64, err error) {
	return getUserLogs(userId, logType, startTimestamp, endTimestamp, modelName, tokenName, startIdx, num, group, requestId, upstreamRequestId, false, statusCode...)
}

func GetUserLogsExcludeError(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, upstreamRequestId string, statusCode ...string) (logs []*Log, total int64, err error) {
	return getUserLogs(userId, logType, startTimestamp, endTimestamp, modelName, tokenName, startIdx, num, group, requestId, upstreamRequestId, true, statusCode...)
}

func getUserLogs(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, upstreamRequestId string, excludeError bool, statusCode ...string) (logs []*Log, total int64, err error) {
	if excludeError && logType == LogTypeError {
		return make([]*Log, 0), 0, nil
	}
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB.Where("logs.user_id = ?", userId)
		if excludeError {
			tx = tx.Where("logs.type <> ?", LogTypeError)
		}
	} else if logType == LogTypeEmptyResponse {
		tx = LOG_DB.Where("logs.user_id = ? and logs.type = ? and logs.completion_tokens = 0", userId, LogTypeConsume)
	} else if logType == LogTypeNonEmptyResponse {
		tx = LOG_DB.Where("logs.user_id = ? and logs.type = ? and logs.completion_tokens > 0", userId, LogTypeConsume)
	} else if logType == LogTypeProfitPositive || logType == LogTypeProfitNegative {
		tx = LOG_DB.Where("logs.user_id = ? and logs.type = ?", userId, LogTypeConsume)
		tx = applyLogProfitFilter(tx, logType == LogTypeProfitPositive, "logs.")
	} else {
		tx = LOG_DB.Where("logs.user_id = ? and logs.type = ?", userId, logType)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	var code string
	if len(statusCode) > 0 {
		code = strings.TrimSpace(statusCode[0])
	}
	if code != "" {
		if logType == LogTypeUnknown {
			tx = tx.Where("logs.type = ?", LogTypeError)
		}
		statusPattern := "%status_code=" + code + "%"
		otherPattern := "%\"status_code\":" + code + "%"
		tx = tx.Where("(logs.content LIKE ? OR logs.other LIKE ?)", statusPattern, otherPattern)
	}
	order := "logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	scope := "user"
	if excludeError {
		scope = "user_noerr"
	}
	countKey := buildLogCountCacheKey(
		scope, strconv.Itoa(userId), strconv.Itoa(logType),
		normalizeTimestampForCountCache(startTimestamp), normalizeTimestampForCountCache(endTimestamp),
		modelName, tokenName, group, requestId, upstreamRequestId, code,
	)
	countTx := tx.Session(&gorm.Session{})
	listTx := tx.Session(&gorm.Session{})
	queryGroup := new(errgroup.Group)
	queryGroup.Go(func() error {
		var countErr error
		total, countErr = getCachedLogCount(countKey, func() (int64, error) {
			var count int64
			countErr := countTx.Model(&Log{}).Limit(logSearchCountLimit).Count(&count).Error
			return count, countErr
		})
		return countErr
	})
	queryGroup.Go(func() error {
		return listTx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	})
	if err = queryGroup.Wait(); err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}

	formatUserLogs(logs, startIdx)
	compactLogsForList(logs)
	return logs, total, err
}

type Stat struct {
	Quota       int   `json:"quota"`
	CostQuota   int64 `json:"cost_quota"`
	ProfitQuota int64 `json:"profit_quota"`
	Rpm         int   `json:"rpm"`
	Tpm         int   `json:"tpm"`
	Mpm         int64 `json:"mpm"`
}

type logStatCacheItem struct {
	stat       Stat
	expiresAt  time.Time
	staleUntil time.Time
}

var (
	logStatCacheMu sync.RWMutex
	logStatCache   = make(map[string]logStatCacheItem)
	logStatGroup   singleflight.Group
)

func refreshLogStatCache(cacheKey string, logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, baseURL string, requestId string, extraEncoded string) (Stat, error) {
	val, err, _ := logStatGroup.Do(cacheKey, func() (interface{}, error) {
		res, queryErr := sumUsedQuotaFromDB(logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, baseURL, requestId, extraEncoded)
		if queryErr != nil {
			return Stat{}, queryErr
		}

		now := time.Now()
		ttl := 3 * time.Second
		staleTTL := 10 * time.Second
		isLargeRange := startTimestamp == 0 || endTimestamp == 0 || (endTimestamp-startTimestamp) > 48*3600
		if (endTimestamp > 0 && endTimestamp < now.Unix()-60) || isLargeRange {
			ttl = 30 * time.Second
			staleTTL = 120 * time.Second
		}

		logStatCacheMu.Lock()
		if prev, ok := logStatCache[cacheKey]; ok && res.Quota > 0 && res.CostQuota == 0 && res.ProfitQuota == 0 && prev.stat.Quota > 0 && prev.stat.CostQuota > 0 {
			prevCostRatio := float64(prev.stat.CostQuota) / float64(prev.stat.Quota)
			res.CostQuota = int64(math.Round(float64(res.Quota) * prevCostRatio))
			res.ProfitQuota = int64(res.Quota) - res.CostQuota
		}
		if len(logStatCache) > 512 {
			for k, v := range logStatCache {
				if now.After(v.staleUntil) {
					delete(logStatCache, k)
				}
			}
		}
		logStatCache[cacheKey] = logStatCacheItem{
			stat:       res,
			expiresAt:  now.Add(ttl),
			staleUntil: now.Add(staleTTL),
		}
		logStatCacheMu.Unlock()

		return res, nil
	})
	if err != nil {
		return Stat{}, err
	}
	return val.(Stat), nil
}

func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, extra ...string) (stat Stat, err error) {
	var baseURL string
	var requestId string
	var extraEncoded string
	if len(extra) > 0 {
		baseURL = strings.TrimSpace(extra[0])
	}
	if len(extra) > 1 {
		requestId = strings.TrimSpace(extra[1])
	}
	if len(extra) > 2 {
		extraEncoded = strings.TrimSpace(extra[2])
	}
	normStart := normalizeTimestampForCountCache(startTimestamp)
	normEnd := normalizeTimestampForCountCache(endTimestamp)
	cacheKey := fmt.Sprintf("%d:%s:%s:%s:%s:%s:%d:%s:%s:%s:%s", logType, normStart, normEnd, modelName, username, tokenName, channel, group, baseURL, requestId, extraEncoded)
	now := time.Now()

	logStatCacheMu.RLock()
	item, found := logStatCache[cacheKey]
	logStatCacheMu.RUnlock()
	if found {
		if now.Before(item.expiresAt) {
			return item.stat, nil
		}
		if now.Before(item.staleUntil) {
			go func() {
				_, _ = refreshLogStatCache(cacheKey, logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, baseURL, requestId, extraEncoded)
			}()
			return item.stat, nil
		}
	}

	return refreshLogStatCache(cacheKey, logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, baseURL, requestId, extraEncoded)
}

func applyLogStatFilters(q *gorm.DB, logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, channelIDs []int, hasBaseURL bool, requestId string, includeTimeRange bool) (*gorm.DB, error) {
	var err error
	if q, err = applyExplicitLogTextFilter(q, "username", username); err != nil {
		return nil, err
	}
	if tokenName != "" {
		q = q.Where("token_name = ?", tokenName)
	}
	if includeTimeRange {
		if startTimestamp != 0 {
			q = q.Where("created_at >= ?", startTimestamp)
		}
		if endTimestamp != 0 {
			q = q.Where("created_at <= ?", endTimestamp)
		}
	}
	if q, err = applyExplicitLogTextFilter(q, "model_name", modelName); err != nil {
		return nil, err
	}
	if channel != 0 {
		q = q.Where("channel_id = ?", channel)
	}
	if group != "" {
		q = q.Where(logGroupCol+" = ?", group)
	}
	if hasBaseURL {
		if len(channelIDs) > 0 {
			q = q.Where("channel_id IN (?)", channelIDs)
		} else {
			q = q.Where("1 = 0")
		}
	}
	if requestId != "" {
		q = q.Where("request_id = ?", requestId)
	}
	if logType == LogTypeUnknown || logType == LogTypeConsume || logType == LogTypeEmptyResponse || logType == LogTypeNonEmptyResponse || logType == LogTypeProfitPositive || logType == LogTypeProfitNegative {
		q = q.Where("type = ?", LogTypeConsume)
		if logType == LogTypeEmptyResponse {
			q = q.Where("completion_tokens = 0")
		} else if logType == LogTypeNonEmptyResponse {
			q = q.Where("completion_tokens > 0")
		} else if logType == LogTypeProfitPositive || logType == LogTypeProfitNegative {
			q = applyLogProfitFilter(q, logType == LogTypeProfitPositive, "")
		}
	} else {
		q = q.Where("type = ?", logType)
	}
	return q, nil
}

func sumUsedQuotaFromDB(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, extra ...string) (stat Stat, err error) {
	var baseURL string
	var requestId string
	var extraEncoded string
	if len(extra) > 0 {
		baseURL = strings.TrimSpace(extra[0])
	}
	if len(extra) > 1 {
		requestId = strings.TrimSpace(extra[1])
	}
	if len(extra) > 2 {
		extraEncoded = strings.TrimSpace(extra[2])
	}
	ef := ParseLogExtraFiltersString(extraEncoded)

	var (
		channelIDs []int
		hasBaseURL bool
	)
	if baseURL != "" {
		hasBaseURL = true
		var channelErr error
		channelIDs, channelErr = getChannelIdsByBaseURL(baseURL)
		if channelErr != nil {
			return stat, channelErr
		}
	}

	tx, err := applyLogStatFilters(
		LOG_DB.Table("logs").Select("COALESCE(sum(quota), 0) quota"),
		logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, channelIDs, hasBaseURL, requestId, true,
	)
	if err != nil {
		return stat, err
	}
	if !ef.IsEmpty() {
		tx = ApplyLogExtraFilters(tx, ef, "", logType)
	}

	rpmTpmQuery, err := applyLogStatFilters(
		LOG_DB.Table("logs").Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm, COALESCE(sum(quota), 0) mpm"),
		logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, channelIDs, hasBaseURL, requestId, false,
	)
	if err != nil {
		return stat, err
	}
	if !ef.IsEmpty() {
		rpmTpmQuery = ApplyLogExtraFilters(rpmTpmQuery, ef, "", logType)
	}
	// 只统计最近60秒的rpm、tpm和mpm
	rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	// 独立构建 costQuery，避免与 tx 共享 GORM Statement 导致并发 Scan 报错
	costQuery, err := applyLogStatFilters(
		LOG_DB.Table("logs"),
		logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, channelIDs, hasBaseURL, requestId, true,
	)
	if err != nil {
		return stat, err
	}
	if !ef.IsEmpty() {
		costQuery = ApplyLogExtraFilters(costQuery, ef, "", logType)
	}

	var (
		rateStat struct {
			Rpm int
			Tpm int
			Mpm int64
		}
		costQuota int64
		wg        sync.WaitGroup
		quotaErr  error
		rateErr   error
		costErr   error
	)

	wg.Add(3)
	go func() {
		defer wg.Done()
		if err := tx.Scan(&stat).Error; err != nil {
			common.SysError("failed to query log stat: " + err.Error())
			quotaErr = errors.New("查询统计数据失败")
		}
	}()

	go func() {
		defer wg.Done()
		if err := rpmTpmQuery.Scan(&rateStat).Error; err != nil {
			common.SysError("failed to query rpm/tpm stat: " + err.Error())
			rateErr = errors.New("查询统计数据失败")
		}
	}()

	go func() {
		defer wg.Done()
		c, err := computeLogGroupCostQuota(costQuery, startTimestamp, endTimestamp)
		if err != nil {
			common.SysError("failed to compute log cost stat: " + err.Error())
			costErr = err
			return
		}
		costQuota = c
	}()

	wg.Wait()

	if quotaErr != nil {
		return stat, quotaErr
	}
	if rateErr != nil {
		return stat, rateErr
	}

	stat.Rpm = rateStat.Rpm
	stat.Tpm = rateStat.Tpm
	stat.Mpm = rateStat.Mpm
	if costErr == nil {
		stat.CostQuota = costQuota
		stat.ProfitQuota = int64(stat.Quota) - costQuota
	}

	return stat, nil
}

type logChannelCostSnapshot struct {
	expiresAt       time.Time
	channelRatioMap map[int]float64
	channelBaseURL  map[int]string
	channelTypeMap  map[int]int
	groupRatioMap   map[string]float64
}

var (
	logCostMetaMu       sync.RWMutex
	logCostMetaSnapshot logChannelCostSnapshot
)

// InvalidateLogCostMetaCache 清除日志成本元数据及统计缓存（在渠道模型成本规则变更时调用）
func InvalidateLogCostMetaCache() {
	logCostMetaMu.Lock()
	logCostMetaSnapshot.expiresAt = time.Time{}
	logCostMetaMu.Unlock()

	logStatCacheMu.Lock()
	logStatCache = make(map[string]logStatCacheItem)
	logStatCacheMu.Unlock()
}

func getLogCostMetaSnapshot() (logChannelCostSnapshot, error) {
	now := time.Now()
	logCostMetaMu.RLock()
	snap := logCostMetaSnapshot
	logCostMetaMu.RUnlock()
	if snap.channelRatioMap != nil && now.Before(snap.expiresAt) {
		return snap, nil
	}

	cleanURL := func(raw string) string {
		u := strings.ToLower(strings.TrimSpace(raw))
		u = strings.TrimPrefix(u, "http://")
		u = strings.TrimPrefix(u, "https://")
		return strings.TrimRight(u, "/")
	}

	var chRows []struct {
		Id           int      `gorm:"column:id"`
		Type         int      `gorm:"column:type"`
		BaseURL      *string  `gorm:"column:base_url"`
		ChannelRatio *float64 `gorm:"column:channel_ratio"`
	}
	if err := DB.Table("channels").Select("id, type, base_url, channel_ratio").Scan(&chRows).Error; err != nil {
		return logChannelCostSnapshot{}, err
	}

	ratioMap := make(map[int]float64, len(chRows))
	baseURLMap := make(map[int]string, len(chRows))
	typeMap := make(map[int]int, len(chRows))
	for _, ch := range chRows {
		typeMap[ch.Id] = ch.Type
		if ch.ChannelRatio != nil && *ch.ChannelRatio >= 0 {
			ratioMap[ch.Id] = *ch.ChannelRatio
		}
		if ch.BaseURL != nil {
			cu := cleanURL(*ch.BaseURL)
			if cu != "" {
				baseURLMap[ch.Id] = cu
			}
		}
	}

	grpMap := make(map[string]float64)
	var optRow struct {
		Value string `gorm:"column:value"`
	}
	if err := DB.Table("options").Select("value").Where("key = ?", "GroupRatio").Take(&optRow).Error; err == nil && optRow.Value != "" {
		_ = json.Unmarshal([]byte(optRow.Value), &grpMap)
	}

	newSnap := logChannelCostSnapshot{
		expiresAt:       now.Add(30 * time.Second),
		channelRatioMap: ratioMap,
		channelBaseURL:  baseURLMap,
		channelTypeMap:  typeMap,
		groupRatioMap:   grpMap,
	}

	logCostMetaMu.Lock()
	logCostMetaSnapshot = newSnap
	logCostMetaMu.Unlock()
	return newSnap, nil
}

type dayGroupRatioKey struct {
	dayBucket int64
	groupName string
}

type dayGroupRatioEntry struct {
	ratio     float64
	expiresAt time.Time
}

var (
	dayGroupRatioMu    sync.RWMutex
	dayGroupRatioCache = make(map[dayGroupRatioKey]dayGroupRatioEntry)
)

func parseGroupRatioFromOther(otherStr string) (float64, bool) {
	if otherStr == "" {
		return 0, false
	}
	var parsed struct {
		GroupRatio json.RawMessage `json:"group_ratio"`
	}
	if json.Unmarshal([]byte(otherStr), &parsed) != nil || len(parsed.GroupRatio) == 0 {
		return 0, false
	}
	var f float64
	if json.Unmarshal(parsed.GroupRatio, &f) == nil && f > 0 {
		return f, true
	}
	var s string
	if json.Unmarshal(parsed.GroupRatio, &s) == nil && s != "" {
		if pf, err := strconv.ParseFloat(s, 64); err == nil && pf > 0 {
			return pf, true
		}
	}
	return 0, false
}

func resolveLogGroupRatioFromSample(groupName string, startTimestamp int64, endTimestamp int64, fallback map[string]float64) float64 {
	if groupName != "" {
		q := LOG_DB.Table("logs").Select("other").Where("type = ? AND "+logGroupCol+" = ?", LogTypeConsume, groupName)
		if startTimestamp != 0 {
			q = q.Where("created_at >= ?", startTimestamp)
		}
		if endTimestamp != 0 {
			q = q.Where("created_at <= ?", endTimestamp)
		}
		var otherStr string
		if err := q.Order("created_at DESC").Limit(1).Scan(&otherStr).Error; err == nil {
			if r, ok := parseGroupRatioFromOther(otherStr); ok {
				return r
			}
		}
	}
	if fallback != nil {
		if r, ok := fallback[groupName]; ok && r > 0 {
			return r
		}
	}
	return 1.0
}

func resolveDayGroupRatios(keys []dayGroupRatioKey, fallback map[string]float64) map[dayGroupRatioKey]float64 {
	now := time.Now()
	todayBucket := now.Unix() / 86400
	result := make(map[dayGroupRatioKey]float64, len(keys))
	var missing []dayGroupRatioKey

	dayGroupRatioMu.RLock()
	for _, k := range keys {
		if entry, ok := dayGroupRatioCache[k]; ok && (entry.expiresAt.IsZero() || now.Before(entry.expiresAt)) {
			result[k] = entry.ratio
		} else {
			missing = append(missing, k)
		}
	}
	dayGroupRatioMu.RUnlock()

	if len(missing) == 0 {
		return result
	}

	var mu sync.Mutex
	var g errgroup.Group
	g.SetLimit(8)
	for _, k := range missing {
		key := k
		g.Go(func() error {
			dayStart := key.dayBucket * 86400
			dayEnd := dayStart + 86400 - 1
			r := resolveLogGroupRatioFromSample(key.groupName, dayStart, dayEnd, fallback)
			var exp time.Time
			if key.dayBucket >= todayBucket-1 {
				exp = now.Add(60 * time.Second)
			}
			mu.Lock()
			result[key] = r
			mu.Unlock()

			dayGroupRatioMu.Lock()
			if len(dayGroupRatioCache) > 4096 {
				for ck, cv := range dayGroupRatioCache {
					if !cv.expiresAt.IsZero() && now.After(cv.expiresAt) {
						delete(dayGroupRatioCache, ck)
					}
				}
			}
			dayGroupRatioCache[key] = dayGroupRatioEntry{
				ratio:     r,
				expiresAt: exp,
			}
			dayGroupRatioMu.Unlock()
			return nil
		})
	}
	_ = g.Wait()
	return result
}

func matchSourceModelCostRule(rules []SourceModelCostRule, channelId int, groupName string, modelName string) *SourceModelCostRule {
	if len(rules) == 0 {
		return nil
	}
	targetModel := strings.ToLower(strings.TrimSpace(modelName))
	chKey := fmt.Sprintf("ch#%d", channelId)
	chGroupKey := fmt.Sprintf("ch#%d-%s", channelId, groupName)
	matchesModel := func(list []string) bool {
		for _, m := range list {
			cm := strings.ToLower(strings.TrimSpace(m))
			if cm == "*" || (targetModel != "" && cm == targetModel) {
				return true
			}
		}
		return false
	}
	// Pass 0: 渠道专属规则 ch#<id> / ch#<id>-<group>
	for i := range rules {
		g := strings.TrimSpace(rules[i].Group)
		if (g == chKey || g == chGroupKey) && matchesModel(rules[i].Models) {
			return &rules[i]
		}
	}
	// Pass 1: 精确分组规则
	for i := range rules {
		if strings.TrimSpace(rules[i].Group) == groupName && matchesModel(rules[i].Models) {
			return &rules[i]
		}
	}
	// Pass 2: 通用分组 "*"
	for i := range rules {
		if strings.TrimSpace(rules[i].Group) == "*" && matchesModel(rules[i].Models) {
			return &rules[i]
		}
	}
	return nil
}

func applyLogProfitFilter(tx *gorm.DB, isPositive bool, prefix string) *gorm.DB {
	meta, err := getLogCostMetaSnapshot()
	if err != nil {
		if isPositive {
			return tx.Where(prefix + "quota > 0")
		}
		return tx.Where("1 = 0")
	}
	profiles := GetCachedUpstreamSourceProfiles()

	cleanURL := func(raw string) string {
		u := strings.ToLower(strings.TrimSpace(raw))
		u = strings.TrimPrefix(u, "http://")
		u = strings.TrimPrefix(u, "https://")
		return strings.TrimRight(u, "/")
	}

	normalizedProfiles := make(map[string]SourceCostProfile, len(profiles))
	for k, p := range profiles {
		cu := cleanURL(k)
		if cu != "" {
			normalizedProfiles[cu] = p
		}
	}

	resolveSourceProfile := func(channelId int) (SourceCostProfile, bool) {
		if cu := meta.channelBaseURL[channelId]; cu != "" {
			if p, ok := normalizedProfiles[cu]; ok {
				return p, true
			}
		}
		if ctype, ok := meta.channelTypeMap[channelId]; ok {
			if p, ok := normalizedProfiles[fmt.Sprintf("channel-type-%d", ctype)]; ok {
				return p, true
			}
		}
		return SourceCostProfile{}, false
	}

	resolveCostRatio := func(channelId int, groupName string) (float64, bool) {
		if cr, ok := meta.channelRatioMap[channelId]; ok {
			return cr, true
		}
		if profile, ok := resolveSourceProfile(channelId); ok {
			if profile.ChannelCostRatios != nil {
				if cr, ok := profile.ChannelCostRatios[channelId]; ok && cr >= 0 {
					return cr, true
				}
			}
			if profile.GroupCostRatios != nil {
				if cr, ok := profile.GroupCostRatios[groupName]; ok && cr >= 0 {
					return cr, true
				}
			}
			if profile.DefaultCostRatio > 0 {
				return profile.DefaultCostRatio, true
			}
		}
		return 0, false
	}

	groupCol := prefix + logGroupCol
	chCol := prefix + "channel_id"
	quotaCol := prefix + "quota"
	promptCol := prefix + "prompt_tokens"
	compCol := prefix + "completion_tokens"
	modelCol := prefix + "model_name"

	// 构建分组倍率 SQL CASE 表达式（供按比例/按量规则在 SQL 中直接比较）
	var groupRatioArgs []any
	var groupCaseParts []string
	groupCaseParts = append(groupCaseParts, "CASE")
	for g, r := range meta.groupRatioMap {
		if r > 0 {
			groupCaseParts = append(groupCaseParts, fmt.Sprintf("WHEN %s = ? THEN %.8f", groupCol, r))
			groupRatioArgs = append(groupRatioArgs, g)
		}
	}
	groupCaseParts = append(groupCaseParts, "ELSE 1.0 END")
	groupRatioExpr := "(" + strings.Join(groupCaseParts, " ") + ")"

	var orClauses []string
	var orArgs []any
	var alwaysPositiveChIDs []int
	var knownChIDs []int

	for chID := range meta.channelTypeMap {
		knownChIDs = append(knownChIDs, chID)
		prof, hasProf := resolveSourceProfile(chID)

		if hasProf && len(prof.ModelCostRules) > 0 {
			// 存在模型单价/独立倍率规则：在 SQL 中按优先级构建 CASE costExpr
			chKey := fmt.Sprintf("ch#%d", chID)
			chPrefix := chKey + "-"
			var orderedRules []SourceModelCostRule
			// Pass 0: ch#<id> / ch#<id>-<group>
			for _, r := range prof.ModelCostRules {
				g := strings.TrimSpace(r.Group)
				if g == chKey || strings.HasPrefix(g, chPrefix) {
					orderedRules = append(orderedRules, r)
				}
			}
			// Pass 1: 精确分组
			for _, r := range prof.ModelCostRules {
				g := strings.TrimSpace(r.Group)
				if g != "*" && !strings.HasPrefix(g, "ch#") {
					orderedRules = append(orderedRules, r)
				}
			}
			// Pass 2: 通用 "*"
			for _, r := range prof.ModelCostRules {
				if strings.TrimSpace(r.Group) == "*" {
					orderedRules = append(orderedRules, r)
				}
			}

			var whenParts []string
			var whenArgs []any
			for _, r := range orderedRules {
				var conds []string
				g := strings.TrimSpace(r.Group)
				if strings.HasPrefix(g, chPrefix) {
					conds = append(conds, groupCol+" = ?")
					whenArgs = append(whenArgs, strings.TrimPrefix(g, chPrefix))
				} else if g != chKey && g != "*" && g != "" {
					conds = append(conds, groupCol+" = ?")
					whenArgs = append(whenArgs, g)
				}

				hasWildcardModel := false
				var models []string
				for _, m := range r.Models {
					cm := strings.ToLower(strings.TrimSpace(m))
					if cm == "*" {
						hasWildcardModel = true
						break
					}
					if cm != "" {
						models = append(models, cm)
					}
				}
				if !hasWildcardModel {
					if len(models) == 0 {
						continue
					}
					conds = append(conds, fmt.Sprintf("LOWER(TRIM(%s)) IN (?)", modelCol))
					whenArgs = append(whenArgs, models)
				}

				var costExpr string
				switch r.Mode {
				case "per_call":
					if r.Price >= 0 {
						costExpr = fmt.Sprintf("%.6f", r.Price*500000.0)
					}
				case "per_token":
					if r.InputPrice > 0 || r.OutputPrice > 0 {
						costExpr = fmt.Sprintf("((%s * %.8f + %s * %.8f) * 0.5)", promptCol, r.InputPrice, compCol, r.OutputPrice)
					}
				case "ratio":
					if r.CostRatio >= 0 {
						costExpr = fmt.Sprintf("(%s * %.8f / %s)", quotaCol, r.CostRatio, groupRatioExpr)
						whenArgs = append(whenArgs, groupRatioArgs...)
					}
				}
				if costExpr == "" {
					continue
				}
				if len(conds) == 0 {
					conds = append(conds, "1 = 1")
				}
				whenParts = append(whenParts, fmt.Sprintf("WHEN %s THEN %s", strings.Join(conds, " AND "), costExpr))
			}

			fallbackExpr := "0"
			if cr, ok := resolveCostRatio(chID, ""); ok && cr > 0 {
				fallbackExpr = fmt.Sprintf("(%s * %.8f / %s)", quotaCol, cr, groupRatioExpr)
				whenArgs = append(whenArgs, groupRatioArgs...)
			}
			if len(whenParts) > 0 {
				caseExpr := "CASE " + strings.Join(whenParts, " ") + " ELSE " + fallbackExpr + " END"
				op := ">"
				if !isPositive {
					op = "<"
				}
				orClauses = append(orClauses, fmt.Sprintf("(%s = ? AND %s %s (%s))", chCol, quotaCol, op, caseExpr))
				orArgs = append(orArgs, chID)
				orArgs = append(orArgs, whenArgs...)
				continue
			}
		}

		// 无模型级规则：按分组对比 costRatio 与 groupRatio
		allGroups := make(map[string]struct{}, len(meta.groupRatioMap))
		for g := range meta.groupRatioMap {
			allGroups[g] = struct{}{}
		}
		if hasProf && prof.GroupCostRatios != nil {
			for g := range prof.GroupCostRatios {
				allGroups[g] = struct{}{}
			}
		}

		var posGroups, negGroups, nonPosGroups, nonNegGroups []string
		for g := range allGroups {
			gr := meta.groupRatioMap[g]
			if gr <= 0 {
				gr = 1.0
			}
			cr, hasCost := resolveCostRatio(chID, g)
			if !hasCost || cr == 0 {
				posGroups = append(posGroups, g)
				nonNegGroups = append(nonNegGroups, g)
				continue
			}
			if cr < gr {
				posGroups = append(posGroups, g)
				nonNegGroups = append(nonNegGroups, g)
			} else if cr > gr {
				negGroups = append(negGroups, g)
				nonPosGroups = append(nonPosGroups, g)
			} else {
				nonPosGroups = append(nonPosGroups, g)
				nonNegGroups = append(nonNegGroups, g)
			}
		}

		defaultCost, hasDefCost := resolveCostRatio(chID, "")
		defIsPos := !hasDefCost || defaultCost < 1.0
		defIsNeg := hasDefCost && defaultCost > 1.0

		if isPositive {
			if defIsPos {
				if len(nonPosGroups) == 0 {
					alwaysPositiveChIDs = append(alwaysPositiveChIDs, chID)
				} else {
					orClauses = append(orClauses, fmt.Sprintf("(%s = ? AND %s > 0 AND %s NOT IN (?))", chCol, quotaCol, groupCol))
					orArgs = append(orArgs, chID, nonPosGroups)
				}
			} else if len(posGroups) > 0 {
				orClauses = append(orClauses, fmt.Sprintf("(%s = ? AND %s > 0 AND %s IN (?))", chCol, quotaCol, groupCol))
				orArgs = append(orArgs, chID, posGroups)
			}
		} else {
			if defIsNeg {
				if len(nonNegGroups) == 0 {
					orClauses = append(orClauses, fmt.Sprintf("(%s = ? AND %s > 0)", chCol, quotaCol))
					orArgs = append(orArgs, chID)
				} else {
					orClauses = append(orClauses, fmt.Sprintf("(%s = ? AND %s > 0 AND %s NOT IN (?))", chCol, quotaCol, groupCol))
					orArgs = append(orArgs, chID, nonNegGroups)
				}
			} else if len(negGroups) > 0 {
				orClauses = append(orClauses, fmt.Sprintf("(%s = ? AND %s > 0 AND %s IN (?))", chCol, quotaCol, groupCol))
				orArgs = append(orArgs, chID, negGroups)
			}
		}
	}

	if len(alwaysPositiveChIDs) > 0 {
		orClauses = append(orClauses, fmt.Sprintf("(%s IN (?) AND %s > 0)", chCol, quotaCol))
		orArgs = append(orArgs, alwaysPositiveChIDs)
	}
	if isPositive && len(knownChIDs) > 0 {
		orClauses = append(orClauses, fmt.Sprintf("(%s NOT IN (?) AND %s > 0)", chCol, quotaCol))
		orArgs = append(orArgs, knownChIDs)
	} else if isPositive {
		orClauses = append(orClauses, fmt.Sprintf("(%s > 0)", quotaCol))
	}

	if len(orClauses) == 0 {
		return tx.Where("1 = 0")
	}
	return tx.Where("("+strings.Join(orClauses, " OR ")+")", orArgs...)
}

func computeLogGroupCostQuota(costQuery *gorm.DB, startTimestamp int64, endTimestamp int64) (int64, error) {
	meta, err := getLogCostMetaSnapshot()
	if err != nil {
		return 0, err
	}
	profiles := GetCachedUpstreamSourceProfiles()

	cleanURL := func(raw string) string {
		u := strings.ToLower(strings.TrimSpace(raw))
		u = strings.TrimPrefix(u, "http://")
		u = strings.TrimPrefix(u, "https://")
		return strings.TrimRight(u, "/")
	}

	normalizedProfiles := make(map[string]SourceCostProfile, len(profiles))
	for k, p := range profiles {
		cu := cleanURL(k)
		if cu != "" {
			normalizedProfiles[cu] = p
		}
	}

	resolveSourceProfile := func(channelId int) (SourceCostProfile, bool) {
		if cu := meta.channelBaseURL[channelId]; cu != "" {
			if p, ok := normalizedProfiles[cu]; ok {
				return p, true
			}
		}
		if ctype, ok := meta.channelTypeMap[channelId]; ok {
			if p, ok := normalizedProfiles[fmt.Sprintf("channel-type-%d", ctype)]; ok {
				return p, true
			}
		}
		return SourceCostProfile{}, false
	}

	ruleChannelSet := make(map[int]bool)
	var ruleChannelIDs []int
	for chID := range meta.channelTypeMap {
		if prof, ok := resolveSourceProfile(chID); ok && len(prof.ModelCostRules) > 0 {
			ruleChannelSet[chID] = true
			ruleChannelIDs = append(ruleChannelIDs, chID)
		}
	}

	type groupedRow struct {
		DayBucket  int64  `gorm:"column:day_bucket"`
		ChannelId  int    `gorm:"column:channel_id"`
		GroupName  string `gorm:"column:group_name"`
		TotalQuota int64  `gorm:"column:total_quota"`
	}

	isLargeRange := common.UsingLogDatabase(common.DatabaseTypePostgreSQL) &&
		(startTimestamp == 0 || endTimestamp == 0 || (endTimestamp-startTimestamp) > 48*3600)

	// 克隆独立查询实例，避免 baseQuery 与 ruleCostQuery 共享 gorm.Statement
	var ruleCostQuery *gorm.DB
	baseQuery := costQuery.Session(&gorm.Session{})
	if len(ruleChannelIDs) > 0 {
		ruleCostQuery = costQuery.Session(&gorm.Session{}).Where("channel_id IN (?)", ruleChannelIDs)
		baseQuery = baseQuery.Where("channel_id NOT IN (?)", ruleChannelIDs)
	}
	var rows []groupedRow
	if isLargeRange {
		// 大时间范围按天分桶聚合，仍命中 idx_logs_consume_created_cover 覆盖索引，同时避免跨天调价导致倍率失真
		err = baseQuery.Select(fmt.Sprintf("(created_at / 86400) AS day_bucket, channel_id, %s AS group_name, COALESCE(SUM(quota), 0) AS total_quota", logGroupCol)).
			Group(fmt.Sprintf("(created_at / 86400), channel_id, %s", logGroupCol)).
			Scan(&rows).Error
	} else {
		// 短时间范围直接按 (channel_id, group) 聚合（~20ms）
		err = baseQuery.Select(fmt.Sprintf("0 AS day_bucket, channel_id, %s AS group_name, COALESCE(SUM(quota), 0) AS total_quota", logGroupCol)).
			Group(fmt.Sprintf("channel_id, %s", logGroupCol)).
			Scan(&rows).Error
	}
	if err != nil {
		return 0, err
	}

	type ruleGroupedRow struct {
		DayBucket        int64  `gorm:"column:day_bucket"`
		ChannelId        int    `gorm:"column:channel_id"`
		GroupName        string `gorm:"column:group_name"`
		ModelName        string `gorm:"column:model_name"`
		ReqCount         int64  `gorm:"column:req_count"`
		TotalQuota       int64  `gorm:"column:total_quota"`
		PromptTokens     int64  `gorm:"column:prompt_tokens"`
		CompletionTokens int64  `gorm:"column:completion_tokens"`
	}
	var ruleRows []ruleGroupedRow
	if ruleCostQuery != nil {
		if isLargeRange {
			err = ruleCostQuery.Select(fmt.Sprintf("(created_at / 86400) AS day_bucket, channel_id, %s AS group_name, model_name, COUNT(*) AS req_count, COALESCE(SUM(quota), 0) AS total_quota, COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, COALESCE(SUM(completion_tokens), 0) AS completion_tokens", logGroupCol)).
				Group(fmt.Sprintf("(created_at / 86400), channel_id, %s, model_name", logGroupCol)).
				Scan(&ruleRows).Error
		} else {
			err = ruleCostQuery.Select(fmt.Sprintf("0 AS day_bucket, channel_id, %s AS group_name, model_name, COUNT(*) AS req_count, COALESCE(SUM(quota), 0) AS total_quota, COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, COALESCE(SUM(completion_tokens), 0) AS completion_tokens", logGroupCol)).
				Group(fmt.Sprintf("channel_id, %s, model_name", logGroupCol)).
				Scan(&ruleRows).Error
		}
		if err != nil {
			return 0, err
		}
	}

	resolveCostRatio := func(channelId int, groupName string) (float64, bool) {
		if cr, ok := meta.channelRatioMap[channelId]; ok {
			return cr, true
		}
		if profile, ok := resolveSourceProfile(channelId); ok {
			if profile.ChannelCostRatios != nil {
				if cr, ok := profile.ChannelCostRatios[channelId]; ok && cr >= 0 {
					return cr, true
				}
			}
			if profile.GroupCostRatios != nil {
				if cr, ok := profile.GroupCostRatios[groupName]; ok && cr >= 0 {
					return cr, true
				}
			}
			if profile.DefaultCostRatio > 0 {
				return profile.DefaultCostRatio, true
			}
		}
		return 0, false
	}

	var dayGroupRatios map[dayGroupRatioKey]float64
	if isLargeRange {
		keySet := make(map[dayGroupRatioKey]struct{})
		for _, r := range rows {
			if r.TotalQuota <= 0 {
				continue
			}
			if _, ok := resolveCostRatio(r.ChannelId, r.GroupName); ok {
				keySet[dayGroupRatioKey{dayBucket: r.DayBucket, groupName: r.GroupName}] = struct{}{}
			}
		}
		for _, r := range ruleRows {
			if r.TotalQuota <= 0 {
				continue
			}
			keySet[dayGroupRatioKey{dayBucket: r.DayBucket, groupName: r.GroupName}] = struct{}{}
		}
		keys := make([]dayGroupRatioKey, 0, len(keySet))
		for k := range keySet {
			keys = append(keys, k)
		}
		dayGroupRatios = resolveDayGroupRatios(keys, meta.groupRatioMap)
	}

	resolvedGroupRatios := make(map[string]float64)
	getGroupRatio := func(dayBucket int64, groupName string) float64 {
		if isLargeRange {
			gr := dayGroupRatios[dayGroupRatioKey{dayBucket: dayBucket, groupName: groupName}]
			if gr <= 0 {
				return 1.0
			}
			return gr
		}
		if gr, ok := resolvedGroupRatios[groupName]; ok {
			return gr
		}
		gr := resolveLogGroupRatioFromSample(groupName, startTimestamp, endTimestamp, meta.groupRatioMap)
		resolvedGroupRatios[groupName] = gr
		return gr
	}

	var totalCost float64
	for _, r := range rows {
		if r.TotalQuota <= 0 {
			continue
		}
		costRatio, hasCost := resolveCostRatio(r.ChannelId, r.GroupName)
		if !hasCost {
			continue
		}
		groupRatio := getGroupRatio(r.DayBucket, r.GroupName)
		totalCost += (float64(r.TotalQuota) / groupRatio) * costRatio
	}

	for _, r := range ruleRows {
		if prof, ok := resolveSourceProfile(r.ChannelId); ok {
			if rule := matchSourceModelCostRule(prof.ModelCostRules, r.ChannelId, r.GroupName, r.ModelName); rule != nil {
				switch rule.Mode {
				case "per_call":
					if rule.Price >= 0 {
						totalCost += float64(r.ReqCount) * rule.Price * 500000.0
						continue
					}
				case "per_token":
					if rule.InputPrice > 0 || rule.OutputPrice > 0 {
						totalCost += ((float64(r.PromptTokens)*rule.InputPrice + float64(r.CompletionTokens)*rule.OutputPrice) / 1_000_000.0) * 500000.0
						continue
					}
				case "ratio":
					if rule.CostRatio >= 0 {
						groupRatio := getGroupRatio(r.DayBucket, r.GroupName)
						totalCost += (float64(r.TotalQuota) / groupRatio) * rule.CostRatio
						continue
					}
				}
			}
		}
		if r.TotalQuota <= 0 {
			continue
		}
		costRatio, hasCost := resolveCostRatio(r.ChannelId, r.GroupName)
		if !hasCost {
			continue
		}
		groupRatio := getGroupRatio(r.DayBucket, r.GroupName)
		totalCost += (float64(r.TotalQuota) / groupRatio) * costRatio
	}

	_ = ruleChannelSet
	return int64(math.Round(totalCost)), nil
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	if logType == LogTypeEmptyResponse {
		tx = tx.Where("completion_tokens = 0")
	} else if logType == LogTypeNonEmptyResponse {
		tx = tx.Where("completion_tokens > 0")
	} else if logType == LogTypeProfitPositive || logType == LogTypeProfitNegative {
		tx = applyLogProfitFilter(tx, logType == LogTypeProfitPositive, "")
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func CountOldLog(ctx context.Context, targetTimestamp int64) (int64, error) {
	var total int64
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).Where("created_at < ?", targetTimestamp).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func DeleteOldLogBatch(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	if limit <= 0 {
		limit = 100
	}
	if nil != ctx.Err() {
		return 0, ctx.Err()
	}

	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse DELETE is a heavy mutation that rewrites data parts, so
		// per-batch mutations would be pathologically slow. Remove all matching
		// rows in a single synchronous mutation regardless of limit; the reported
		// count lets the caller's progress loop complete in one pass.
		total, err := CountOldLog(ctx, targetTimestamp)
		if err != nil {
			return 0, err
		}
		if total == 0 {
			return 0, nil
		}
		if err := LOG_DB.WithContext(ctx).Exec(
			"ALTER TABLE logs DELETE WHERE created_at < ? SETTINGS mutations_sync = 1",
			targetTimestamp,
		).Error; err != nil {
			return 0, err
		}
		return total, nil
	}

	result := LOG_DB.WithContext(ctx).Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
	if nil != result.Error {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}

type RecentIncome struct {
	MinuteQuota int64 `json:"minute_quota" gorm:"column:minute_quota"`
	HourQuota   int64 `json:"hour_quota" gorm:"column:hour_quota"`
}

var (
	recentIncomeCacheVal RecentIncome
	recentIncomeCacheExp time.Time
	recentIncomeCacheMu  sync.RWMutex
	recentIncomeGroup    singleflight.Group
)

func SumRecentIncome() (RecentIncome, error) {
	var income RecentIncome
	now := time.Now().Unix()

	var userIDs []int
	err := DB.Unscoped().Model(&User{}).Where("role < ?", common.RoleAdminUser).Pluck("id", &userIDs).Error
	if err != nil {
		return income, err
	}
	if len(userIDs) == 0 {
		return income, nil
	}

	if err := LOG_DB.Model(&Log{}).
		Select(
			"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at <= ? THEN quota ELSE 0 END), 0) AS minute_quota, "+
				"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at <= ? THEN quota ELSE 0 END), 0) AS hour_quota",
			now-60, now, now-3600, now,
		).
		Where("type = ? AND created_at >= ? AND created_at <= ? AND user_id IN ?", LogTypeConsume, now-3600, now, userIDs).
		Scan(&income).Error; err != nil {
		return income, err
	}
	return income, nil
}

func GetCachedRecentIncome() (RecentIncome, error) {
	now := time.Now()
	recentIncomeCacheMu.RLock()
	if now.Before(recentIncomeCacheExp) {
		val := recentIncomeCacheVal
		recentIncomeCacheMu.RUnlock()
		return val, nil
	}
	recentIncomeCacheMu.RUnlock()

	val, err, _ := recentIncomeGroup.Do("recent_income", func() (interface{}, error) {
		now := time.Now()
		recentIncomeCacheMu.RLock()
		if now.Before(recentIncomeCacheExp) {
			v := recentIncomeCacheVal
			recentIncomeCacheMu.RUnlock()
			return v, nil
		}
		recentIncomeCacheMu.RUnlock()

		income, err := SumRecentIncome()
		if err != nil {
			return RecentIncome{}, err
		}

		recentIncomeCacheMu.Lock()
		recentIncomeCacheVal = income
		recentIncomeCacheExp = now.Add(10 * time.Second)
		recentIncomeCacheMu.Unlock()
		return income, nil
	})

	if err != nil {
		return RecentIncome{}, err
	}
	return val.(RecentIncome), nil
}

func CanAccessGeneratedImageAsset(userId int, role int, date string, filename string) bool {
	if strings.TrimSpace(filename) == "" {
		return false
	}
	if role >= common.RoleAdminUser {
		return true
	}
	var count int64
	err := LOG_DB.Model(&Log{}).
		Where("user_id = ? AND (other LIKE ? OR other LIKE ?)", userId, "%"+filename+"%", "%"+date+"/"+filename+"%").
		Count(&count).Error
	if err != nil {
		common.SysLog("failed to check generated image asset access: " + err.Error())
		return false
	}
	return count > 0
}

type ChannelTodayIncomeDetail struct {
	ChannelIncomes      map[int]int64            // channel_id -> quota
	ChannelGroupIncomes map[int]map[string]int64 // channel_id -> group -> quota
}

var (
	channelTodayIncomeDetailCacheLock sync.RWMutex
	channelTodayIncomeDetailCache     *ChannelTodayIncomeDetail
	channelTodayIncomeDetailCacheExp  time.Time
	channelTodayIncomeDetailGroup     singleflight.Group
)

func refreshChannelTodayIncomeDetail(force bool) (*ChannelTodayIncomeDetail, time.Time, error) {
	val, err, _ := channelTodayIncomeDetailGroup.Do("channel_today_income_detail", func() (any, error) {
		now := time.Now()
		if !force {
			channelTodayIncomeDetailCacheLock.RLock()
			if now.Before(channelTodayIncomeDetailCacheExp) && channelTodayIncomeDetailCache != nil {
				res := channelTodayIncomeDetailCache
				channelTodayIncomeDetailCacheLock.RUnlock()
				return res, nil
			}
			channelTodayIncomeDetailCacheLock.RUnlock()
		}

		todayStart := ShanghaiTodayStartUnix()
		var quotaDB *gorm.DB = LOG_DB
		if quotaDB == nil {
			quotaDB = DB
		}

		type channelGroupQuotaRow struct {
			ChannelId  int    `gorm:"column:channel_id"`
			Group      string `gorm:"column:group"`
			TodayQuota int64  `gorm:"column:today_quota"`
		}
		var rows []channelGroupQuotaRow
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		err := quotaDB.WithContext(ctx).Table("logs").
			Select("channel_id, COALESCE(\"group\", 'default') AS \"group\", COALESCE(SUM(quota), 0) AS today_quota").
			Where("type = ? AND created_at >= ? AND channel_id > 0", LogTypeConsume, todayStart).
			Group("channel_id, \"group\"").
			Scan(&rows).Error
		if err != nil && DB != nil {
			qCtx, qCancel := context.WithTimeout(context.Background(), 2*time.Second)
			qErr := DB.WithContext(qCtx).Table("quota_data").
				Select("channel_id, COALESCE(use_group, 'default') AS \"group\", COALESCE(SUM(quota), 0) AS today_quota").
				Where("created_at >= ? AND channel_id > 0", todayStart).
				Group("channel_id, use_group").
				Scan(&rows).Error
			qCancel()
			if qErr == nil {
				err = nil
			}
		}
		if err != nil {
			return nil, err
		}

		channelIncomes := make(map[int]int64, len(rows))
		channelGroupIncomes := make(map[int]map[string]int64, len(rows))

		for _, r := range rows {
			channelIncomes[r.ChannelId] += r.TodayQuota
			if _, exists := channelGroupIncomes[r.ChannelId]; !exists {
				channelGroupIncomes[r.ChannelId] = make(map[string]int64)
			}
			grp := strings.TrimSpace(r.Group)
			if grp == "" {
				grp = "default"
			}
			channelGroupIncomes[r.ChannelId][grp] += r.TodayQuota
		}

		detail := &ChannelTodayIncomeDetail{
			ChannelIncomes:      channelIncomes,
			ChannelGroupIncomes: channelGroupIncomes,
		}

		channelTodayIncomeDetailCacheLock.Lock()
		channelTodayIncomeDetailCache = detail
		channelTodayIncomeDetailCacheExp = time.Now().Add(30 * time.Minute) // 严格遵循每半小时更新一次
		channelTodayIncomeDetailCacheLock.Unlock()

		return detail, nil
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	channelTodayIncomeDetailCacheLock.RLock()
	exp := channelTodayIncomeDetailCacheExp
	channelTodayIncomeDetailCacheLock.RUnlock()
	return val.(*ChannelTodayIncomeDetail), exp, nil
}

// GetCachedChannelTodayIncomeDetail 获取每个渠道及渠道在各个分组下的当天消耗，每 30 分钟缓存刷新一次
func GetCachedChannelTodayIncomeDetail(force bool) (*ChannelTodayIncomeDetail, time.Time, error) {
	now := time.Now()
	if !force {
		channelTodayIncomeDetailCacheLock.RLock()
		cached := channelTodayIncomeDetailCache
		exp := channelTodayIncomeDetailCacheExp
		channelTodayIncomeDetailCacheLock.RUnlock()

		if cached != nil {
			if now.After(exp) {
				// Stale-While-Revalidate: 立即返回已有缓存，后台异步刷新，绝不阻塞前端请求
				go func() {
					_, _, _ = refreshChannelTodayIncomeDetail(true)
				}()
			}
			return cached, exp, nil
		}
	}

	return refreshChannelTodayIncomeDetail(force)
}

// GetCachedChannelTodayIncomeDetailFast 非阻塞快速获取当天消耗详情：
// 若缓存已存在则 0ms 立即返回；若冷启动首次尚无缓存，最多等待 maxWait，超时则转后台继续预热并立即返回空结构，确保接口秒开。
func GetCachedChannelTodayIncomeDetailFast(maxWait time.Duration) *ChannelTodayIncomeDetail {
	channelTodayIncomeDetailCacheLock.RLock()
	cached := channelTodayIncomeDetailCache
	exp := channelTodayIncomeDetailCacheExp
	channelTodayIncomeDetailCacheLock.RUnlock()

	if cached != nil {
		if time.Now().After(exp) {
			go func() {
				_, _, _ = refreshChannelTodayIncomeDetail(true)
			}()
		}
		return cached
	}

	type result struct {
		detail *ChannelTodayIncomeDetail
	}
	ch := make(chan result, 1)
	go func() {
		d, _, _ := refreshChannelTodayIncomeDetail(false)
		ch <- result{detail: d}
	}()

	select {
	case res := <-ch:
		return res.detail
	case <-time.After(maxWait):
		return nil
	}
}

// GetCachedChannelTodayIncomeMap 获取每个渠道当天的消耗额度 (Quota)，兼容老函数
func GetCachedChannelTodayIncomeMap(force bool) (map[int]int64, time.Time, error) {
	detail, exp, err := GetCachedChannelTodayIncomeDetail(force)
	if err != nil {
		return nil, exp, err
	}
	return detail.ChannelIncomes, exp, nil
}

var (
	modelAvgOutputMu         sync.RWMutex
	modelAvgOutputCache      map[string]int
	modelAvgOutputAt         int64
	modelAvgOutputRefreshing bool
)

// GetModelAvgOutputTokens 返回指定模型近24小时的平均输出 Token 数（5分钟缓存，默认 1500，非阻塞刷新）
func GetModelAvgOutputTokens(modelName string) int {
	const defaultAvgOut = 1500
	now := time.Now().Unix()

	modelAvgOutputMu.RLock()
	cached := modelAvgOutputCache
	stale := cached == nil || now-modelAvgOutputAt >= 300
	refreshing := modelAvgOutputRefreshing
	modelAvgOutputMu.RUnlock()

	if stale && !refreshing && LOG_DB != nil {
		modelAvgOutputMu.Lock()
		if !modelAvgOutputRefreshing && (modelAvgOutputCache == nil || now-modelAvgOutputAt >= 300) {
			modelAvgOutputRefreshing = true
			go func() {
				defer func() {
					modelAvgOutputMu.Lock()
					modelAvgOutputRefreshing = false
					modelAvgOutputMu.Unlock()
				}()
				type row struct {
					ModelName string `gorm:"column:model_name"`
					AvgOut    int    `gorm:"column:avg_out"`
				}
				var rows []row
				cutoff := time.Now().Unix() - 86400
				err := LOG_DB.Table("logs").
					Select("model_name, COALESCE(ROUND(AVG(completion_tokens)), 1500) AS avg_out").
					Where("type = ? AND completion_tokens > 0 AND created_at >= ?", LogTypeConsume, cutoff).
					Group("model_name").
					Scan(&rows).Error
				if err == nil {
					next := make(map[string]int, len(rows))
					for _, r := range rows {
						if r.ModelName != "" && r.AvgOut > 0 {
							next[strings.ToLower(strings.TrimSpace(r.ModelName))] = r.AvgOut
						}
					}
					modelAvgOutputMu.Lock()
					modelAvgOutputCache = next
					modelAvgOutputAt = time.Now().Unix()
					modelAvgOutputMu.Unlock()
				}
			}()
		}
		modelAvgOutputMu.Unlock()
	}

	if cached != nil {
		key := strings.ToLower(strings.TrimSpace(modelName))
		if v, ok := cached[key]; ok && v > 0 {
			return v
		}
		if norm := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(modelName, "-c"))); norm != "" {
			if v, ok := cached[norm]; ok && v > 0 {
				return v
			}
		}
	}
	return defaultAvgOut
}

var (
	userModelAvgOutputMu         sync.RWMutex
	userModelAvgOutputCache      map[int]map[string]int
	userModelAvgOutputAt         int64
	userModelAvgOutputRefreshing bool
)

// GetUserOrModelAvgOutputTokens 优先返回指定用户在近7天该模型的平均输出 Token 数（至少10条样本，5分钟非阻塞缓存），不足则回退到全局模型平均输出
func GetUserOrModelAvgOutputTokens(userId int, modelName string) int {
	if userId <= 0 {
		return GetModelAvgOutputTokens(modelName)
	}
	now := time.Now().Unix()

	userModelAvgOutputMu.RLock()
	cached := userModelAvgOutputCache
	stale := cached == nil || now-userModelAvgOutputAt >= 300
	refreshing := userModelAvgOutputRefreshing
	userModelAvgOutputMu.RUnlock()

	if stale && !refreshing && LOG_DB != nil {
		userModelAvgOutputMu.Lock()
		if !userModelAvgOutputRefreshing && (userModelAvgOutputCache == nil || now-userModelAvgOutputAt >= 300) {
			userModelAvgOutputRefreshing = true
			go func() {
				defer func() {
					userModelAvgOutputMu.Lock()
					userModelAvgOutputRefreshing = false
					userModelAvgOutputMu.Unlock()
				}()
				type row struct {
					UserId    int    `gorm:"column:user_id"`
					ModelName string `gorm:"column:model_name"`
					AvgOut    int    `gorm:"column:avg_out"`
				}
				var rows []row
				cutoff := time.Now().Unix() - 7*86400
				err := LOG_DB.Table("logs").
					Select("user_id, model_name, COALESCE(ROUND(AVG(completion_tokens)), 1500) AS avg_out").
					Where("type = ? AND user_id > 0 AND completion_tokens > 0 AND created_at >= ?", LogTypeConsume, cutoff).
					Group("user_id, model_name").
					Having("COUNT(*) >= 10").
					Scan(&rows).Error
				if err == nil {
					next := make(map[int]map[string]int)
					for _, r := range rows {
						if r.UserId <= 0 || r.ModelName == "" || r.AvgOut <= 0 {
							continue
						}
						mKey := strings.ToLower(strings.TrimSpace(r.ModelName))
						if next[r.UserId] == nil {
							next[r.UserId] = make(map[string]int)
						}
						next[r.UserId][mKey] = r.AvgOut
					}
					userModelAvgOutputMu.Lock()
					userModelAvgOutputCache = next
					userModelAvgOutputAt = time.Now().Unix()
					userModelAvgOutputMu.Unlock()
				}
			}()
		}
		userModelAvgOutputMu.Unlock()
	}

	if cached != nil {
		if userMap := cached[userId]; userMap != nil {
			key := strings.ToLower(strings.TrimSpace(modelName))
			if v, ok := userMap[key]; ok && v > 0 {
				return v
			}
			if norm := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(modelName, "-c"))); norm != "" {
				if v, ok := userMap[norm]; ok && v > 0 {
					return v
				}
			}
		}
	}
	return GetModelAvgOutputTokens(modelName)
}



