package dto

type UserModelPriceRule struct {
	Group  string   `json:"group"`
	Models []string `json:"models"`
	Price  float64  `json:"price"`
}

type UserChannelModelRule struct {
	ChannelId int      `json:"channel_id"`      // 禁用的渠道ID
	Models    []string `json:"models"`          // 禁用的模型列表（如 ["gemini-3.8-flash"]，支持 "*" 通配符）
	Group     string   `json:"group,omitempty"` // 适用分组（可选，空表示全分组生效）
	Remark    string   `json:"remark,omitempty"`// 备注原因
}

type UserPerCallThresholdRule struct {
	Models         []string `json:"models"`           // 适用模型列表（支持 "*" 通配符）
	MinInputTokens int      `json:"min_input_tokens"` // 触发按次渠道的最小预估输入 Token 阈值
}

type UserSetting struct {
	NotifyType                       string               `json:"notify_type,omitempty"`                          // QuotaWarningType 额度预警类型
	QuotaWarningThreshold            float64              `json:"quota_warning_threshold,omitempty"`              // QuotaWarningThreshold 额度预警阈值
	WebhookUrl                       string               `json:"webhook_url,omitempty"`                          // WebhookUrl webhook地址
	WebhookSecret                    string               `json:"webhook_secret,omitempty"`                       // WebhookSecret webhook密钥
	NotificationEmail                string               `json:"notification_email,omitempty"`                   // NotificationEmail 通知邮箱地址
	BarkUrl                          string               `json:"bark_url,omitempty"`                             // BarkUrl Bark推送URL
	GotifyUrl                        string               `json:"gotify_url,omitempty"`                           // GotifyUrl Gotify服务器地址
	GotifyToken                      string               `json:"gotify_token,omitempty"`                         // GotifyToken Gotify应用令牌
	GotifyPriority                   int                  `json:"gotify_priority"`                                // GotifyPriority Gotify消息优先级
	UpstreamModelUpdateNotifyEnabled bool                 `json:"upstream_model_update_notify_enabled,omitempty"` // 是否接收上游模型更新定时检测通知（仅管理员）
	AcceptUnsetRatioModel            bool                 `json:"accept_unset_model_ratio_model,omitempty"`       // AcceptUnsetRatioModel 是否接受未设置价格的模型
	RecordIpLog                      bool                 `json:"record_ip_log,omitempty"`                        // 是否记录请求和错误日志IP
	SidebarModules                   string               `json:"sidebar_modules,omitempty"`                      // SidebarModules 左侧边栏模块配置
	BillingPreference                string               `json:"billing_preference,omitempty"`                   // BillingPreference 扣费策略（订阅/钱包）
	Language                         string               `json:"language,omitempty"`                             // Language 用户语言偏好 (zh, en)
	UserGroupRatios                  map[string]float64   `json:"user_group_ratios,omitempty"`                    // 用户专属分组倍率
	UserModelPrices                  map[string]float64   `json:"user_model_prices,omitempty"`                    // 用户专属按次模型价格
	UserModelPriceRules              []UserModelPriceRule `json:"user_model_price_rules,omitempty"`               // 用户按分组设置的专属按次模型价格
	DisabledGroups                   []string             `json:"disabled_groups,omitempty"`                      // 用户被置灰/禁用的分组列表
	UserGroupChannels                map[string][]int           `json:"user_group_channels,omitempty"`                  // 用户按分组限定的渠道ID列表
	UserChannelModelRules            []UserChannelModelRule     `json:"user_channel_model_rules,omitempty"`             // 用户在指定渠道上禁用的模型列表规则
	UserPerCallThresholds            []UserPerCallThresholdRule `json:"user_per_call_thresholds,omitempty"`             // 用户按模型设置的按次渠道最小输入Token阈值
	UserRpmLimit                     int                        `json:"user_rpm_limit,omitempty"`                       // 单用户每分钟最大请求数（RPM），0 表示不限制
}

var (
	NotifyTypeEmail   = "email"   // Email 邮件
	NotifyTypeWebhook = "webhook" // Webhook
	NotifyTypeBark    = "bark"    // Bark 推送
	NotifyTypeGotify  = "gotify"  // Gotify 推送
)
