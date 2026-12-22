package router

import (
	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common/env"
	"github.com/labring/aiproxy/core/controller"
	mcp "github.com/labring/aiproxy/core/controller/mcp"
	"github.com/labring/aiproxy/core/middleware"
)

func SetAPIRouter(router *gin.Engine) {
	api := router.Group("/api")
	if env.Bool("GZIP_ENABLED", false) {
		api.Use(gzip.Gzip(gzip.DefaultCompression))
	}

	healthRouter := api.Group("")
	healthRouter.GET("/status", controller.GetStatus)

	apiRouter := api.Group("")
	// The audit runs first: a request the authentication rejects is audited too.
	apiRouter.Use(middleware.AuditAdminAPI(), middleware.AdminAuth)
	{
		modelsRoute := apiRouter.Group("/models")
		{
			modelsRoute.GET("/builtin", controller.BuiltinModels)
			modelsRoute.GET("/builtin/channel", controller.ChannelBuiltinModels)
			modelsRoute.GET("/builtin/channel/:type", controller.ChannelBuiltinModelsByType)
			modelsRoute.GET("/enabled", controller.EnabledModels)
			modelsRoute.GET("/enabled/:set", controller.EnabledModelsSet)
			modelsRoute.GET("/sets", controller.EnabledModelSets)
			modelsRoute.GET("/default", controller.ChannelDefaultModelsAndMapping)
			modelsRoute.GET("/default/:type", controller.ChannelDefaultModelsAndMappingByType)
		}

		dashboardRoute := apiRouter.Group("/dashboard")
		{
			dashboardRoute.GET("/", controller.GetDashboard)
			dashboardRoute.GET("/group_channel", controller.GetGlobalGroupChannelDashboard)
			dashboardRoute.GET("/:group", controller.GetGroupDashboard)
			dashboardRoute.GET("/:group/models", controller.GetGroupDashboardModels)
		}

		dashboardV2Route := apiRouter.Group("/dashboardv2")
		{
			dashboardV2Route.GET("/", controller.GetTimeSeriesModelData)
			dashboardV2Route.GET(
				"/group_channel",
				controller.GetGlobalGroupChannelTimeSeriesModelData,
			)
			dashboardV2Route.GET("/:group", controller.GetGroupTimeSeriesModelData)
		}

		dashboardV3Route := apiRouter.Group("/dashboardv3")
		{
			dashboardV3Route.GET("/", controller.GetTimeSeriesModelDataV3)
			dashboardV3Route.GET(
				"/group_channel",
				controller.GetGlobalGroupChannelTimeSeriesModelDataV3,
			)
			dashboardV3Route.GET("/:group", controller.GetGroupTimeSeriesModelDataV3)
		}

		groupsRoute := apiRouter.Group("/groups")
		{
			groupsRoute.GET("/", controller.GetGroups)
			groupsRoute.GET("/ranking", controller.GetConsumptionRanking)
			groupsRoute.GET("/consumption_ranking", controller.GetConsumptionRanking)
			groupsRoute.GET("/search", controller.SearchGroups)
			groupsRoute.POST("/batch_delete", controller.DeleteGroups)
			groupsRoute.POST("/batch_status", controller.UpdateGroupsStatus)
			groupsRoute.GET("/ip_groups", controller.GetIPGroupList)
		}

		groupRoute := apiRouter.Group("/group")
		{
			groupRoute.POST("/:group", controller.CreateGroup)
			groupRoute.PUT("/:group", controller.UpdateGroup)
			groupRoute.GET("/:group", controller.GetGroup)
			groupRoute.DELETE("/:group", controller.DeleteGroup)
			groupRoute.POST("/:group/status", controller.UpdateGroupStatus)
			groupRoute.POST("/:group/rpm_ratio", controller.UpdateGroupRPMRatio)
			groupRoute.POST("/:group/tpm_ratio", controller.UpdateGroupTPMRatio)
			groupRoute.GET("/:group/channel-dashboard", controller.GetGroupChannelDashboard)
			groupRoute.GET(
				"/:group/channel-dashboardv2",
				controller.GetGroupChannelTimeSeriesModelData,
			)
			groupRoute.GET(
				"/:group/channel-dashboardv3",
				controller.GetGroupChannelTimeSeriesModelDataV3,
			)
			groupRoute.GET(
				"/:group/channel-dashboard/models",
				controller.GetGroupChannelDashboardModels,
			)
			groupRoute.GET(
				"/:group/channel-models/enabled",
				controller.GetGroupChannelEnabledModels,
			)
			groupRoute.GET(
				"/:group/channel-models/enabled/:set",
				controller.GetGroupChannelEnabledModelsSet,
			)
			groupChannelsRoute := groupRoute.Group("/:group/channels")
			{
				groupChannelsRoute.GET("/", controller.GetGroupChannels)
				groupChannelsRoute.GET("/search", controller.SearchGroupChannels)
				groupChannelsRoute.GET("/type_metas", controller.ChannelTypeMetas)
				groupChannelsRoute.POST("/", controller.AddGroupChannels)
				groupChannelsRoute.POST("/batch_delete", controller.DeleteGroupChannels)
				groupChannelsRoute.POST("/batch_info", controller.GetGroupChannelBatchInfo)

				importRoute := groupChannelsRoute.Group("/import")
				{
					importRoute.POST("/oneapi", controller.ImportGroupChannelFromOneAPI)
				}
			}

			groupChannelRoute := groupRoute.Group("/:group/channel")
			{
				groupChannelRoute.GET("/:id", controller.GetGroupChannel)
				groupChannelRoute.GET("/:id/models", controller.GetGroupChannelModels)
				groupChannelRoute.POST("/", controller.AddGroupChannel)
				groupChannelRoute.PUT("/:id", controller.UpdateGroupChannel)
				groupChannelRoute.DELETE("/:id", controller.DeleteGroupChannel)
				groupChannelRoute.POST("/:id/status", controller.UpdateGroupChannelStatus)
				groupChannelRoute.POST("/test-preview", controller.TestGroupChannelPreview)
				groupChannelRoute.POST("/test-preview-all", controller.TestGroupChannelPreviewAll)
				groupChannelRoute.GET("/:id/tests", controller.GetGroupChannelTests)
				groupChannelRoute.GET("/:id/test", controller.TestGroupChannelModels)
				groupChannelRoute.GET("/:id/test/*model", controller.TestGroupChannel)
			}

			groupModelConfigsRoute := groupRoute.Group("/:group/model_configs")
			{
				groupModelConfigsRoute.GET("/", controller.GetGroupModelConfigs)
				groupModelConfigsRoute.POST("/", controller.SaveGroupModelConfigs)
				groupModelConfigsRoute.PUT("/", controller.UpdateGroupModelConfigs)
				groupModelConfigsRoute.DELETE("/", controller.DeleteGroupModelConfigs)
			}

			groupModelConfigRoute := groupRoute.Group("/:group/model_config")
			{
				groupModelConfigRoute.POST("/*model", controller.SaveGroupModelConfig)
				groupModelConfigRoute.PUT("/*model", controller.UpdateGroupModelConfig)
				groupModelConfigRoute.DELETE("/*model", controller.DeleteGroupModelConfig)
				groupModelConfigRoute.GET("/*model", controller.GetGroupModelConfig)
			}

			groupScopeModelConfigsRoute := groupRoute.Group("/:group/scope_model_configs")
			{
				groupScopeModelConfigsRoute.GET("/", controller.GetGroupScopeModelConfigs)
				groupScopeModelConfigsRoute.GET("/search", controller.SearchGroupScopeModelConfigs)
				groupScopeModelConfigsRoute.GET("/all", controller.GetAllGroupScopeModelConfigs)
				groupScopeModelConfigsRoute.POST(
					"/contains",
					controller.GetGroupScopeModelConfigsByModelsContains,
				)
				groupScopeModelConfigsRoute.POST("/", controller.SaveGroupScopeModelConfigs)
				groupScopeModelConfigsRoute.POST(
					"/batch_delete",
					controller.DeleteGroupScopeModelConfigs,
				)
			}

			groupScopeModelConfigRoute := groupRoute.Group("/:group/scope_model_config")
			{
				groupScopeModelConfigRoute.GET("/*model", controller.GetGroupScopeModelConfig)
				groupScopeModelConfigRoute.POST("/*model", controller.SaveGroupScopeModelConfig)
				groupScopeModelConfigRoute.DELETE("/*model", controller.DeleteGroupScopeModelConfig)
			}

			groupMcpRoute := groupRoute.Group("/:group/mcp")
			{
				groupMcpRoute.GET("/", mcp.GetGroupPublicMCPs)
				groupMcpRoute.GET("/:id", mcp.GetGroupPublicMCPByID)
			}
		}

		optionRoute := apiRouter.Group("/option")
		{
			optionRoute.GET("/", controller.GetOptions)
			optionRoute.GET("/:key", controller.GetOption)
			optionRoute.PUT("/", controller.UpdateOption)
			optionRoute.POST("/", controller.UpdateOption)
			optionRoute.PUT("/:key", controller.UpdateOptionByKey)
			optionRoute.POST("/batch", controller.UpdateOptions)
		}

		channelsRoute := apiRouter.Group("/channels")
		{
			channelsRoute.GET("/", controller.GetChannels)
			channelsRoute.GET("/all", controller.GetAllChannels)
			channelsRoute.GET("/type_metas", controller.ChannelTypeMetas)
			channelsRoute.POST("/", controller.AddChannels)
			channelsRoute.GET("/search", controller.SearchChannels)
			channelsRoute.GET("/update_balance", controller.UpdateAllChannelsBalance)
			channelsRoute.POST("/batch_delete", controller.DeleteChannels)
			channelsRoute.POST("/batch_info", controller.GetChannelBatchInfo)
			channelsRoute.GET("/test", controller.TestAllChannels)

			importRoute := channelsRoute.Group("/import")
			{
				importRoute.POST("/oneapi", controller.ImportChannelFromOneAPI)
			}
		}

		groupChannelsRoute := apiRouter.Group("/group_channels")
		{
			groupChannelsRoute.GET("/", controller.GetGlobalGroupChannels)
			groupChannelsRoute.GET("/search", controller.SearchGlobalGroupChannels)
			groupChannelsRoute.GET("/type_metas", controller.ChannelTypeMetas)
			groupChannelsRoute.POST("/", controller.AddGlobalGroupChannels)
			groupChannelsRoute.POST("/batch_delete", controller.DeleteGlobalGroupChannels)
			groupChannelsRoute.POST("/batch_info", controller.GetGlobalGroupChannelBatchInfo)

			importRoute := groupChannelsRoute.Group("/import")
			{
				importRoute.POST("/oneapi", controller.ImportGlobalGroupChannelFromOneAPI)
			}
		}

		groupChannelRoute := apiRouter.Group("/group_channel")
		{
			groupChannelRoute.POST("/", controller.AddGlobalGroupChannel)
			groupChannelRoute.POST("/test-preview", controller.TestGlobalGroupChannelPreview)
			groupChannelRoute.POST("/test-preview-all", controller.TestGlobalGroupChannelPreviewAll)
			groupChannelRoute.GET("/:id", controller.GetGlobalGroupChannel)
			groupChannelRoute.PUT("/:id", controller.UpdateGlobalGroupChannel)
			groupChannelRoute.DELETE("/:id", controller.DeleteGlobalGroupChannel)
			groupChannelRoute.POST("/:id/status", controller.UpdateGlobalGroupChannelStatus)
			groupChannelRoute.GET("/:id/tests", controller.GetGlobalGroupChannelTests)
			groupChannelRoute.GET("/:id/test", controller.TestGlobalGroupChannelModels)
			groupChannelRoute.GET("/:id/test/*model", controller.TestGlobalGroupChannel)
		}

		channelRoute := apiRouter.Group("/channel")
		{
			channelRoute.GET("/:id", controller.GetChannel)
			channelRoute.GET("/:id/models", controller.GetChannelModels)
			channelRoute.POST("/", controller.AddChannel)
			channelRoute.PUT("/:id", controller.UpdateChannel)
			channelRoute.POST("/:id/status", controller.UpdateChannelStatus)
			channelRoute.DELETE("/:id", controller.DeleteChannel)
			channelRoute.GET("/:id/test", controller.TestChannelModels)
			channelRoute.GET("/:id/test/*model", controller.TestChannel)
			channelRoute.POST(
				"/test-preview",
				controller.TestChannelPreview,
			) // 测试未保存的渠道配置（单个模型）
			channelRoute.POST(
				"/test-preview-all",
				controller.TestChannelPreviewAll,
			) // 测试未保存的渠道配置（所有模型）
			channelRoute.GET("/:id/update_balance", controller.UpdateChannelBalance)
		}

		tokensRoute := apiRouter.Group("/tokens")
		{
			tokensRoute.GET("/", controller.GetTokens)
			tokensRoute.GET("/:id", controller.GetToken)
			tokensRoute.PUT("/:id", controller.UpdateToken)
			tokensRoute.POST("/:id/status", controller.UpdateTokenStatus)
			tokensRoute.POST("/:id/name", controller.UpdateTokenName)
			tokensRoute.POST("/:id/rotate", controller.RotateToken)
			tokensRoute.DELETE("/:id", controller.DeleteToken)
			tokensRoute.GET("/search", controller.SearchTokens)
			tokensRoute.POST("/batch_delete", controller.DeleteTokens)
		}

		tokenRoute := apiRouter.Group("/token")
		{
			tokenRoute.GET("/:group/search", controller.SearchGroupTokens)
			tokenRoute.POST("/:group/batch_delete", controller.DeleteGroupTokens)
			tokenRoute.GET("/:group", controller.GetGroupTokens)
			tokenRoute.GET("/:group/:id", controller.GetGroupToken)
			tokenRoute.POST("/:group", controller.AddGroupToken)
			tokenRoute.PUT("/:group/:id", controller.UpdateGroupToken)
			tokenRoute.POST("/:group/:id/status", controller.UpdateGroupTokenStatus)
			tokenRoute.POST("/:group/:id/name", controller.UpdateGroupTokenName)
			tokenRoute.POST("/:group/:id/rotate", controller.RotateGroupToken)
			tokenRoute.DELETE("/:group/:id", controller.DeleteGroupToken)
		}

		logsRoute := apiRouter.Group("/logs")
		{
			logsRoute.GET("/export", controller.ExportLogs)
			logsRoute.GET("/group_channel/export", controller.ExportGlobalGroupChannelLogs)
			logsRoute.GET("/group_channel/search", controller.SearchGlobalGroupChannelLogs)
			logsRoute.GET(
				"/group_channel/detail/:log_id",
				controller.GetGlobalGroupChannelLogDetail,
			)
			logsRoute.GET("/group_channel", controller.GetGlobalGroupChannelLogs)
			logsRoute.DELETE("/group_channel", controller.DeleteGlobalGroupChannelHistoryLogs)
			logsRoute.GET("/", controller.GetLogs)
			logsRoute.DELETE("/", controller.DeleteHistoryLogs)
			logsRoute.GET("/search", controller.SearchLogs)
			logsRoute.GET("/consume_error", controller.SearchConsumeError)
			logsRoute.GET("/detail/:log_id", controller.GetLogDetail)
		}

		logRoute := apiRouter.Group("/log")
		{
			logRoute.GET("/:group/export", controller.ExportGroupLogs)
			logRoute.GET("/:group/group_channel/export", controller.ExportGroupChannelLogs)
			logRoute.GET("/:group/group_channel/search", controller.SearchGroupChannelLogs)
			logRoute.GET(
				"/:group/group_channel/detail/:log_id",
				controller.GetGroupChannelLogDetailForGroup,
			)
			logRoute.GET("/:group/group_channel", controller.GetGroupChannelLogs)
			logRoute.DELETE("/:group/group_channel", controller.DeleteGroupChannelHistoryLogs)
			logRoute.GET("/:group", controller.GetGroupLogs)
			logRoute.GET("/:group/search", controller.SearchGroupLogs)
			logRoute.GET("/:group/detail/:log_id", controller.GetGroupLogDetail)
		}

		auditLogsRoute := apiRouter.Group("/audit_logs")
		{
			auditLogsRoute.GET("/", controller.GetAuditLogs)
		}

		modelConfigsRoute := apiRouter.Group("/model_configs")
		{
			modelConfigsRoute.GET("/", controller.GetModelConfigs)
			modelConfigsRoute.GET("/search", controller.SearchModelConfigs)
			modelConfigsRoute.GET("/all", controller.GetAllModelConfigs)
			modelConfigsRoute.POST("/contains", controller.GetModelConfigsByModelsContains)
			modelConfigsRoute.POST("/", controller.SaveModelConfigs)
			modelConfigsRoute.POST("/batch_delete", controller.DeleteModelConfigs)
		}

		modelConfigRoute := apiRouter.Group("/model_config")
		{
			modelConfigRoute.GET("/*model", controller.GetModelConfig)
			modelConfigRoute.POST("/*model", controller.SaveModelConfig)
			modelConfigRoute.DELETE("/*model", controller.DeleteModelConfig)
		}

		monitorRoute := apiRouter.Group("/monitor")
		{
			monitorRoute.GET("/", controller.GetAllChannelModelErrorRates)
			monitorRoute.GET("/runtime_metrics", controller.GetRuntimeMetrics)
			monitorRoute.GET("/group_summary_metrics", controller.GetGroupSummaryMetrics)
			monitorRoute.GET("/group_token_metrics/:group", controller.GetGroupTokenMetrics)
			monitorRoute.GET("/group_model_metrics/:group", controller.GetGroupModelMetrics)
			monitorRoute.GET(
				"/group_tokenname_model_metrics/:group",
				controller.GetGroupTokennameModelMetrics,
			)
			monitorRoute.POST("/batch_group_token_metrics", controller.BatchGetGroupTokenMetrics)
			monitorRoute.GET("/models", controller.GetModelsErrorRate)
			monitorRoute.GET("/banned_channels", controller.GetAllBannedModelChannels)
			monitorRoute.GET("/:id", controller.GetChannelModelErrorRates)
			monitorRoute.DELETE("/", controller.ClearAllModelErrors)
			monitorRoute.DELETE("/:id", controller.ClearChannelAllModelErrors)
			monitorRoute.DELETE("/:id/*model", controller.ClearChannelModelErrors)
		}

		publicsMcpRoute := apiRouter.Group("/mcp/publics")
		{
			publicsMcpRoute.GET("/", mcp.GetPublicMCPs)
			publicsMcpRoute.GET("/all", mcp.GetAllPublicMCPs)
			publicsMcpRoute.POST("/", mcp.SavePublicMCPs)
		}

		publicMcpRoute := apiRouter.Group("/mcp/public")
		{
			publicMcpRoute.GET("/:id", mcp.GetPublicMCPByID)
			publicMcpRoute.POST("/", mcp.CreatePublicMCP)
			publicMcpRoute.POST("/:id", mcp.UpdatePublicMCP)
			publicMcpRoute.PUT("/:id", mcp.SavePublicMCP)
			publicMcpRoute.DELETE("/:id", mcp.DeletePublicMCP)
			publicMcpRoute.POST("/:id/status", mcp.UpdatePublicMCPStatus)
			publicMcpRoute.GET("/:id/group/:group/params", mcp.GetGroupPublicMCPReusingParam)
			publicMcpRoute.POST(
				"/:id/group/:group/params",
				mcp.SaveGroupPublicMCPReusingParam,
			)
		}

		groupMcpRoute := apiRouter.Group("/mcp/group")
		{
			groupMcpRoute.GET("/:group", mcp.GetGroupMCPs)
			groupMcpRoute.GET("/all", mcp.GetAllGroupMCPs)
			groupMcpRoute.GET("/:group/:id", mcp.GetGroupMCPByID)
			groupMcpRoute.POST("/:group", mcp.CreateGroupMCP)
			groupMcpRoute.PUT("/:group/:id", mcp.UpdateGroupMCP)
			groupMcpRoute.DELETE("/:group/:id", mcp.DeleteGroupMCP)
			groupMcpRoute.POST("/:group/:id/status", mcp.UpdateGroupMCPStatus)
		}

		embedMcpRoute := apiRouter.Group("/embedmcp")
		{
			embedMcpRoute.GET("/", mcp.GetEmbedMCPs)
			embedMcpRoute.POST("/", mcp.SaveEmbedMCP)
		}

		testEmbedMcpRoute := apiRouter.Group("/test-embedmcp")
		{
			testEmbedMcpRoute.GET("/:id/sse", mcp.TestEmbedMCPSseServer)
			testEmbedMcpRoute.GET("/:id", mcp.TestEmbedMCPStreamable)
			testEmbedMcpRoute.POST("/:id", mcp.TestEmbedMCPStreamable)
			testEmbedMcpRoute.DELETE("/:id", mcp.TestEmbedMCPStreamable)
		}

		testPublicMcpRoute := apiRouter.Group("/test-publicmcp")
		{
			testPublicMcpRoute.GET("/:group/:id/sse", mcp.TestPublicMCPSSEServer)
		}
	}
}
