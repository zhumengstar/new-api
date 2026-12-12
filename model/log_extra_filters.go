package model

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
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

// ParseLogExtraFilters 从 HTTP query 解析多维度筛选参数。
func ParseLogExtraFilters(c *gin.Context) LogExtraFilters {
	if c == nil {
		return LogExtraFilters{}
	}
	var f LogExtraFilters
	switch strings.ToLower(strings.TrimSpace(c.Query("cost_mode"))) {
	case "per_call", "per_token", "ratio":
		f.CostMode = strings.ToLower(strings.TrimSpace(c.Query("cost_mode")))
	}
	if raw := strings.TrimSpace(c.Query("min_margin_pct")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			f.MinMarginPct = &v
		}
	}
	if raw := strings.TrimSpace(c.Query("max_margin_pct")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			f.MaxMarginPct = &v
		}
	}
	if raw := strings.TrimSpace(c.Query("min_input_tokens")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			f.MinInputTokens = &v
		}
	}
	if raw := strings.TrimSpace(c.Query("max_input_tokens")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			f.MaxInputTokens = &v
		}
	}
	switch strings.ToLower(strings.TrimSpace(c.Query("cache_status"))) {
	case "hit", "miss":
		f.CacheStatus = strings.ToLower(strings.TrimSpace(c.Query("cache_status")))
	}
	switch strings.ToLower(strings.TrimSpace(c.Query("retry_status"))) {
	case "single", "retried":
		f.RetryStatus = strings.ToLower(strings.TrimSpace(c.Query("retry_status")))
	}
	switch strings.ToLower(strings.TrimSpace(c.Query("stream_status"))) {
	case "eof", "client_gone", "error", "block":
		f.StreamStatus = strings.ToLower(strings.TrimSpace(c.Query("stream_status")))
	}
	switch strings.ToLower(strings.TrimSpace(c.Query("billing_path"))) {
	case "usage", "local", "estimated":
		f.BillingPath = strings.ToLower(strings.TrimSpace(c.Query("billing_path")))
	}
	return f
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
	var f LogExtraFilters
	switch strings.ToLower(strings.TrimSpace(vals.Get("cost_mode"))) {
	case "per_call", "per_token", "ratio":
		f.CostMode = strings.ToLower(strings.TrimSpace(vals.Get("cost_mode")))
	}
	if s := strings.TrimSpace(vals.Get("min_margin_pct")); s != "" {
		if v, e := strconv.ParseFloat(s, 64); e == nil {
			f.MinMarginPct = &v
		}
	}
	if s := strings.TrimSpace(vals.Get("max_margin_pct")); s != "" {
		if v, e := strconv.ParseFloat(s, 64); e == nil {
			f.MaxMarginPct = &v
		}
	}
	if s := strings.TrimSpace(vals.Get("min_input_tokens")); s != "" {
		if v, e := strconv.Atoi(s); e == nil && v >= 0 {
			f.MinInputTokens = &v
		}
	}
	if s := strings.TrimSpace(vals.Get("max_input_tokens")); s != "" {
		if v, e := strconv.Atoi(s); e == nil && v >= 0 {
			f.MaxInputTokens = &v
		}
	}
	switch strings.ToLower(strings.TrimSpace(vals.Get("cache_status"))) {
	case "hit", "miss":
		f.CacheStatus = strings.ToLower(strings.TrimSpace(vals.Get("cache_status")))
	}
	switch strings.ToLower(strings.TrimSpace(vals.Get("retry_status"))) {
	case "single", "retried":
		f.RetryStatus = strings.ToLower(strings.TrimSpace(vals.Get("retry_status")))
	}
	switch strings.ToLower(strings.TrimSpace(vals.Get("stream_status"))) {
	case "eof", "client_gone", "error", "block":
		f.StreamStatus = strings.ToLower(strings.TrimSpace(vals.Get("stream_status")))
	}
	switch strings.ToLower(strings.TrimSpace(vals.Get("billing_path"))) {
	case "usage", "local", "estimated":
		f.BillingPath = strings.ToLower(strings.TrimSpace(vals.Get("billing_path")))
	}
	return f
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
		tx = tx.Where(otherCol + ` LIKE '%"cache_tokens":%' AND ` + otherCol + ` NOT LIKE '%"cache_tokens":0%'`)
	} else if f.CacheStatus == "miss" {
		tx = tx.Where(`(` + otherCol + ` IS NULL OR ` + otherCol + ` NOT LIKE '%"cache_tokens":%' OR ` + otherCol + ` LIKE '%"cache_tokens":0%')`)
	}

	if f.RetryStatus == "retried" {
		tx = tx.Where(otherCol + ` LIKE '%"use_channel":[%,%'`)
	} else if f.RetryStatus == "single" {
		tx = tx.Where(`(` + otherCol + ` IS NULL OR ` + otherCol + ` NOT LIKE '%"use_channel":[%,%')`)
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
		tx = applyLogCostModeFilter(tx, f.CostMode, prefix)
	}
	if f.MinMarginPct != nil || f.MaxMarginPct != nil {
		tx = applyLogMarginPctFilter(tx, f.MinMarginPct, f.MaxMarginPct, prefix)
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
// 业务上「按量 (per_token)」直接取 NOT(perCallSQL)，SQL 体积缩小 90%+，执行速度显著提升。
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

	var groupRatioArgs []any
	groupCaseParts := []string{"CASE"}
	for g, r := range meta.groupRatioMap {
		if r > 0 {
			groupCaseParts = append(groupCaseParts, fmt.Sprintf("WHEN %s = ? THEN %.8f", groupCol, r))
			groupRatioArgs = append(groupRatioArgs, g)
		}
	}
	groupCaseParts = append(groupCaseParts, "ELSE 1.0 END")
	groupRatioExpr := "(" + strings.Join(groupCaseParts, " ") + ")"

	matchMarginPct := func(costRatio, groupRatio float64) bool {
		if groupRatio <= 0 {
			groupRatio = 1.0
		}
		marginPct := (1.0 - costRatio/groupRatio) * 100.0
		if minPct != nil && marginPct < *minPct {
			return false
		}
		if maxPct != nil && marginPct > *maxPct {
			return false
		}
		return true
	}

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

	allGroups := make([]string, 0, len(meta.groupRatioMap))
	for g := range meta.groupRatioMap {
		allGroups = append(allGroups, g)
	}
	sort.Strings(allGroups)

	var orClauses []string
	var orArgs []any
	var alwaysMatchChIDs []int
	chIDsByGroupSet := make(map[string][]int)
	groupSetValues := make(map[string][]string)

	for chID := range meta.channelTypeMap {
		prof, hasProf := resolveProfile(chID)
		if !hasProf || len(prof.ModelCostRules) == 0 {
			// 纯倍率渠道：在 Go 中预判匹配的分组集合，SQL 退化为极快的 IN 查询（零逐行算术开销）
			var matched []string
			for _, g := range allGroups {
				gr := meta.groupRatioMap[g]
				cr, hasCost := resolveCostRatio(chID, g)
				if !hasCost {
					cr = 0
				}
				if matchMarginPct(cr, gr) {
					matched = append(matched, g)
				}
			}
			if len(matched) == 0 {
				continue
			}
			if len(matched) == len(allGroups) {
				alwaysMatchChIDs = append(alwaysMatchChIDs, chID)
			} else {
				key := strings.Join(matched, "\x00")
				chIDsByGroupSet[key] = append(chIDsByGroupSet[key], chID)
				groupSetValues[key] = matched
			}
			continue
		}

		// 有模型级规则的少数渠道：构建精确 CASE 表达式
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
					costExpr = fmt.Sprintf("(%s * %.8f / %s)", quotaCol, r.CostRatio, groupRatioExpr)
					exprArgs = append(exprArgs, groupRatioArgs...)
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
			fallbackExpr = fmt.Sprintf("(%s * %.8f / %s)", quotaCol, cr, groupRatioExpr)
			fallbackArgs = append(fallbackArgs, groupRatioArgs...)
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

	if len(alwaysMatchChIDs) > 0 {
		orClauses = append(orClauses, fmt.Sprintf("(%s IN (?) AND %s > 0)", chCol, quotaCol))
		orArgs = append(orArgs, alwaysMatchChIDs)
	}
	for key, ids := range chIDsByGroupSet {
		orClauses = append(orClauses, fmt.Sprintf("(%s IN (?) AND %s IN (?) AND %s > 0)", chCol, groupCol, quotaCol))
		orArgs = append(orArgs, ids, groupSetValues[key])
	}

	if len(orClauses) == 0 {
		return tx.Where("1 = 0")
	}
	return tx.Where("("+strings.Join(orClauses, " OR ")+")", orArgs...)
}
