package controller

import (
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

var (
	generatedImageDatePattern     = regexp.MustCompile(`^\d{8}$`)
	generatedImageFilenamePattern = regexp.MustCompile(`^[0-9a-zA-Z_\-\.]+\.(jpg|jpeg|png|webp|gif|bin)$`)
)

func GetAllLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	statusCode := strings.TrimSpace(c.Query("status_code"))
	if statusCode == "" {
		statusCode = strings.TrimSpace(c.Query("code"))
	}
	baseURL := strings.TrimSpace(c.Query("base_url"))
	excludeError := ""
	if c.Query("exclude_error") == "1" || c.Query("exclude_error") == "true" {
		excludeError = "exclude_error"
	}
	extraEncoded := model.ParseLogExtraFilters(c).Encode()
	logs, total, err := model.GetAllLogs(logType, startTimestamp, endTimestamp, modelName, username, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), channel, group, requestId, upstreamRequestId, statusCode, baseURL, excludeError, extraEncoded)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if c.GetInt("role") < common.RoleRootUser {
		model.FormatAdminLogs(logs)
	} else {
		model.FormatRootLogs(logs)
	}
	stripRequestBodyFromLogs(c, logs)
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

func GetUserLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	userId := c.GetInt("id")
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	if c.GetInt("role") < common.RoleAdminUser && common.UserOnlyViewTodayLogsEnabled {
		minStart := model.ShanghaiUserLogMinStartUnix()
		if startTimestamp < minStart {
			startTimestamp = minStart
		}
	}
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	statusCode := strings.TrimSpace(c.Query("status_code"))
	if statusCode == "" {
		statusCode = strings.TrimSpace(c.Query("code"))
	}
	var (
		logs  []*model.Log
		total int64
		err   error
	)
	if c.GetInt("role") < common.RoleAdminUser {
		if logType == model.LogTypeError || statusCode != "" {
			pageInfo.SetTotal(0)
			pageInfo.SetItems(make([]*model.Log, 0))
			common.ApiSuccess(c, pageInfo)
			return
		}
		logs, total, err = model.GetUserLogsExcludeError(userId, logType, startTimestamp, endTimestamp, modelName, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), group, requestId, upstreamRequestId, statusCode)
	} else {
		logs, total, err = model.GetUserLogs(userId, logType, startTimestamp, endTimestamp, modelName, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), group, requestId, upstreamRequestId, statusCode)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	stripRequestBodyFromLogs(c, logs)
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

func stripRequestBodyFromLogs(c *gin.Context, logs []*model.Log) {
	if c.GetInt("role") >= common.RoleRootUser {
		return
	}
	for _, log := range logs {
		if log == nil || log.Other == "" || !strings.Contains(log.Other, `"request_body"`) {
			continue
		}
		var other map[string]interface{}
		if err := common.UnmarshalJsonStr(log.Other, &other); err != nil {
			continue
		}
		if _, ok := other["request_body"]; !ok {
			continue
		}
		delete(other, "request_body")
		log.Other = common.MapToJsonStr(other)
	}
}

// Deprecated: SearchAllLogs 已废弃，前端未使用该接口。
func SearchAllLogs(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": "该接口已废弃",
	})
}

// Deprecated: SearchUserLogs 已废弃，前端未使用该接口。
func SearchUserLogs(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": "该接口已废弃",
	})
}

func GetLogByKey(c *gin.Context) {
	tokenId := c.GetInt("token_id")
	if tokenId == 0 {
		c.JSON(200, gin.H{
			"success": false,
			"message": "无效的令牌",
		})
		return
	}
	var minTimestamp int64
	if c.GetInt("role") < common.RoleAdminUser && common.UserOnlyViewTodayLogsEnabled {
		minTimestamp = model.ShanghaiUserLogMinStartUnix()
	}
	logs, err := model.GetLogByTokenId(tokenId, minTimestamp)
	if err != nil {
		c.JSON(200, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	if c.GetInt("role") < common.RoleAdminUser {
		filtered := make([]*model.Log, 0, len(logs))
		for _, item := range logs {
			if item != nil && item.Type != model.LogTypeError {
				filtered = append(filtered, item)
			}
		}
		logs = filtered
	}
	c.JSON(200, gin.H{
		"success": true,
		"message": "",
		"data":    logs,
	})
}

func GetLogsStat(c *gin.Context) {
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	username := c.Query("username")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	baseURL := strings.TrimSpace(c.Query("base_url"))
	requestId := strings.TrimSpace(c.Query("request_id"))
	extraEncoded := model.ParseLogExtraFilters(c).Encode()
	stat, err := model.SumUsedQuota(logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, baseURL, requestId, extraEncoded)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	//tokenNum := model.SumUsedToken(logType, startTimestamp, endTimestamp, modelName, username, "")
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota":        stat.Quota,
			"rpm":          stat.Rpm,
			"tpm":          stat.Tpm,
			"mpm":          stat.Mpm,
			"cost_quota":   stat.CostQuota,
			"profit_quota": stat.ProfitQuota,
		},
	})
	return
}

func GetLogsSelfStat(c *gin.Context) {
	username := c.GetString("username")
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	if c.GetInt("role") < common.RoleAdminUser && common.UserOnlyViewTodayLogsEnabled {
		minStart := model.ShanghaiUserLogMinStartUnix()
		if startTimestamp < minStart {
			startTimestamp = minStart
		}
	}
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	quotaNum, err := model.SumUsedQuota(logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	//tokenNum := model.SumUsedToken(logType, startTimestamp, endTimestamp, modelName, username, tokenName)
	c.JSON(200, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota": quotaNum.Quota,
			"rpm":   quotaNum.Rpm,
			"tpm":   quotaNum.Tpm,
			"mpm":   quotaNum.Mpm,
			//"token": tokenNum,
		},
	})
	return
}

func GetCurrentMinuteIncome(c *gin.Context) {
	income, err := model.GetCachedRecentIncome()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"quota":        income.MinuteQuota,
		"minute_quota": income.MinuteQuota,
		"hour_quota":   income.HourQuota,
	})
}

func GetGeneratedImageAsset(c *gin.Context) {
	date := c.Param("date")
	filename := c.Param("filename")
	if !generatedImageDatePattern.MatchString(date) || !generatedImageFilenamePattern.MatchString(filename) {
		c.Status(http.StatusNotFound)
		return
	}

	path := service.GeneratedImageAssetFilePath(date, filename)
	if _, err := os.Stat(path); err != nil {
		c.Status(http.StatusNotFound)
		return
	}

	// Set cache header for browser image caching
	c.Header("Cache-Control", "public, max-age=86400")

	if c.Query("download") == "1" || c.Query("download") == "true" {
		c.FileAttachment(path, filename)
		return
	}
	c.File(path)
}

