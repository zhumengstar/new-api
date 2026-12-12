package model

import (
	"encoding/json"
	"math"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var multiPartPublicSuffixes = map[string]struct{}{
	"com.cn": {}, "net.cn": {}, "org.cn": {}, "gov.cn": {}, "ac.cn": {},
	"com.hk": {}, "com.tw": {}, "co.uk": {}, "org.uk": {}, "co.jp": {},
	"ne.jp": {}, "or.jp": {}, "co.kr": {}, "com.sg": {}, "com.au": {},
	"cc.cd": {}, "eu.org": {}, "us.kg": {}, "pp.ua": {}, "qzz.io": {},
}

var multiTenantHostSuffixes = []string{
	".pages.dev",
	".workers.dev",
	".vercel.app",
	".netlify.app",
	".hf.space",
	".railway.app",
	".render.com",
	".fly.dev",
	".googleapis.com",
	".volces.com",
	".aliyuncs.com",
}

var knownRelayConsoleMap = map[string]string{
	"https://direct.apiloop.top":             "https://www.apiloop.top",
	"https://direct-vapi.chuangxiangai.asia": "https://vapi.chuangxiangai.asia",
	"https://global-api.mysandbox.vip":       "https://mysandbox.vip",
	"https://cnd-coo-new.pages.dev":          "https://api.code-relay.com",
	"https://fuck.cccapi.top":                "https://cccapi.top",
	"https://api.vakv.cn":                    "https://vakv.cn",
	"https://monkeyapi.net":                  "https://stable.monkeyapi.net",
	"https://api.change2pro.com":             "https://change2pro.com",
	"https://direct.hongai.co":               "https://hongai.co",
	"https://www.loomex.best":                "https://loomex.best",
	"https://api.auash.com":                  "https://auash.com",
	"https://api.pandatk.com":                "https://pandatk.com",
}

// ResolveKnownRelayConsoleURL 若传入的是纯 API 转发子域名（如 api.change2pro.com / direct.hongai.co），自动映射为其对应的真实控制台域名
func ResolveKnownRelayConsoleURL(rawURL string) string {
	trimmed := strings.TrimRight(strings.ToLower(strings.TrimSpace(rawURL)), "/")
	if mapped, ok := knownRelayConsoleMap[trimmed]; ok && mapped != "" {
		return mapped
	}
	return strings.TrimRight(strings.TrimSpace(rawURL), "/")
}

var defaultOneToTenRechargeRootDomains = map[string]float64{
	"yottsuno.online":    0.1,
	"aizhongzhuan.com":   0.1,
	"aotianzz.xyz":       0.1,
	"chuangxiangai.asia": 0.1,
	"zz1cc.cc.cd":        0.1,
	"maok.shop":          0.1,
}

// ExtractCanonicalSiteKey 将同一站点的不同子域名（如 mysandbox.vip 与 global-api.mysandbox.vip、direct.apiloop.top 与 www.apiloop.top）归一为同一个站点主键
func ExtractCanonicalSiteKey(rawURL string, dashboardURL string) string {
	trimmed := strings.TrimRight(strings.ToLower(strings.TrimSpace(rawURL)), "/")
	if trimmed == "" || trimmed == "default" {
		return "default"
	}

	target := trimmed
	if mapped, ok := knownRelayConsoleMap[trimmed]; ok && mapped != "" {
		target = mapped
	}
	dashTrimmed := strings.TrimRight(strings.ToLower(strings.TrimSpace(dashboardURL)), "/")
	if dashTrimmed != "" && dashTrimmed != "default" {
		target = dashTrimmed
	}

	parseStr := target
	if !strings.Contains(parseStr, "://") {
		parseStr = "https://" + parseStr
	}
	u, err := url.Parse(parseStr)
	if err != nil || u.Hostname() == "" {
		return trimmed
	}

	host := strings.ToLower(u.Hostname())
	// IP 地址或本机回环保留完整 scheme://host:port（例如 147.124.216.251:18333 与 :8317 是不同服务）
	if net.ParseIP(host) != nil || host == "localhost" {
		return strings.ToLower(u.Scheme + "://" + u.Host)
	}

	// 多租户 PaaS 或官方云厂商域名保留完整 host
	for _, sfx := range multiTenantHostSuffixes {
		if strings.HasSuffix(host, sfx) {
			return host
		}
	}

	parts := strings.Split(host, ".")
	if len(parts) <= 2 {
		return host
	}
	lastTwo := parts[len(parts)-2] + "." + parts[len(parts)-1]
	if _, isMultiSuffix := multiPartPublicSuffixes[lastTwo]; isMultiSuffix && len(parts) >= 3 {
		return parts[len(parts)-3] + "." + lastTwo
	}
	return lastTwo
}

// ResolveEffectiveDiscountScale 计算真实美金折算系数（如 1:10 充值返回 0.1，用户若填 10 也自动折算为 1/10=0.1）
func ResolveEffectiveDiscountScale(rawURL string, configuredScale float64, groupRatios map[string]float64) float64 {
	if configuredScale > 0 && configuredScale != 1 {
		if configuredScale > 1 {
			return math.Round((1.0/configuredScale)*1000000) / 1000000
		}
		return configuredScale
	}
	siteKey := ExtractCanonicalSiteKey(rawURL, "")
	if scale, ok := defaultOneToTenRechargeRootDomains[siteKey]; ok && scale > 0 {
		return scale
	}
	// 若上游分组中 CCMAX / Claude Max 倍率 >= 8（如 10x / 11x / 12x / 13x / 23x），自动判定为 1:10 虚拟刀站点
	for g, r := range groupRatios {
		lowerG := strings.ToLower(g)
		if (strings.Contains(lowerG, "ccmax") || strings.Contains(lowerG, "claude max") || strings.Contains(lowerG, "claude-max")) && r >= 8 && r <= 35 {
			return 0.1
		}
	}
	return 1.0
}

// ComputeRealUpstreamBalance 根据账面余额与充值折算系数计算真实美金余额
func ComputeRealUpstreamBalance(rawBalance *float64, effectiveScale float64) *float64 {
	if rawBalance == nil {
		return nil
	}
	if effectiveScale <= 0 {
		effectiveScale = 1.0
	}
	if effectiveScale > 1 {
		effectiveScale = 1.0 / effectiveScale
	}
	val := math.Round((*rawBalance*effectiveScale)*10000) / 10000
	return &val
}

const LegacyUpstreamSourceCostOptionKey = "UpstreamSourceCostConfig"

type SourceModelCostRule struct {
	Group            string   `json:"group"`                        // "*" 表示该地址下所有分组通用，或指定具体分组名
	Models           []string `json:"models"`                       // 模型名称列表
	Mode             string   `json:"mode"`                         // "per_call" (按次 $/次), "per_token" (按量 $/M tokens), "ratio" (按模型独立倍率 x)
	Price            float64  `json:"price,omitempty"`              // mode == "per_call" 时的单次成本 ($/次)
	MinInputTokens   int      `json:"min_input_tokens,omitempty"`   // mode == "per_call" 时输入 >= 该 token 数优先走此按次渠道（0=不启用）
	StrictMinInput   bool     `json:"strict_min_input,omitempty"`   // true 时严格限制：输入未达 MinInputTokens 绝不路由到此渠道（含兜底）
	InputPrice       float64  `json:"input_price,omitempty"`        // mode == "per_token" 时的输入成本 ($/1M tokens)
	OutputPrice      float64  `json:"output_price,omitempty"`       // mode == "per_token" 时的输出成本 ($/1M tokens)
	CostRatio        float64  `json:"cost_ratio,omitempty"`         // mode == "ratio" 时的模型独立成本倍率 (x)
	CacheReadRatio   float64  `json:"cache_read_ratio,omitempty"`   // 可选：缓存读取折扣倍率 (如 0.1)
	CacheCreateRatio float64  `json:"cache_create_ratio,omitempty"` // 可选：缓存创建倍率 (如 1.25)
}

// UpstreamRemoteModelPricing 上游分组下单个模型的完整价格与倍率信息
type UpstreamRemoteModelPricing struct {
	ModelName              string             `json:"model_name"`
	DisplayName            string             `json:"display_name,omitempty"`
	Description            string             `json:"description,omitempty"`
	VendorName             string             `json:"vendor_name,omitempty"`
	Tags                   string             `json:"tags,omitempty"`
	QuotaType              int                `json:"quota_type"` // 0 = 按量计费 ($/M tokens), 1 = 按次计费 ($/次)
	BillingMode            string             `json:"billing_mode,omitempty"`
	BillingExpr            string             `json:"billing_expr,omitempty"`
	BillingExprSummary     string             `json:"billing_expr_summary,omitempty"`
	ModelRatio             float64            `json:"model_ratio,omitempty"`
	CompletionRatio        float64            `json:"completion_ratio,omitempty"`
	CacheRatio             *float64           `json:"cache_ratio,omitempty"`
	CreateCacheRatio       *float64           `json:"create_cache_ratio,omitempty"`
	ImageRatio             *float64           `json:"image_ratio,omitempty"`
	AudioRatio             *float64           `json:"audio_ratio,omitempty"`
	AudioCompletionRatio   *float64           `json:"audio_completion_ratio,omitempty"`
	ModelPrice             float64            `json:"model_price,omitempty"`
	RawCallPrice           *float64           `json:"raw_call_price,omitempty"`
	EffectiveCallPrice     *float64           `json:"effective_call_price,omitempty"`
	RawInputPrice          *float64           `json:"raw_input_price,omitempty"`
	RawOutputPrice         *float64           `json:"raw_output_price,omitempty"`
	RawCacheReadPrice      *float64           `json:"raw_cache_read_price,omitempty"`
	RawCacheWritePrice     *float64           `json:"raw_cache_write_price,omitempty"`
	EffectiveInputPrice    *float64           `json:"effective_input_price,omitempty"`
	EffectiveOutputPrice   *float64           `json:"effective_output_price,omitempty"`
	EffectiveCacheRead     *float64           `json:"effective_cache_read_price,omitempty"`
	EffectiveCacheWrite    *float64           `json:"effective_cache_write_price,omitempty"`
	SupportedEndpointTypes []string           `json:"supported_endpoint_types,omitempty"`
	Aliases                []string           `json:"aliases,omitempty"`
	ModelNote              string             `json:"model_note,omitempty"`
	MediaResolutionRatios  map[string]float64 `json:"media_resolution_ratios,omitempty"`
	MediaFeatureRatios     map[string]float64 `json:"media_feature_ratios,omitempty"`
	MediaCapabilities      []string           `json:"media_capabilities,omitempty"`
	PriceSource            string             `json:"price_source,omitempty"`
}

// UpstreamRemoteGroupInfo 上游站点真实分组、分组倍率与对应自动生成/匹配的 API Key
type UpstreamRemoteGroupInfo struct {
	GroupID         int                          `json:"group_id,omitempty"`          // Sub2API group_id (可选)
	GroupName       string                       `json:"group_name"`                  // 上游分组名称
	Description     string                       `json:"description,omitempty"`       // 上游分组描述
	RawRatio        float64                      `json:"raw_ratio"`                   // 上游站点原始分组倍率
	EffectiveRatio  float64                      `json:"effective_ratio"`             // 乘以充值折算系数(如 1:10 -> x0.1)后的真实成本倍率
	PreviousRatio   *float64                     `json:"previous_ratio,omitempty"`    // 若最近一次拉取发生倍率变化，记录变化前的原始倍率
	RatioChangedAt  int64                        `json:"ratio_changed_at,omitempty"`  // 倍率变化时间戳
	APIKey          string                       `json:"api_key,omitempty"`           // 该分组对应的上游 API Key (sk-...)
	TokenID         int                          `json:"token_id,omitempty"`          // 上游 Token ID
	TokenName       string                       `json:"token_name,omitempty"`        // 上游 Token 名称
	AutoCreated     bool                         `json:"auto_created,omitempty"`      // 是否自动创建
	BoundChannelIDs []int                        `json:"bound_channel_ids,omitempty"` // 本站已绑定该 Key 的渠道 ID 列表
	AccountVerified bool                         `json:"account_verified,omitempty"`  // 是否通过账号级认证获取（非公开匿名降级）
	ModelCount      int                          `json:"model_count,omitempty"`       // 该分组下可用模型总数
	Models          []UpstreamRemoteModelPricing `json:"models,omitempty"`            // 该分组下可用模型及完整价格列表
	SyncedAt        int64                        `json:"synced_at,omitempty"`         // 最近同步时间戳
}

// UpstreamRatioChangeAlert 上游分组倍率变化告警记录
type UpstreamRatioChangeAlert struct {
	ID                string  `json:"id"`
	BaseURL           string  `json:"base_url"`
	GroupName         string  `json:"group_name"`
	OldRawRatio       float64 `json:"old_raw_ratio"`
	NewRawRatio       float64 `json:"new_raw_ratio"`
	OldEffRatio       float64 `json:"old_eff_ratio"`
	NewEffRatio       float64 `json:"new_eff_ratio"`
	OldRatio          float64 `json:"old_ratio"`
	NewRatio          float64 `json:"new_ratio"`
	OldEffectiveRatio float64 `json:"old_effective_ratio"`
	NewEffectiveRatio float64 `json:"new_effective_ratio"`
	DetectedAt        int64   `json:"detected_at"`
	Acknowledged      bool    `json:"acknowledged,omitempty"`
}

type SourceCostProfile struct {
	BaseURL             string                     `json:"base_url"`
	WechatName          string                     `json:"wechat_name,omitempty"`
	DashboardURL        string                     `json:"dashboard_url,omitempty"`
	UpstreamUsername    string                     `json:"upstream_username,omitempty"`
	UpstreamPassword    string                     `json:"upstream_password,omitempty"`
	UpstreamUserID      string                     `json:"upstream_user_id,omitempty"`
	UpstreamAccessToken  string                     `json:"upstream_access_token,omitempty"`
	UpstreamRefreshToken string                     `json:"upstream_refresh_token,omitempty"`
	UpstreamPlatform    string                     `json:"upstream_platform,omitempty"` // "newapi" | "sub2api" | "internal" | "official" | "auto"
	CostDiscountScale   float64                    `json:"cost_discount_scale,omitempty"`
	UpstreamBalance     *float64                   `json:"upstream_balance,omitempty"`
	UpstreamUsedQuota   *float64                   `json:"upstream_used_quota,omitempty"`
	UpstreamUpdatedAt   int64                      `json:"upstream_updated_at,omitempty"`
	CreatedAt           int64                      `json:"created_at,omitempty"`
	DefaultCostRatio    float64                    `json:"default_cost_ratio,omitempty"`
	CostTier            int                        `json:"cost_tier,omitempty"`
	GroupCostRatios     map[string]float64         `json:"group_cost_ratios,omitempty"`
	ChannelCostRatios   map[int]float64            `json:"channel_cost_ratios,omitempty"`
	ModelCostRules      []SourceModelCostRule      `json:"model_cost_rules,omitempty"`
	ModelPrices         map[string]float64         `json:"model_prices,omitempty"`
	UpstreamGroups      []UpstreamRemoteGroupInfo  `json:"upstream_groups,omitempty"`
	RatioChangeAlerts   []UpstreamRatioChangeAlert `json:"ratio_change_alerts,omitempty"`
}

// UpstreamSource 独立持久化上游站点档案表（替代旧版 options.UpstreamSourceCostConfig 大 JSON 与代码硬编码）
type UpstreamSource struct {
	Id                    int      `json:"id" gorm:"primaryKey"`
	BaseURL               string   `json:"base_url" gorm:"column:base_url;type:varchar(255);uniqueIndex;not null"`
	WechatName            string   `json:"wechat_name" gorm:"column:wechat_name;type:varchar(128)"`
	DashboardURL          string   `json:"dashboard_url" gorm:"column:dashboard_url;type:varchar(255)"`
	UpstreamUsername      string   `json:"upstream_username" gorm:"column:upstream_username;type:varchar(255)"`
	UpstreamPassword      string   `json:"-" gorm:"column:upstream_password;type:text"`
	UpstreamUserID        string   `json:"upstream_user_id" gorm:"column:upstream_user_id;type:varchar(64)"`
	UpstreamAccessToken   string   `json:"-" gorm:"column:upstream_access_token;type:text"`
	UpstreamRefreshToken  string   `json:"-" gorm:"column:upstream_refresh_token;type:text"`
	UpstreamPlatform      string   `json:"upstream_platform" gorm:"column:upstream_platform;type:varchar(32);default:'auto'"`
	CostDiscountScale     float64  `json:"cost_discount_scale" gorm:"column:cost_discount_scale;type:double precision;default:1"`
	UpstreamBalance       *float64 `json:"upstream_balance" gorm:"column:upstream_balance;type:double precision"`
	UpstreamUsedQuota     *float64 `json:"upstream_used_quota" gorm:"column:upstream_used_quota;type:double precision"`
	UpstreamUpdatedAt     int64    `json:"upstream_updated_at" gorm:"column:upstream_updated_at;type:bigint;default:0"`
	DefaultCostRatio      float64  `json:"default_cost_ratio" gorm:"column:default_cost_ratio;type:double precision;default:0"`
	CostTier              int      `json:"cost_tier" gorm:"column:cost_tier;default:0"`
	GroupCostRatiosJSON   string   `json:"-" gorm:"column:group_cost_ratios;type:text"`
	ChannelCostRatiosJSON string   `json:"-" gorm:"column:channel_cost_ratios;type:text"`
	ModelCostRulesJSON    string   `json:"-" gorm:"column:model_cost_rules;type:text"`
	ModelPricesJSON       string   `json:"-" gorm:"column:model_prices;type:text"`
	UpstreamGroupsJSON    string   `json:"-" gorm:"column:upstream_groups;type:text"`
	RatioChangeAlertsJSON string   `json:"-" gorm:"column:ratio_change_alerts;type:text"`
	CreatedAt             int64    `json:"created_at" gorm:"column:created_at;type:bigint;autoCreateTime"`
	UpdatedAt             int64    `json:"updated_at" gorm:"column:updated_at;type:bigint;autoUpdateTime"`
}

func (UpstreamSource) TableName() string {
	return "upstream_sources"
}

var ensureUpstreamSourceColsOnce sync.Once

func ensureUpstreamSourceExtraColumns() {
	if DB == nil {
		return
	}
	ensureUpstreamSourceColsOnce.Do(func() {
		_ = DB.Exec("ALTER TABLE upstream_sources ADD COLUMN IF NOT EXISTS upstream_groups text DEFAULT ''").Error
		_ = DB.Exec("ALTER TABLE upstream_sources ADD COLUMN IF NOT EXISTS ratio_change_alerts text DEFAULT ''").Error
		_ = DB.Exec("ALTER TABLE upstream_sources ADD COLUMN IF NOT EXISTS upstream_refresh_token text DEFAULT ''").Error
	})
}

const upstreamSecretEncPrefix = "enc:v1:"
const maxUpstreamSecretLen = 2048

func decryptOrPlaintext(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxUpstreamSecretLen*2 {
		return ""
	}
	if strings.HasPrefix(trimmed, upstreamSecretEncPrefix) {
		if dec, err := common.DecryptSecret(strings.TrimPrefix(trimmed, upstreamSecretEncPrefix)); err == nil {
			return dec
		}
		// 解密失败绝不把密文原样返回，彻底杜绝二次加密指数膨胀
		return ""
	}
	if dec, err := common.DecryptSecret(trimmed); err == nil {
		return dec
	}
	// 兼容旧版未加密明文，但超过长度上限的直接视作损坏密文丢弃
	if len(trimmed) > maxUpstreamSecretLen {
		return ""
	}
	return trimmed
}

func encryptOrFallback(plain string) string {
	trimmed := strings.TrimSpace(plain)
	if trimmed == "" || len(trimmed) > maxUpstreamSecretLen {
		return ""
	}
	if strings.HasPrefix(trimmed, upstreamSecretEncPrefix) {
		return trimmed
	}
	if enc, err := common.EncryptSecret(trimmed); err == nil {
		return upstreamSecretEncPrefix + enc
	}
	return trimmed
}

func (u *UpstreamSource) ToProfile() SourceCostProfile {
	scale := u.CostDiscountScale
	if scale <= 0 {
		scale = 1.0
	}
	p := SourceCostProfile{
		BaseURL:             u.BaseURL,
		WechatName:          u.WechatName,
		DashboardURL:        u.DashboardURL,
		UpstreamUsername:    u.UpstreamUsername,
		UpstreamPassword:    decryptOrPlaintext(u.UpstreamPassword),
		UpstreamUserID:      u.UpstreamUserID,
		UpstreamAccessToken:  decryptOrPlaintext(u.UpstreamAccessToken),
		UpstreamRefreshToken: decryptOrPlaintext(u.UpstreamRefreshToken),
		UpstreamPlatform:    u.UpstreamPlatform,
		CostDiscountScale:   scale,
		UpstreamBalance:     u.UpstreamBalance,
		UpstreamUsedQuota:   u.UpstreamUsedQuota,
		UpstreamUpdatedAt:   u.UpstreamUpdatedAt,
		CreatedAt:           u.CreatedAt,
		DefaultCostRatio:    u.DefaultCostRatio,
		CostTier:            u.CostTier,
		GroupCostRatios:     make(map[string]float64),
		ChannelCostRatios:   make(map[int]float64),
		ModelCostRules:      make([]SourceModelCostRule, 0),
		ModelPrices:         make(map[string]float64),
		UpstreamGroups:      make([]UpstreamRemoteGroupInfo, 0),
		RatioChangeAlerts:   make([]UpstreamRatioChangeAlert, 0),
	}
	if u.GroupCostRatiosJSON != "" {
		_ = json.Unmarshal([]byte(u.GroupCostRatiosJSON), &p.GroupCostRatios)
	}
	if u.ChannelCostRatiosJSON != "" {
		_ = json.Unmarshal([]byte(u.ChannelCostRatiosJSON), &p.ChannelCostRatios)
	}
	if u.ModelCostRulesJSON != "" {
		_ = json.Unmarshal([]byte(u.ModelCostRulesJSON), &p.ModelCostRules)
	}
	if u.ModelPricesJSON != "" {
		_ = json.Unmarshal([]byte(u.ModelPricesJSON), &p.ModelPrices)
	}
	if u.UpstreamGroupsJSON != "" {
		_ = json.Unmarshal([]byte(u.UpstreamGroupsJSON), &p.UpstreamGroups)
	}
	if u.RatioChangeAlertsJSON != "" {
		_ = json.Unmarshal([]byte(u.RatioChangeAlertsJSON), &p.RatioChangeAlerts)
		for i := range p.RatioChangeAlerts {
			a := &p.RatioChangeAlerts[i]
			if a.OldRatio == 0 && a.OldRawRatio != 0 {
				a.OldRatio = a.OldRawRatio
			}
			if a.NewRatio == 0 && a.NewRawRatio != 0 {
				a.NewRatio = a.NewRawRatio
			}
			if a.OldEffectiveRatio == 0 && a.OldEffRatio != 0 {
				a.OldEffectiveRatio = a.OldEffRatio
			}
			if a.NewEffectiveRatio == 0 && a.NewEffRatio != 0 {
				a.NewEffectiveRatio = a.NewEffRatio
			}
			if a.OldRawRatio == 0 && a.OldRatio != 0 {
				a.OldRawRatio = a.OldRatio
			}
			if a.NewRawRatio == 0 && a.NewRatio != 0 {
				a.NewRawRatio = a.NewRatio
			}
			if a.OldEffRatio == 0 && a.OldEffectiveRatio != 0 {
				a.OldEffRatio = a.OldEffectiveRatio
			}
			if a.NewEffRatio == 0 && a.NewEffectiveRatio != 0 {
				a.NewEffRatio = a.NewEffectiveRatio
			}
		}
	}
	return p
}

func UpstreamSourceFromProfile(cleanKey string, p SourceCostProfile) UpstreamSource {
	baseKey := strings.TrimRight(strings.ToLower(strings.TrimSpace(cleanKey)), "/")
	if baseKey == "" {
		baseKey = strings.TrimRight(strings.ToLower(strings.TrimSpace(p.BaseURL)), "/")
	}
	scale := p.CostDiscountScale
	if scale <= 0 {
		scale = 1.0
	}
	platform := strings.TrimSpace(p.UpstreamPlatform)
	if platform == "" {
		platform = "auto"
	}

	var groupRatiosStr, chRatiosStr, rulesStr, pricesStr, upstreamGroupsStr, ratioAlertsStr string
	if len(p.GroupCostRatios) > 0 {
		if b, err := json.Marshal(p.GroupCostRatios); err == nil {
			groupRatiosStr = string(b)
		}
	}
	if len(p.ChannelCostRatios) > 0 {
		if b, err := json.Marshal(p.ChannelCostRatios); err == nil {
			chRatiosStr = string(b)
		}
	}
	if len(p.ModelCostRules) > 0 {
		if b, err := json.Marshal(p.ModelCostRules); err == nil {
			rulesStr = string(b)
		}
	}
	if len(p.ModelPrices) > 0 {
		if b, err := json.Marshal(p.ModelPrices); err == nil {
			pricesStr = string(b)
		}
	}
	if len(p.UpstreamGroups) > 0 {
		if b, err := json.Marshal(p.UpstreamGroups); err == nil {
			upstreamGroupsStr = string(b)
		}
	}
	if len(p.RatioChangeAlerts) > 0 {
		if b, err := json.Marshal(p.RatioChangeAlerts); err == nil {
			ratioAlertsStr = string(b)
		}
	}

	return UpstreamSource{
		BaseURL:               baseKey,
		WechatName:            strings.TrimSpace(p.WechatName),
		DashboardURL:          strings.TrimRight(strings.TrimSpace(p.DashboardURL), "/"),
		UpstreamUsername:      strings.TrimSpace(p.UpstreamUsername),
		UpstreamPassword:      encryptOrFallback(p.UpstreamPassword),
		UpstreamUserID:        strings.TrimSpace(p.UpstreamUserID),
		UpstreamAccessToken:   encryptOrFallback(p.UpstreamAccessToken),
		UpstreamRefreshToken:  encryptOrFallback(p.UpstreamRefreshToken),
		UpstreamPlatform:      platform,
		CostDiscountScale:     scale,
		UpstreamBalance:       p.UpstreamBalance,
		UpstreamUsedQuota:     p.UpstreamUsedQuota,
		UpstreamUpdatedAt:     p.UpstreamUpdatedAt,
		DefaultCostRatio:      p.DefaultCostRatio,
		CostTier:              p.CostTier,
		GroupCostRatiosJSON:   groupRatiosStr,
		ChannelCostRatiosJSON: chRatiosStr,
		ModelCostRulesJSON:    rulesStr,
		ModelPricesJSON:       pricesStr,
		UpstreamGroupsJSON:    upstreamGroupsStr,
		RatioChangeAlertsJSON: ratioAlertsStr,
	}
}

var upstreamSourceUpsertColumns = []string{
	"wechat_name",
	"dashboard_url",
	"upstream_username",
	"upstream_password",
	"upstream_user_id",
	"upstream_access_token",
	"upstream_platform",
	"cost_discount_scale",
	"upstream_balance",
	"upstream_used_quota",
	"upstream_updated_at",
	"default_cost_ratio",
	"cost_tier",
	"group_cost_ratios",
	"channel_cost_ratios",
	"model_cost_rules",
	"model_prices",
	"upstream_groups",
	"ratio_change_alerts",
	"updated_at",
}

// MigrateUpstreamSourcesFromOptionIfNeeded 启动时自动将旧版 options.UpstreamSourceCostConfig 迁移至独立表 upstream_sources
func MigrateUpstreamSourcesFromOptionIfNeeded(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	ensureUpstreamSourceExtraColumns()
	var opt Option
	if err := db.Where("key = ?", LegacyUpstreamSourceCostOptionKey).First(&opt).Error; err != nil || strings.TrimSpace(opt.Value) == "" {
		return nil
	}
	var legacyProfiles map[string]SourceCostProfile
	if err := json.Unmarshal([]byte(opt.Value), &legacyProfiles); err != nil || len(legacyProfiles) == 0 {
		return nil
	}

	var existing []UpstreamSource
	if err := db.Select("base_url").Find(&existing).Error; err != nil {
		return err
	}
	existingSet := make(map[string]struct{}, len(existing))
	for _, item := range existing {
		existingSet[item.BaseURL] = struct{}{}
	}

	toInsert := make([]UpstreamSource, 0)
	for k, prof := range legacyProfiles {
		cleanKey := strings.TrimRight(strings.ToLower(strings.TrimSpace(k)), "/")
		if cleanKey == "" {
			continue
		}
		if _, exists := existingSet[cleanKey]; exists {
			continue
		}
		prof.BaseURL = cleanKey
		toInsert = append(toInsert, UpstreamSourceFromProfile(cleanKey, prof))
	}
	if len(toInsert) == 0 {
		return nil
	}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "base_url"}},
		DoUpdates: clause.AssignmentColumns(upstreamSourceUpsertColumns),
	}).CreateInBatches(&toInsert, 50).Error
}

func LoadAllUpstreamSourceProfiles() map[string]SourceCostProfile {
	profiles := make(map[string]SourceCostProfile)
	if DB == nil {
		return profiles
	}
	ensureUpstreamSourceExtraColumns()
	var rows []UpstreamSource
	if err := DB.Find(&rows).Error; err == nil && len(rows) > 0 {
		for _, r := range rows {
			p := r.ToProfile()
			profiles[r.BaseURL] = p
		}
		return profiles
	}
	// 若表为空但旧版 Option 存在，即时触发迁移并加载
	_ = MigrateUpstreamSourcesFromOptionIfNeeded(DB)
	if err := DB.Find(&rows).Error; err == nil {
		for _, r := range rows {
			p := r.ToProfile()
			profiles[r.BaseURL] = p
		}
	}
	return profiles
}

func floatPtrEqual(a, b *float64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return math.Abs(*a-*b) < 1e-9
}

func reuseEncryptedIfUnchanged(oldEnc, newPlain, newEnc string) string {
	trimmedPlain := strings.TrimSpace(newPlain)
	if trimmedPlain == "" {
		return ""
	}
	if strings.HasPrefix(oldEnc, upstreamSecretEncPrefix) && decryptOrPlaintext(oldEnc) == trimmedPlain {
		return oldEnc
	}
	return newEnc
}

func buildUpstreamSourceDiffUpdates(oldRec, newRec UpstreamSource, profile SourceCostProfile) map[string]any {
	newRec.UpstreamPassword = reuseEncryptedIfUnchanged(oldRec.UpstreamPassword, profile.UpstreamPassword, newRec.UpstreamPassword)
	newRec.UpstreamAccessToken = reuseEncryptedIfUnchanged(oldRec.UpstreamAccessToken, profile.UpstreamAccessToken, newRec.UpstreamAccessToken)
	newRec.UpstreamRefreshToken = reuseEncryptedIfUnchanged(oldRec.UpstreamRefreshToken, profile.UpstreamRefreshToken, newRec.UpstreamRefreshToken)

	updates := make(map[string]any)
	if oldRec.WechatName != newRec.WechatName {
		updates["wechat_name"] = newRec.WechatName
	}
	if oldRec.DashboardURL != newRec.DashboardURL {
		updates["dashboard_url"] = newRec.DashboardURL
	}
	if oldRec.UpstreamUsername != newRec.UpstreamUsername {
		updates["upstream_username"] = newRec.UpstreamUsername
	}
	if oldRec.UpstreamPassword != newRec.UpstreamPassword {
		updates["upstream_password"] = newRec.UpstreamPassword
	}
	if oldRec.UpstreamUserID != newRec.UpstreamUserID {
		updates["upstream_user_id"] = newRec.UpstreamUserID
	}
	if oldRec.UpstreamAccessToken != newRec.UpstreamAccessToken {
		updates["upstream_access_token"] = newRec.UpstreamAccessToken
	}
	if oldRec.UpstreamRefreshToken != newRec.UpstreamRefreshToken {
		updates["upstream_refresh_token"] = newRec.UpstreamRefreshToken
	}
	if oldRec.UpstreamPlatform != newRec.UpstreamPlatform {
		updates["upstream_platform"] = newRec.UpstreamPlatform
	}
	if math.Abs(oldRec.CostDiscountScale-newRec.CostDiscountScale) > 1e-9 {
		updates["cost_discount_scale"] = newRec.CostDiscountScale
	}
	if !floatPtrEqual(oldRec.UpstreamBalance, newRec.UpstreamBalance) {
		updates["upstream_balance"] = newRec.UpstreamBalance
	}
	if !floatPtrEqual(oldRec.UpstreamUsedQuota, newRec.UpstreamUsedQuota) {
		updates["upstream_used_quota"] = newRec.UpstreamUsedQuota
	}
	if oldRec.UpstreamUpdatedAt != newRec.UpstreamUpdatedAt {
		updates["upstream_updated_at"] = newRec.UpstreamUpdatedAt
	}
	if math.Abs(oldRec.DefaultCostRatio-newRec.DefaultCostRatio) > 1e-9 {
		updates["default_cost_ratio"] = newRec.DefaultCostRatio
	}
	if oldRec.CostTier != newRec.CostTier {
		updates["cost_tier"] = newRec.CostTier
	}
	if oldRec.GroupCostRatiosJSON != newRec.GroupCostRatiosJSON {
		updates["group_cost_ratios"] = newRec.GroupCostRatiosJSON
	}
	if oldRec.ChannelCostRatiosJSON != newRec.ChannelCostRatiosJSON {
		updates["channel_cost_ratios"] = newRec.ChannelCostRatiosJSON
	}
	if oldRec.ModelCostRulesJSON != newRec.ModelCostRulesJSON {
		updates["model_cost_rules"] = newRec.ModelCostRulesJSON
	}
	if oldRec.ModelPricesJSON != newRec.ModelPricesJSON {
		updates["model_prices"] = newRec.ModelPricesJSON
	}
	if oldRec.UpstreamGroupsJSON != newRec.UpstreamGroupsJSON {
		updates["upstream_groups"] = newRec.UpstreamGroupsJSON
	}
	if oldRec.RatioChangeAlertsJSON != newRec.RatioChangeAlertsJSON {
		updates["ratio_change_alerts"] = newRec.RatioChangeAlertsJSON
	}
	return updates
}

func SaveUpstreamSourceProfile(cleanKey string, profile SourceCostProfile) error {
	if DB == nil {
		InvalidateUpstreamSourceProfilesCache()
		return nil
	}
	ensureUpstreamSourceExtraColumns()
	rec := UpstreamSourceFromProfile(cleanKey, profile)
	if rec.BaseURL == "" {
		return nil
	}
	var existing UpstreamSource
	err := DB.Where("base_url = ?", rec.BaseURL).First(&existing).Error
	if err == nil {
		updates := buildUpstreamSourceDiffUpdates(existing, rec, profile)
		if len(updates) == 0 {
			return nil
		}
		updates["updated_at"] = time.Now().Unix()
		InvalidateUpstreamSourceProfilesCache()
		return DB.Model(&UpstreamSource{}).Where("base_url = ?", rec.BaseURL).Updates(updates).Error
	}
	InvalidateUpstreamSourceProfilesCache()
	return DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "base_url"}},
		DoUpdates: clause.AssignmentColumns(upstreamSourceUpsertColumns),
	}).Create(&rec).Error
}

func SaveAllUpstreamSourceProfiles(profiles map[string]SourceCostProfile) error {
	if DB == nil || len(profiles) == 0 {
		InvalidateUpstreamSourceProfilesCache()
		return nil
	}
	ensureUpstreamSourceExtraColumns()
	var existingRows []UpstreamSource
	_ = DB.Find(&existingRows).Error
	existingMap := make(map[string]UpstreamSource, len(existingRows))
	for _, r := range existingRows {
		existingMap[r.BaseURL] = r
	}

	toInsert := make([]UpstreamSource, 0)
	dirtyCount := 0
	nowTs := time.Now().Unix()
	for k, p := range profiles {
		rec := UpstreamSourceFromProfile(k, p)
		if rec.BaseURL == "" {
			continue
		}
		if oldRec, exists := existingMap[rec.BaseURL]; exists {
			updates := buildUpstreamSourceDiffUpdates(oldRec, rec, p)
			if len(updates) == 0 {
				continue
			}
			updates["updated_at"] = nowTs
			if err := DB.Model(&UpstreamSource{}).Where("base_url = ?", rec.BaseURL).Updates(updates).Error; err != nil {
				return err
			}
			dirtyCount++
		} else {
			toInsert = append(toInsert, rec)
		}
	}
	if len(toInsert) > 0 {
		if err := DB.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "base_url"}},
			DoUpdates: clause.AssignmentColumns(upstreamSourceUpsertColumns),
		}).CreateInBatches(&toInsert, 50).Error; err != nil {
			return err
		}
		dirtyCount += len(toInsert)
	}
	if dirtyCount > 0 {
		InvalidateUpstreamSourceProfilesCache()
	}
	return nil
}

func DeleteUpstreamSourceProfiles(cleanKeys []string) error {
	InvalidateUpstreamSourceProfilesCache()
	if DB == nil || len(cleanKeys) == 0 {
		return nil
	}
	ensureUpstreamSourceExtraColumns()
	return DB.Where("base_url IN ?", cleanKeys).Delete(&UpstreamSource{}).Error
}

var (
	cachedProfilesMu sync.RWMutex
	cachedProfiles   map[string]SourceCostProfile
	cachedProfilesAt int64
)

// GetCachedUpstreamSourceProfiles 获取上游成本档案（带 120 秒内存缓存，保证选路与后台高并发性能，任何写入保存即时清除缓存）
func GetCachedUpstreamSourceProfiles() map[string]SourceCostProfile {
	now := time.Now().Unix()
	cachedProfilesMu.RLock()
	if cachedProfiles != nil && now-cachedProfilesAt < 120 {
		m := cachedProfiles
		cachedProfilesMu.RUnlock()
		return m
	}
	cachedProfilesMu.RUnlock()

	cachedProfilesMu.Lock()
	defer cachedProfilesMu.Unlock()
	if cachedProfiles != nil && now-cachedProfilesAt < 120 {
		return cachedProfiles
	}
	m := LoadAllUpstreamSourceProfiles()
	cachedProfiles = m
	cachedProfilesAt = now
	return m
}

func InvalidateUpstreamSourceProfilesCache() {
	cachedProfilesMu.Lock()
	cachedProfiles = nil
	cachedProfilesAt = 0
	cachedProfilesMu.Unlock()
}

