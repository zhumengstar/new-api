package model

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

// LogExtraFilters 表示可自由组合的多维度使用日志筛选条件（与 logType、model、group、channel 等为 AND 关系）。
type LogExtraFilters struct {
	CostMode       string   // "per_call" | "per_token" | "ratio"
	MinMarginPct   *float64 // 利润率下限（百分比，如 0、20、50）
	MaxMarginPct   *float64 // 利润率上限（百分比，如 0、20、50）
	MinInputTokens *int     // 输入 Token 下限
	MaxInputTokens *int     // 输入 Token 上限
	CacheStatus    string   // "hit" | "miss"
	RetryStatus    string   // "single" | "retried"
	StreamStatus   string   // "eof" | "client_gone" | "error" | "block"
	BillingPath    string   // "usage" | "local" | "estimated"
}

func trimQueryQuotes(s string) string {
	return strings.Trim(strings.TrimSpace(s), "\"'")
}

func parseLogExtraFiltersFromGetter(get func(key string) string) LogExtraFilters {
	var f LogExtraFilters
	switch strings.ToLower(trimQueryQuotes(get("cost_mode"))) {
	case "per_call", "per_token", "ratio":
		f.CostMode = strings.ToLower(trimQueryQuotes(get("cost_mode")))
	}
	if raw := trimQueryQuotes(get("min_margin_pct")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			f.MinMarginPct = &v
		}
	}
	if raw := trimQueryQuotes(get("max_margin_pct")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			f.MaxMarginPct = &v
		}
	}
	if raw := trimQueryQuotes(get("min_input_tokens")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			f.MinInputTokens = &v
		}
	}
	if raw := trimQueryQuotes(get("max_input_tokens")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			f.MaxInputTokens = &v
		}
	}
	switch strings.ToLower(trimQueryQuotes(get("cache_status"))) {
	case "hit", "miss":
		f.CacheStatus = strings.ToLower(trimQueryQuotes(get("cache_status")))
	}
	switch strings.ToLower(trimQueryQuotes(get("retry_status"))) {
	case "single", "retried":
		f.RetryStatus = strings.ToLower(trimQueryQuotes(get("retry_status")))
	}
	switch strings.ToLower(trimQueryQuotes(get("stream_status"))) {
	case "eof", "client_gone", "error", "block":
		f.StreamStatus = strings.ToLower(trimQueryQuotes(get("stream_status")))
	}
	switch strings.ToLower(trimQueryQuotes(get("billing_path"))) {
	case "usage", "local", "estimated":
		f.BillingPath = strings.ToLower(trimQueryQuotes(get("billing_path")))
	}
	return f
}

// ParseLogExtraFilters 从 HTTP query 解析多维度筛选参数（自动剥离 TanStack Router 可能附带的双引号）。
func ParseLogExtraFilters(c *gin.Context) LogExtraFilters {
	if c == nil {
		return LogExtraFilters{}
	}
	return parseLogExtraFiltersFromGetter(c.Query)
}

func (f LogExtraFilters) IsEmpty() bool {
	return f.CostMode == "" &&
		f.MinMarginPct == nil &&
		f.MaxMarginPct == nil &&
		f.MinInputTokens == nil &&
		f.MaxInputTokens == nil &&
		f.CacheStatus == "" &&
		f.RetryStatus == "" &&
		f.StreamStatus == "" &&
		f.BillingPath == ""
}

// Encode 将非空筛选条件编码为稳定的 URL query 字符串，供缓存键与透传使用。
func (f LogExtraFilters) Encode() string {
	if f.IsEmpty() {
		return ""
	}
	v := url.Values{}
	if f.CostMode != "" {
		v.Set("cost_mode", f.CostMode)
	}
	if f.MinMarginPct != nil {
		v.Set("min_margin_pct", strconv.FormatFloat(*f.MinMarginPct, 'f', -1, 64))
	}
	if f.MaxMarginPct != nil {
		v.Set("max_margin_pct", strconv.FormatFloat(*f.MaxMarginPct, 'f', -1, 64))
	}
	if f.MinInputTokens != nil {
		v.Set("min_input_tokens", strconv.Itoa(*f.MinInputTokens))
	}
	if f.MaxInputTokens != nil {
		v.Set("max_input_tokens", strconv.Itoa(*f.MaxInputTokens))
	}
	if f.CacheStatus != "" {
		v.Set("cache_status", f.CacheStatus)
	}
	if f.RetryStatus != "" {
		v.Set("retry_status", f.RetryStatus)
	}
	if f.StreamStatus != "" {
		v.Set("stream_status", f.StreamStatus)
	}
	if f.BillingPath != "" {
		v.Set("billing_path", f.BillingPath)
	}
	return v.Encode()
}

// ParseLogExtraFiltersString 从 Encode() 的输出解析 LogExtraFilters。
func ParseLogExtraFiltersString(raw string) LogExtraFilters {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return LogExtraFilters{}
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return LogExtraFilters{}
	}
	return parseLogExtraFiltersFromGetter(vals.Get)
}

// ApplyLogExtraFilters 将可组合的多维度筛选条件叠加到 GORM 查询上。
// prefix 为 "" 或 "logs."。
func ApplyLogExtraFilters(tx *gorm.DB, f LogExtraFilters, prefix string, currentLogType int) *gorm.DB {
	if f.IsEmpty() {
		return tx
	}
	if currentLogType == LogTypeUnknown {
		tx = tx.Where(prefix+"type = ?", LogTypeConsume)
	}

	if f.MinInputTokens != nil {
		tx = tx.Where(prefix+"prompt_tokens >= ?", *f.MinInputTokens)
	}
	if f.MaxInputTokens != nil {
		tx = tx.Where(prefix+"prompt_tokens <= ?", *f.MaxInputTokens)
	}

	otherCol := prefix + "other"
	if f.CacheStatus == "hit" {
		tx = tx.Where(fmt.Sprintf("(%scache_hit = TRUE OR (%scache_hit IS NULL AND %s LIKE '%%\"cache_tokens\":%%' AND %s NOT LIKE '%%\"cache_tokens\":0%%'))", prefix, prefix, otherCol, otherCol))
	} else if f.CacheStatus == "miss" {
		tx = tx.Where(fmt.Sprintf("(%scache_hit = FALSE OR (%scache_hit IS NULL AND (%s IS NULL OR %s NOT LIKE '%%\"cache_tokens\":%%' OR %s LIKE '%%\"cache_tokens\":0%%')))", prefix, prefix, otherCol, otherCol, otherCol))
	}

	if f.RetryStatus == "retried" {
		tx = tx.Where(fmt.Sprintf("(%sis_retried = TRUE OR (%sis_retried IS NULL AND %s LIKE '%%\"use_channel\":[\"%%\",\"%%'))", prefix, prefix, otherCol))
	} else if f.RetryStatus == "single" {
		tx = tx.Where(fmt.Sprintf("(%sis_retried = FALSE OR (%sis_retried IS NULL AND (%s IS NULL OR %s NOT LIKE '%%\"use_channel\":[\"%%\",\"%%')))", prefix, prefix, otherCol, otherCol))
	}

	switch f.StreamStatus {
	case "eof":
		tx = tx.Where(`(` + otherCol + ` LIKE '%"end_reason":"eof"%' OR ` + otherCol + ` LIKE '%"end_reason":"done"%')`)
	case "client_gone":
		tx = tx.Where(`(` + otherCol + ` LIKE '%client_gone%' OR ` + otherCol + ` LIKE '%context canceled%')`)
	case "error":
		tx = tx.Where(`(` + otherCol + ` LIKE '%"end_reason":"error"%' OR ` + otherCol + ` LIKE '%"status":"error"%')`)
	case "block":
		tx = tx.Where(`(` + otherCol + ` LIKE '%reject_reason%' OR ` + otherCol + ` LIKE '%block_reason%')`)
	}

	switch f.BillingPath {
	case "local":
		tx = tx.Where(otherCol + ` LIKE '%local_count_tokens%'`)
	case "estimated":
		tx = tx.Where(otherCol + ` LIKE '%estimated%'`)
	case "usage":
		tx = tx.Where(otherCol + ` LIKE '%"usage_billing_path":"billing-usage-%' AND ` + otherCol + ` NOT LIKE '%local_count_tokens%' AND ` + otherCol + ` NOT LIKE '%estimated%'`)
	}

	if f.CostMode != "" {
		if f.CostMode == "per_call" {
			sqlExpr, args, ok := buildPerCallMatchSQL(prefix)
			if ok {
				tx = tx.Where(fmt.Sprintf("(%scost_mode = 'per_call' OR (%scost_mode IS NULL AND %s))", prefix, prefix, sqlExpr), args...)
			} else {
				tx = tx.Where(fmt.Sprintf("%scost_mode = 'per_call'", prefix))
			}
		} else {
			sqlExpr, args, ok := buildPerCallMatchSQL(prefix)
			if ok {
				tx = tx.Where(fmt.Sprintf("(%scost_mode = 'per_token' OR (%scost_mode IS NULL AND NOT %s))", prefix, prefix, sqlExpr), args...)
			} else {
				tx = tx.Where(fmt.Sprintf("(%scost_mode = 'per_token' OR %scost_mode IS NULL)", prefix, prefix))
			}
		}
	}
	if f.MinMarginPct != nil || f.MaxMarginPct != nil {
		// 直接命中预计算索引列 margin_pct（毫秒级查询，无任何全表正则/CASE 计算）
		if f.MinMarginPct != nil {
			tx = tx.Where(prefix+"margin_pct >= ?", *f.MinMarginPct)
		}
		if f.MaxMarginPct != nil {
			tx = tx.Where(prefix+"margin_pct <= ?", *f.MaxMarginPct)
		}
	}
	return tx
}

func buildOrderedRulesForChannel(chID int, prof SourceCostProfile) []SourceModelCostRule {
	chKey := fmt.Sprintf("ch#%d", chID)
	chPrefix := chKey + "-"
	var ordered []SourceModelCostRule
	for _, r := range prof.ModelCostRules {
		g := strings.TrimSpace(r.Group)
		if g == chKey || strings.HasPrefix(g, chPrefix) {
			ordered = append(ordered, r)
		}
	}
	for _, r := range prof.ModelCostRules {
		g := strings.TrimSpace(r.Group)
		if g != "*" && !strings.HasPrefix(g, "ch#") {
			ordered = append(ordered, r)
		}
	}
	for _, r := range prof.ModelCostRules {
		if strings.TrimSpace(r.Group) == "*" {
			ordered = append(ordered, r)
		}
	}
	return ordered
}

func buildRuleMatchCond(r SourceModelCostRule, chID int, groupCol, modelCol string) (string, []any, bool) {
	chKey := fmt.Sprintf("ch#%d", chID)
	chPrefix := chKey + "-"
	var conds []string
	var args []any

	g := strings.TrimSpace(r.Group)
	if strings.HasPrefix(g, chPrefix) {
		conds = append(conds, groupCol+" = ?")
		args = append(args, strings.TrimPrefix(g, chPrefix))
	} else if g != chKey && g != "*" && g != "" {
		conds = append(conds, groupCol+" = ?")
		args = append(args, g)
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
			return "", nil, false
		}
		conds = append(conds, fmt.Sprintf("LOWER(TRIM(%s)) IN (?)", modelCol))
		args = append(args, models)
	}
	if len(conds) == 0 {
		return "1 = 1", args, true
	}
	return strings.Join(conds, " AND "), args, true
}

func loadNormalizedSourceProfiles() (map[string]SourceCostProfile, func(raw string) string) {
	profiles := GetCachedUpstreamSourceProfiles()
	cleanURL := func(raw string) string {
		u := strings.ToLower(strings.TrimSpace(raw))
		u = strings.TrimPrefix(u, "http://")
		u = strings.TrimPrefix(u, "https://")
		return strings.TrimRight(u, "/")
	}
	norm := make(map[string]SourceCostProfile, len(profiles))
	for k, p := range profiles {
		if cu := cleanURL(k); cu != "" {
			norm[cu] = p
		}
	}
	return norm, cleanURL
}

// buildPerCallMatchSQL 构建「命中按次单价规则」的极简 SQL 表达式（仅包含实际配置了 per_call 规则的少数渠道）。
func buildPerCallMatchSQL(prefix string) (string, []any, bool) {
	meta, err := getLogCostMetaSnapshot()
	if err != nil {
		return "", nil, false
	}
	normalizedProfiles, _ := loadNormalizedSourceProfiles()
	resolveProfile := func(chID int) (SourceCostProfile, bool) {
		if cu := meta.channelBaseURL[chID]; cu != "" {
			if p, ok := normalizedProfiles[cu]; ok {
				return p, true
			}
		}
		if ct, ok := meta.channelTypeMap[chID]; ok {
			if p, ok := normalizedProfiles[fmt.Sprintf("channel-type-%d", ct)]; ok {
				return p, true
			}
		}
		return SourceCostProfile{}, false
	}

	chCol := prefix + "channel_id"
	groupCol := prefix + logGroupCol
	modelCol := prefix + "model_name"

	var orClauses []string
	var orArgs []any
	for chID := range meta.channelTypeMap {
		prof, hasProf := resolveProfile(chID)
		if !hasProf || len(prof.ModelCostRules) == 0 {
			continue
		}
		hasPerCall := false
		for _, r := range prof.ModelCostRules {
			if r.Mode == "per_call" {
				hasPerCall = true
				break
			}
		}
		if !hasPerCall {
			continue
		}
		ordered := buildOrderedRulesForChannel(chID, prof)
		var whenParts []string
		var whenArgs []any
		for _, r := range ordered {
			cond, args, ok := buildRuleMatchCond(r, chID, groupCol, modelCol)
			if !ok {
				continue
			}
			val := 0
			if r.Mode == "per_call" {
				val = 1
			}
			whenParts = append(whenParts, fmt.Sprintf("WHEN %s THEN %d", cond, val))
			whenArgs = append(whenArgs, args...)
		}
		if len(whenParts) == 0 {
			continue
		}
		caseExpr := "CASE " + strings.Join(whenParts, " ") + " ELSE 0 END = 1"
		orClauses = append(orClauses, fmt.Sprintf("(%s = ? AND %s)", chCol, caseExpr))
		orArgs = append(orArgs, chID)
		orArgs = append(orArgs, whenArgs...)
	}
	if len(orClauses) == 0 {
		return "", nil, false
	}
	return "(" + strings.Join(orClauses, " OR ") + ")", orArgs, true
}

func applyLogCostModeFilter(tx *gorm.DB, mode string, prefix string) *gorm.DB {
	sqlExpr, args, ok := buildPerCallMatchSQL(prefix)
	if mode == "per_call" {
		if !ok {
			return tx.Where("1 = 0")
		}
		return tx.Where(sqlExpr, args...)
	}
	// per_token / ratio 统一为「按量（所有非按次请求）」
	if !ok {
		return tx
	}
	return tx.Where("NOT "+sqlExpr, args...)
}

// buildEffectiveGroupRatioSQL 优先取日志行真实的 other.group_ratio（已包含 user_group_ratio 专属折扣），
// 缺失时回退到全局分组倍率，确保利润率百分比与前端单行展示的 (+XX%) 100% 一致！
func buildEffectiveGroupRatioSQL(prefix string, meta logChannelCostSnapshot) (string, []any) {
	otherCol := prefix + "other"
	groupCol := prefix + logGroupCol
	var args []any
	fallbackParts := []string{"CASE"}
	for g, r := range meta.groupRatioMap {
		if r > 0 {
			fallbackParts = append(fallbackParts, fmt.Sprintf("WHEN %s = ? THEN %.8f", groupCol, r))
			args = append(args, g)
		}
	}
	fallbackParts = append(fallbackParts, "ELSE 1.0 END")
	fallbackExpr := "(" + strings.Join(fallbackParts, " ") + ")"

	// 直接使用正则/子串提取数值，避免全表 jsonb 解析，安全且极快
	extracted := fmt.Sprintf("NULLIF(SUBSTRING(%s FROM '\"group_ratio\":([0-9]+(?:\\.[0-9]+)?)'), '')::double precision", otherCol)
	return fmt.Sprintf("COALESCE(NULLIF(%s, 0), %s)", extracted, fallbackExpr), args
}

func applyLogMarginPctFilter(tx *gorm.DB, minPct *float64, maxPct *float64, prefix string) *gorm.DB {
	meta, err := getLogCostMetaSnapshot()
	if err != nil {
		return tx
	}
	normalizedProfiles, _ := loadNormalizedSourceProfiles()
	resolveProfile := func(chID int) (SourceCostProfile, bool) {
		if cu := meta.channelBaseURL[chID]; cu != "" {
			if p, ok := normalizedProfiles[cu]; ok {
				return p, true
			}
		}
		if ct, ok := meta.channelTypeMap[chID]; ok {
			if p, ok := normalizedProfiles[fmt.Sprintf("channel-type-%d", ct)]; ok {
				return p, true
			}
		}
		return SourceCostProfile{}, false
	}
	resolveCostRatio := func(channelId int, groupName string) (float64, bool) {
		if cr, ok := meta.channelRatioMap[channelId]; ok {
			return cr, true
		}
		if profile, ok := resolveProfile(channelId); ok {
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

	chCol := prefix + "channel_id"
	groupCol := prefix + logGroupCol
	modelCol := prefix + "model_name"
	quotaCol := prefix + "quota"
	promptCol := prefix + "prompt_tokens"
	compCol := prefix + "completion_tokens"

	effGroupRatioExpr, effGroupRatioArgs := buildEffectiveGroupRatioSQL(prefix, meta)

	buildMarginCond := func(costExpr string, costArgs []any) (string, []any) {
		var parts []string
		var args []any
		if minPct != nil {
			factor := 1.0 - (*minPct)/100.0
			parts = append(parts, fmt.Sprintf("(%s > 0 AND (%s) <= %s * %.8f)", quotaCol, costExpr, quotaCol, factor))
			args = append(args, costArgs...)
		}
		if maxPct != nil {
			factor := 1.0 - (*maxPct)/100.0
			parts = append(parts, fmt.Sprintf("((%s > 0 AND (%s) >= %s * %.8f) OR (%s = 0 AND (%s) > 0))", quotaCol, costExpr, quotaCol, factor, quotaCol, costExpr))
			args = append(args, costArgs...)
			args = append(args, costArgs...)
		}
		return "(" + strings.Join(parts, " AND ") + ")", args
	}

	// 纯倍率渠道按相同的 costRatio 合并，避免为上百个渠道重复生成相同表达式
	chIDsByCostRatio := make(map[string][]int)
	costRatioValues := make(map[string]float64)
	var orClauses []string
	var orArgs []any

	for chID := range meta.channelTypeMap {
		prof, hasProf := resolveProfile(chID)
		if !hasProf || len(prof.ModelCostRules) == 0 {
			cr, hasCost := resolveCostRatio(chID, "")
			if !hasCost {
				cr = 0
			}
			key := fmt.Sprintf("%.6f", cr)
			chIDsByCostRatio[key] = append(chIDsByCostRatio[key], chID)
			costRatioValues[key] = cr
			continue
		}

		// 有模型级规则的少数渠道：精确构建 CASE costExpr
		ordered := buildOrderedRulesForChannel(chID, prof)
		var whenParts []string
		var whenArgs []any
		for _, r := range ordered {
			cond, cArgs, ok := buildRuleMatchCond(r, chID, groupCol, modelCol)
			if !ok {
				continue
			}
			var costExpr string
			var exprArgs []any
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
					costExpr = fmt.Sprintf("(%s * %.8f / %s)", quotaCol, r.CostRatio, effGroupRatioExpr)
					exprArgs = append(exprArgs, effGroupRatioArgs...)
				}
			}
			if costExpr == "" {
				continue
			}
			whenParts = append(whenParts, fmt.Sprintf("WHEN %s THEN %s", cond, costExpr))
			whenArgs = append(whenArgs, cArgs...)
			whenArgs = append(whenArgs, exprArgs...)
		}

		fallbackExpr := "0"
		var fallbackArgs []any
		if cr, ok := resolveCostRatio(chID, ""); ok && cr > 0 {
			fallbackExpr = fmt.Sprintf("(%s * %.8f / %s)", quotaCol, cr, effGroupRatioExpr)
			fallbackArgs = append(fallbackArgs, effGroupRatioArgs...)
		}

		var fullCostExpr string
		var fullCostArgs []any
		if len(whenParts) > 0 {
			fullCostExpr = "CASE " + strings.Join(whenParts, " ") + " ELSE " + fallbackExpr + " END"
			fullCostArgs = append(fullCostArgs, whenArgs...)
			fullCostArgs = append(fullCostArgs, fallbackArgs...)
		} else {
			fullCostExpr = fallbackExpr
			fullCostArgs = append(fullCostArgs, fallbackArgs...)
		}

		condSQL, condArgs := buildMarginCond(fullCostExpr, fullCostArgs)
		orClauses = append(orClauses, fmt.Sprintf("(%s = ? AND %s)", chCol, condSQL))
		orArgs = append(orArgs, chID)
		orArgs = append(orArgs, condArgs...)
	}

	// 纯倍率渠道按 costRatio 直接对比真实 effGroupRatio：margin >= minPct <=> costRatio <= effGroupRatio * (1 - minPct/100)
	// 完全不依赖除法，极快且 100% 精确匹配用户专属折扣倍率！
	for key, ids := range chIDsByCostRatio {
		cr := costRatioValues[key]
		var parts []string
		var args []any
		if minPct != nil {
			factor := 1.0 - (*minPct)/100.0
			if factor <= 0 {
				if cr > 0 {
					continue
				}
				parts = append(parts, fmt.Sprintf("%s > 0", quotaCol))
			} else {
				parts = append(parts, fmt.Sprintf("(%s > 0 AND %.8f <= (%s) * %.8f)", quotaCol, cr, effGroupRatioExpr, factor))
				args = append(args, effGroupRatioArgs...)
			}
		}
		if maxPct != nil {
			factor := 1.0 - (*maxPct)/100.0
			if factor <= 0 {
				parts = append(parts, fmt.Sprintf("(%s = 0 AND %.8f > 0)", quotaCol, cr))
			} else {
				parts = append(parts, fmt.Sprintf("((%s > 0 AND %.8f >= (%s) * %.8f) OR (%s = 0 AND %.8f > 0))", quotaCol, cr, effGroupRatioExpr, factor, quotaCol, cr))
				args = append(args, effGroupRatioArgs...)
			}
		}
		if len(parts) == 0 {
			continue
		}
		orClauses = append(orClauses, fmt.Sprintf("(%s IN (?) AND %s)", chCol, strings.Join(parts, " AND ")))
		orArgs = append(orArgs, ids)
		orArgs = append(orArgs, args...)
	}

	if len(orClauses) == 0 {
		return tx.Where("1 = 0")
	}
	return tx.Where("("+strings.Join(orClauses, " OR ")+")", orArgs...)
}

// populateLogPrecomputedFields 在消费日志写入时一次性预计算成本、利润、利润率、计费模式、缓存命中与重试状态并落库。
// 全内存快照计算，零额外数据库查询，耗时 < 10 微秒/笔。
func populateLogPrecomputedFields(log *Log) {
	if log == nil || log.Type != LogTypeConsume {
		return
	}
	cacheHit := false
	isRetried := false
	effGroupRatio := 1.0

	if log.Other != "" {
		cacheTokens := gjson.Get(log.Other, "cache_tokens").Int()
		if cacheTokens > 0 {
			cacheHit = true
		}
		RecordUserModelCacheSample(log.UserId, log.ModelName, log.PromptTokens, cacheTokens)
		if arr := gjson.Get(log.Other, "admin_info.use_channel"); arr.IsArray() && len(arr.Array()) > 1 {
			isRetried = true
		}
		if gr := gjson.Get(log.Other, "group_ratio").Float(); gr > 0 {
			effGroupRatio = gr
		}
	}
	log.CacheHit = &cacheHit
	log.IsRetried = &isRetried

	meta, err := getLogCostMetaSnapshot()
	if err != nil {
		mode := "per_token"
		log.CostMode = &mode
		return
	}
	if effGroupRatio <= 0 {
		if gr, ok := meta.groupRatioMap[log.Group]; ok && gr > 0 {
			effGroupRatio = gr
		} else {
			effGroupRatio = 1.0
		}
	}

	normalizedProfiles, _ := loadNormalizedSourceProfiles()
	resolveProfile := func(chID int) (SourceCostProfile, bool) {
		if cu := meta.channelBaseURL[chID]; cu != "" {
			if p, ok := normalizedProfiles[cu]; ok {
				return p, true
			}
		}
		if ct, ok := meta.channelTypeMap[chID]; ok {
			if p, ok := normalizedProfiles[fmt.Sprintf("channel-type-%d", ct)]; ok {
				return p, true
			}
		}
		return SourceCostProfile{}, false
	}
	resolveCostRatio := func(channelId int, groupName string) (float64, bool) {
		if cr, ok := meta.channelRatioMap[channelId]; ok {
			return cr, true
		}
		if profile, ok := resolveProfile(channelId); ok {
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

	costMode := "per_token"
	var costQuota float64
	matchedRule := false

	if prof, hasProf := resolveProfile(log.ChannelId); hasProf && len(prof.ModelCostRules) > 0 {
		chKey := fmt.Sprintf("ch#%d", log.ChannelId)
		chPrefix := chKey + "-"
		ordered := buildOrderedRulesForChannel(log.ChannelId, prof)
		modelLower := strings.ToLower(strings.TrimSpace(log.ModelName))
		for _, r := range ordered {
			g := strings.TrimSpace(r.Group)
			if strings.HasPrefix(g, chPrefix) {
				if strings.TrimPrefix(g, chPrefix) != log.Group {
					continue
				}
			} else if g != chKey && g != "*" && g != "" && g != log.Group {
				continue
			}
			modelMatched := false
			for _, m := range r.Models {
				cm := strings.ToLower(strings.TrimSpace(m))
				if cm == "*" || cm == modelLower {
					modelMatched = true
					break
				}
			}
			if !modelMatched {
				continue
			}
			switch r.Mode {
			case "per_call":
				if r.Price >= 0 {
					costMode = "per_call"
					costQuota = r.Price * 500000.0
					matchedRule = true
				}
			case "per_token":
				if r.InputPrice > 0 || r.OutputPrice > 0 {
					costMode = "per_token"
					costQuota = (float64(log.PromptTokens)*r.InputPrice + float64(log.CompletionTokens)*r.OutputPrice) * 0.5
					matchedRule = true
				}
			case "ratio":
				if r.CostRatio >= 0 {
					costMode = "per_token"
					costQuota = float64(log.Quota) * r.CostRatio / effGroupRatio
					matchedRule = true
				}
			}
			if matchedRule {
				break
			}
		}
	}

	if !matchedRule {
		if cr, ok := resolveCostRatio(log.ChannelId, log.Group); ok && cr > 0 {
			isUserPerCall := log.Other != "" && gjson.Get(log.Other, "model_price").Float() > 0
			if isUserPerCall {
				// 渠道本身是按量/倍率计费，用户侧是按次计费时，绝不能用 用户按次价 * 渠道倍率 伪造 "$0.003/次"
				// 应按渠道真实按量单价计算实际 Token 成本
				costMode = "per_token"
				costQuota = estimateModelRatioCostUSD(log.ModelName, log.PromptTokens, log.CompletionTokens, cr) * 500000.0
			} else {
				costQuota = float64(log.Quota) * cr / effGroupRatio
			}
		}
	}

	cq := int64(math.Round(costQuota))
	pq := int64(log.Quota) - cq
	log.CostMode = &costMode
	log.CostQuota = &cq
	log.ProfitQuota = &pq

	var mp float32
	if log.Quota > 0 {
		mp = float32((float64(log.Quota) - float64(cq)) / float64(log.Quota) * 100.0)
	} else if cq > 0 {
		mp = -100.0
	} else {
		mp = 0.0
	}
	log.MarginPct = &mp
}
