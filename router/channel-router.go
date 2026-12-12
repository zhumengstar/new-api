package router

import (
	"net/http"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

type permissionRoute struct {
	method     string
	path       string
	permission authz.Permission
	handler    gin.HandlerFunc
}

func registerChannelRoutes(apiRouter *gin.RouterGroup) {
	// Public userscript endpoint for Tampermonkey / Violentmonkey 1-click install (contains no credentials)
	apiRouter.GET("/channel/sources/autologin.user.js", controller.ServeUpstreamAutoLoginUserscript)

	channelRoute := apiRouter.Group("/channel")
	channelRoute.Use(middleware.AdminAuth())

	channelRoute.POST("/:id/key",
		middleware.RootAuth(),
		middleware.CriticalRateLimit(),
		middleware.DisableCache(),
		middleware.SecureVerificationRequired(),
		controller.GetChannelKey,
	)

	for _, route := range channelPermissionRoutes {
		channelRoute.Handle(route.method, route.path,
			middleware.RequirePermission(route.permission),
			route.handler,
		)
	}
}

var channelPermissionRoutes = []permissionRoute{
	{method: http.MethodGet, path: "/", permission: authz.ChannelRead, handler: controller.GetAllChannels},
	{method: http.MethodGet, path: "/sources", permission: authz.ChannelRead, handler: controller.GetChannelSources},
	{method: http.MethodPut, path: "/sources", permission: authz.ChannelWrite, handler: controller.UpdateChannelSource},
	{method: http.MethodDelete, path: "/sources", permission: authz.ChannelWrite, handler: controller.DeleteChannelSources},
	{method: http.MethodPost, path: "/sources/probe", permission: authz.ChannelRead, handler: controller.ProbeUpstreamSource},
	{method: http.MethodPost, path: "/sources/probe_all", permission: authz.ChannelRead, handler: controller.ProbeAllUpstreamSources},
	{method: http.MethodPost, path: "/sources/sync_groups", permission: authz.ChannelRead, handler: controller.SyncUpstreamSourceGroupsAndKeys},
	{method: http.MethodPost, path: "/sources/quick_handshake", permission: authz.ChannelWrite, handler: controller.QuickHandshakeUpstreamSource},
	{method: http.MethodPost, path: "/sources/sync_all_groups", permission: authz.ChannelRead, handler: controller.SyncAllUpstreamSourceGroupsHandler},
	{method: http.MethodPost, path: "/sources/sync_all_models", permission: authz.ChannelRead, handler: controller.SyncAllUpstreamModelsHandler},
	{method: http.MethodPost, path: "/sources/ack_ratio_alerts", permission: authz.ChannelRead, handler: controller.AckUpstreamRatioChangeAlerts},
	{method: http.MethodGet, path: "/today_income", permission: authz.ChannelRead, handler: controller.GetChannelTodayIncome},
	{method: http.MethodGet, path: "/search", permission: authz.ChannelRead, handler: controller.SearchChannels},
	{method: http.MethodGet, path: "/models", permission: authz.ChannelRead, handler: controller.ChannelListModels},
	{method: http.MethodGet, path: "/default_base_urls", permission: authz.ChannelRead, handler: controller.GetChannelDefaultBaseURLs},
	{method: http.MethodGet, path: "/models_enabled", permission: authz.ChannelRead, handler: controller.EnabledListModels},
	{method: http.MethodGet, path: "/models_all", permission: authz.ChannelRead, handler: controller.AllChannelListModels},
	{method: http.MethodGet, path: "/ops", permission: authz.ChannelRead, handler: controller.GetChannelOps},
	{method: http.MethodGet, path: "/api_addresses", permission: authz.ChannelRead, handler: controller.GetChannelApiAddresses},
	{method: http.MethodGet, path: "/groups", permission: authz.ChannelRead, handler: controller.GetChannelGroups},
	{method: http.MethodGet, path: "/group-priorities", permission: authz.ChannelRead, handler: controller.GetChannelGroupPriorities},
	{method: http.MethodGet, path: "/control_policies", permission: authz.ChannelRead, handler: controller.GetChannelControlPolicies},
	{method: http.MethodGet, path: "/control_metrics", permission: authz.ChannelRead, handler: controller.GetChannelControlMetrics},
	{method: http.MethodPut, path: "/group/adaptive", permission: authz.ChannelWrite, handler: controller.UpdateChannelGroupAdaptiveEnabled},
	{method: http.MethodPut, path: "/group_ratio", permission: authz.ChannelWrite, handler: controller.UpdateChannelGroupRatio},
	{method: http.MethodPut, path: "/:id/adaptive", permission: authz.ChannelWrite, handler: controller.UpdateChannelAdaptiveEnabled},
	{method: http.MethodPut, path: "/:id/model_cost_rules", permission: authz.ChannelWrite, handler: controller.UpdateChannelModelCostRules},
	{method: http.MethodPut, path: "/group/priority-order", permission: authz.ChannelWrite, handler: controller.ApplyChannelGroupPriorityOrder},
	{method: http.MethodPost, path: "/group/sort-priority-by-ratio", permission: authz.ChannelWrite, handler: controller.SortChannelPriorityByRatio},
	{method: http.MethodPut, path: "/control_policies", permission: authz.ChannelSensitiveWrite, handler: controller.UpsertChannelControlPolicy},
	{method: http.MethodDelete, path: "/control_policies/:group", permission: authz.ChannelSensitiveWrite, handler: controller.DeleteChannelControlPolicy},
	{method: http.MethodPost, path: "/detect_type", permission: authz.ChannelOperate, handler: controller.DetectChannelType},
	{method: http.MethodPost, path: "/detect_type_all", permission: authz.ChannelOperate, handler: controller.DetectAllChannelTypes},
	{method: http.MethodGet, path: "/:id", permission: authz.ChannelRead, handler: controller.GetChannel},
	{method: http.MethodGet, path: "/test", permission: authz.ChannelOperate, handler: controller.TestAllChannels},
	{method: http.MethodGet, path: "/test/:id", permission: authz.ChannelOperate, handler: controller.TestChannel},
	{method: http.MethodGet, path: "/update_balance", permission: authz.ChannelOperate, handler: controller.UpdateAllChannelsBalance},
	{method: http.MethodGet, path: "/update_balance/:id", permission: authz.ChannelOperate, handler: controller.UpdateChannelBalance},
	{method: http.MethodGet, path: "/:id/balance_settings", permission: authz.ChannelSensitiveWrite, handler: controller.GetChannelBalanceSettings},
	{method: http.MethodPut, path: "/:id/balance", permission: authz.ChannelWrite, handler: controller.SetChannelBalance},
	{method: http.MethodPut, path: "/:id/balance_settings", permission: authz.ChannelSensitiveWrite, handler: controller.UpdateChannelBalanceSettings},
	{method: http.MethodPost, path: "/", permission: authz.ChannelSensitiveWrite, handler: controller.AddChannel},
	{method: http.MethodPut, path: "/", permission: authz.ChannelWrite, handler: controller.UpdateChannel},
	{method: http.MethodPut, path: "/:id/exclusive", permission: authz.ChannelWrite, handler: controller.UpdateChannelExclusive},
	{method: http.MethodPost, path: "/status/batch", permission: authz.ChannelOperate, handler: controller.BatchUpdateChannelStatus},
	{method: http.MethodPost, path: "/:id/status", permission: authz.ChannelOperate, handler: controller.UpdateChannelStatus},
	{method: http.MethodDelete, path: "/disabled", permission: authz.ChannelSensitiveWrite, handler: controller.DeleteDisabledChannel},
	{method: http.MethodPost, path: "/tag/disabled", permission: authz.ChannelOperate, handler: controller.DisableTagChannels},
	{method: http.MethodPost, path: "/tag/enabled", permission: authz.ChannelOperate, handler: controller.EnableTagChannels},
	{method: http.MethodPut, path: "/tag", permission: authz.ChannelWrite, handler: controller.EditTagChannels},
	{method: http.MethodDelete, path: "/:id", permission: authz.ChannelSensitiveWrite, handler: controller.DeleteChannel},
	{method: http.MethodPost, path: "/batch", permission: authz.ChannelSensitiveWrite, handler: controller.DeleteChannelBatch},
	{method: http.MethodPost, path: "/fix", permission: authz.ChannelOperate, handler: controller.FixChannelsAbilities},
	{method: http.MethodGet, path: "/fetch_models/:id", permission: authz.ChannelOperate, handler: controller.FetchUpstreamModels},
	{method: http.MethodPost, path: "/fetch_models", permission: authz.ChannelSensitiveWrite, handler: controller.FetchModels},
	{method: http.MethodPost, path: "/:id/codex/refresh", permission: authz.ChannelSensitiveWrite, handler: controller.RefreshCodexChannelCredential},
	{method: http.MethodGet, path: "/:id/codex/usage", permission: authz.ChannelRead, handler: controller.GetCodexChannelUsage},
	{method: http.MethodGet, path: "/:id/codex/usage/reset-credits", permission: authz.ChannelRead, handler: controller.GetCodexChannelRateLimitResetCredits},
	{method: http.MethodPost, path: "/:id/codex/usage/reset", permission: authz.ChannelOperate, handler: controller.ResetCodexChannelUsage},
	{method: http.MethodPost, path: "/ollama/pull", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaPullModel},
	{method: http.MethodPost, path: "/ollama/pull/stream", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaPullModelStream},
	{method: http.MethodDelete, path: "/ollama/delete", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaDeleteModel},
	{method: http.MethodGet, path: "/ollama/version/:id", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaVersion},
	{method: http.MethodPost, path: "/batch/tag", permission: authz.ChannelWrite, handler: controller.BatchSetChannelTag},
	{method: http.MethodGet, path: "/tag/models", permission: authz.ChannelRead, handler: controller.GetTagModels},
	{method: http.MethodPost, path: "/copy/:id", permission: authz.ChannelSensitiveWrite, handler: controller.CopyChannel},
	{method: http.MethodPost, path: "/multi_key/manage", permission: authz.ChannelOperate, handler: controller.ManageMultiKeys},
	{method: http.MethodPost, path: "/upstream_updates/apply", permission: authz.ChannelWrite, handler: controller.ApplyChannelUpstreamModelUpdates},
	{method: http.MethodPost, path: "/upstream_updates/apply_all", permission: authz.ChannelWrite, handler: controller.ApplyAllChannelUpstreamModelUpdates},
	{method: http.MethodPost, path: "/upstream_updates/detect", permission: authz.ChannelOperate, handler: controller.DetectChannelUpstreamModelUpdates},
	{method: http.MethodPost, path: "/upstream_updates/detect_all", permission: authz.ChannelOperate, handler: controller.DetectAllChannelUpstreamModelUpdates},
}
