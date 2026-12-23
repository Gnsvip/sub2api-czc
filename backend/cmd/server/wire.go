//go:build wireinject
// +build wireinject

package main

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/mihomo"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/workerruntime"

	"github.com/google/wire"
	"github.com/redis/go-redis/v9"
)

type AppLifecycle struct {
	// StopBackground stops periodic schedulers and queue consumers immediately when
	// a retiring worker begins draining, while keeping request-serving dependencies
	// (DB, Redis, usage/billing worker pools, audit sinks) alive until all streams end.
	StopBackground func()
	Cleanup        func()
}

type Application struct {
	Server        *http.Server
	PluginManager *service.PluginManager
	Lifecycle     *AppLifecycle
	Cleanup       func()
}

func initializeApplication(buildInfo handler.BuildInfo) (*Application, error) {
	wire.Build(
		// Infrastructure layer ProviderSets
		config.ProviderSet,

		// Business layer ProviderSets
		repository.ProviderSet,
		service.ProviderSet,
		payment.ProviderSet,
		middleware.ProviderSet,
		handler.ProviderSet,

		// Server layer ProviderSet
		server.ProviderSet,

		// Privacy client factory for OpenAI training opt-out
		providePrivacyClientFactory,

		// BuildInfo provider
		provideServiceBuildInfo,
		providePluginHostInfo,

		// Runtime and cleanup composition
		provideWorkerRuntime,
		provideCleanupFromLifecycle,
		provideAppLifecycle,

		// Application struct
		wire.Struct(new(Application), "Server", "PluginManager", "Lifecycle", "Cleanup"),
	)
	return nil, nil
}

func providePrivacyClientFactory() service.PrivacyClientFactory {
	return repository.CreatePrivacyReqClient
}

func provideServiceBuildInfo(buildInfo handler.BuildInfo) service.BuildInfo {
	return service.BuildInfo{
		Version:    buildInfo.Version,
		Commit:     buildInfo.Commit,
		BuildType:  buildInfo.BuildType,
		ReleaseURL: buildInfo.ReleaseURL,
	}
}

func providePluginHostInfo(buildInfo handler.BuildInfo) service.PluginHostInfo {
	return service.PluginHostInfo{
		Version:   buildInfo.Version,
		BuildType: buildInfo.BuildType,
	}
}

func provideAppLifecycle(
	entClient *ent.Client,
	rdb *redis.Client,
	opsMetricsCollector *service.OpsMetricsCollector,
	opsAggregation *service.OpsAggregationService,
	opsAlertEvaluator *service.OpsAlertEvaluatorService,
	opsCleanup *service.OpsCleanupService,
	opsScheduledReport *service.OpsScheduledReportService,
	opsService *service.OpsService,
	opsIngressReject *service.OpsIngressRejectAggregator,
	apiKeyService *service.APIKeyService,
	authCacheInvalidationWorker *service.AuthCacheInvalidationWorker,
	schedulerSnapshot *service.SchedulerSnapshotService,
	tokenRefresh *service.TokenRefreshService,
	cnProviderBalanceCheck *service.CNProviderBalanceCheckService,
	codexVersionSync *service.OpenAICodexVersionSyncService,
	claudeCodeVersionSync *service.ClaudeCodeVersionSyncService,
	proxyExpiry *service.ProxyExpiryService,
	openAIRequestTimezoneRefreshWorker *service.OpenAIRequestTimezoneRefreshWorker,
	usageCleanup *service.UsageCleanupService,
	pricing *service.PricingService,
	billingCache *service.BillingCacheService,
	usageRecordWorkerPool *service.UsageRecordWorkerPool,
	usageBillingLanes *service.UsageBillingLaneCombiner,
	balanceNotify *service.BalanceNotifyService,
	digestSessions *service.DigestSessionStore,
	subscriptionService *service.SubscriptionService,
	oauth *service.OAuthService,
	openaiOAuth *service.OpenAIOAuthService,
	geminiOAuth *service.GeminiOAuthService,
	antigravityOAuth *service.AntigravityOAuthService,
	geminiCachedContent *service.GeminiCachedContentService,
	grokOAuth *service.GrokOAuthService,
	openAIGateway *service.OpenAIGatewayService,
	backupSvc *service.BackupService,
	channelMonitorRunner *service.ChannelMonitorRunner,
	quotaFlusher *service.UserPlatformQuotaUsageFlusher,
	upstreamBillingProbe *service.UpstreamBillingProbeService,
	ollamaCloudUsage *service.OllamaCloudUsageService,
	opencodeGoUsage *service.OpenCodeGoUsageService,
	auditLog *service.AuditLogService,
	openAIAutoReset *service.OpenAIQuotaAutoResetService,
	contentModeration *service.ContentModerationService,
	pluginManager *service.PluginManager,
	usagePolicyService *service.UsagePolicyService,
	billingOutboxWorker *service.BillingOutboxWorker,
	runtime *workerruntime.Runtime,
) *AppLifecycle {
	openAIGateway.StartBPSWarmPool()
	openAIGateway.StartBPS403Recovery()
	stopBackground := sync.OnceFunc(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		runCleanup(ctx, nil, []cleanupStep{
			{"OpenAIQuotaAutoResetService", func() error {
				if openAIAutoReset != nil {
					openAIAutoReset.Stop()
				}
				return nil
			}},
			{"BillingOutboxWorker", func() error {
				if billingOutboxWorker != nil {
					billingOutboxWorker.Stop()
				}
				return nil
			}},
			{"OpsScheduledReportService", func() error {
				if opsScheduledReport != nil {
					opsScheduledReport.Stop()
				}
				return nil
			}},
			{"OpsCleanupService", func() error {
				if opsCleanup != nil {
					opsCleanup.Stop()
				}
				return nil
			}},
			{"OpsAlertEvaluatorService", func() error {
				if opsAlertEvaluator != nil {
					opsAlertEvaluator.Stop()
				}
				return nil
			}},
			{"OpsAggregationService", func() error {
				if opsAggregation != nil {
					opsAggregation.Stop()
				}
				return nil
			}},
			{"OpsMetricsCollector", func() error {
				if opsMetricsCollector != nil {
					opsMetricsCollector.Stop()
				}
				return nil
			}},
			{"UsageCleanupService", func() error {
				if usageCleanup != nil {
					usageCleanup.Stop()
				}
				return nil
			}},
			{"CNProviderBalanceCheckService", func() error {
				if cnProviderBalanceCheck != nil {
					cnProviderBalanceCheck.Stop()
				}
				return nil
			}},
			{"OpenAICodexVersionSyncService", func() error {
				codexVersionSync.Stop()
				return nil
			}},
			{"ClaudeCodeVersionSyncService", func() error {
				claudeCodeVersionSync.Stop()
				return nil
			}},
			{"ProxyExpiryService", func() error {
				proxyExpiry.Stop()
				return nil
			}},
			{"OpenAIRequestTimezoneRefreshWorker", func() error {
				if openAIRequestTimezoneRefreshWorker != nil {
					openAIRequestTimezoneRefreshWorker.Stop()
				}
				return nil
			}},
			{"BackupService", func() error {
				if backupSvc != nil {
					backupSvc.Stop()
				}
				return nil
			}},
			{"ChannelMonitorRunner", func() error {
				if channelMonitorRunner != nil {
					channelMonitorRunner.Stop()
				}
				return nil
			}},
			{"UpstreamBillingProbeService", func() error {
				if upstreamBillingProbe != nil {
					upstreamBillingProbe.Stop()
				}
				return nil
			}},
		}, nil)
	})
	cleanup := sync.OnceFunc(func() {
		stopBackground()
		openAIGateway.StopBPS403Recovery()
		openAIGateway.StopBPSWarmPool()
		_ = openAIGateway.CloseExcelBPSImages()
		mihomo.CloseAll()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		// 应用层清理步骤可并行执行，基础设施资源（Redis/Ent）最后按顺序关闭。
		// Runtime-owned workers are stopped first by runCleanup.
		parallelSteps := []cleanupStep{
			{"DigestSessionStore", func() error {
				if digestSessions != nil {
					digestSessions.Close()
				}
				return nil
			}},
			{"BalanceNotifyService", func() error {
				if balanceNotify != nil {
					balanceNotify.Stop()
				}
				return nil
			}},
			{"PluginManager", func() error {
				if pluginManager != nil {
					pluginManager.Stop()
				}
				return nil
			}},
			{"UsagePolicyService", func() error {
				if usagePolicyService != nil {
					usagePolicyService.Stop()
				}
				return nil
			}},
			{"OpsIngressRejectAggregator", func() error {
				if opsIngressReject != nil {
					opsIngressReject.Stop()
				}
				return nil
			}},
			{"AuthCacheInvalidationWorker", func() error {
				if authCacheInvalidationWorker != nil {
					authCacheInvalidationWorker.Stop()
				}
				return nil
			}},
			{"AuthCacheInvalidationSubscriber", func() error {
				if apiKeyService != nil {
					apiKeyService.StopAuthCacheInvalidationSubscriber()
				}
				return nil
			}},
			{"OpsRuntimeSettingsRefresh", func() error {
				if opsService != nil {
					opsService.StopRuntimeSettingsRefresh()
				}
				return nil
			}},
			{"ContentModerationRuntime", func() error {
				if contentModeration != nil {
					contentModeration.CloseContentModerationRuntime()
				}
				return nil
			}},

			{"AuditLogService", func() error {
				if auditLog != nil {
					auditLog.Stop()
				}
				return nil
			}},
			{"SchedulerSnapshotService", func() error {
				if schedulerSnapshot != nil {
					schedulerSnapshot.Stop()
				}
				return nil
			}},
			{"TokenRefreshService", func() error {
				// Runtime owns the refresh worker; keep Stop as a safety no-op.
				if tokenRefresh != nil {
					tokenRefresh.Stop()
				}
				return nil
			}},

			{"SubscriptionService", func() error {
				if subscriptionService != nil {
					subscriptionService.Stop()
				}
				return nil
			}},
			{"PricingService", func() error {
				pricing.Stop()
				return nil
			}},

			{"BillingCacheService", func() error {
				billingCache.Stop()
				return nil
			}},

			{"GeminiCachedContentService", func() error {
				if geminiCachedContent != nil {
					geminiCachedContent.Stop()
				}
				return nil
			}},
			{"UsageBillingLaneCombiner", func() error {
				usageBillingLanes.Stop()
				return nil
			}},
			{"GeminiOAuthService", func() error {
				geminiOAuth.Stop()
				return nil
			}},
			{"AntigravityOAuthService", func() error {
				antigravityOAuth.Stop()
				return nil
			}},
			{"OAuthService", func() error {
				oauth.Stop()
				return nil
			}},
			{"OpenAIOAuthService", func() error {
				openaiOAuth.Stop()
				return nil
			}},
			{"GrokOAuthService", func() error {
				if grokOAuth != nil {
					grokOAuth.Stop()
				}
				return nil
			}},
			{"OpenAIWSPool", func() error {
				if openAIGateway != nil {
					openAIGateway.CloseOpenAIWSPool()
				}
				return nil
			}},
			{"OpenAICodexTicketHarvester", func() error {
				if openAIGateway != nil {
					openAIGateway.StopOpenAICodexTicketHarvester()
				}
				return nil
			}},

			{"UserPlatformQuotaUsageFlusher", func() error {
				if quotaFlusher != nil {
					quotaFlusher.Stop()
				}
				return nil
			}},
			{"OllamaCloudUsageService", func() error {
				if ollamaCloudUsage != nil {
					ollamaCloudUsage.Stop()
				}
				return nil
			}},
			{"OpenCodeGoUsageService", func() error {
				if opencodeGoUsage != nil {
					opencodeGoUsage.Stop()
				}
				return nil
			}},
		}

		infraSteps := []cleanupStep{
			{"Redis", func() error {
				if rdb == nil {
					return nil
				}
				return rdb.Close()
			}},
			{"Ent", func() error {
				if entClient == nil {
					return nil
				}
				return entClient.Close()
			}},
		}

		runCleanup(ctx, runtime, parallelSteps, infraSteps)

		select {
		case <-ctx.Done():
			log.Printf("[Cleanup] Warning: cleanup timed out after 10 seconds")
		default:
			log.Printf("[Cleanup] All cleanup steps completed")
		}
	})
	return &AppLifecycle{StopBackground: stopBackground, Cleanup: cleanup}
}
func provideCleanupFromLifecycle(l *AppLifecycle) func() { return l.Cleanup }
func provideCleanup(
	entClient *ent.Client,
	rdb *redis.Client,
	opsMetricsCollector *service.OpsMetricsCollector,
	opsAggregation *service.OpsAggregationService,
	opsAlertEvaluator *service.OpsAlertEvaluatorService,
	opsCleanup *service.OpsCleanupService,
	opsScheduledReport *service.OpsScheduledReportService,
	opsService *service.OpsService,
	opsIngressReject *service.OpsIngressRejectAggregator,
	apiKeyService *service.APIKeyService,
	authCacheInvalidationWorker *service.AuthCacheInvalidationWorker,
	schedulerSnapshot *service.SchedulerSnapshotService,
	tokenRefresh *service.TokenRefreshService,
	cnProviderBalanceCheck *service.CNProviderBalanceCheckService,
	codexVersionSync *service.OpenAICodexVersionSyncService,
	claudeCodeVersionSync *service.ClaudeCodeVersionSyncService,
	proxyExpiry *service.ProxyExpiryService,
	openAIRequestTimezoneRefreshWorker *service.OpenAIRequestTimezoneRefreshWorker,
	usageCleanup *service.UsageCleanupService,
	pricing *service.PricingService,
	billingCache *service.BillingCacheService,
	usageRecordWorkerPool *service.UsageRecordWorkerPool,
	usageBillingLanes *service.UsageBillingLaneCombiner,
	balanceNotify *service.BalanceNotifyService,
	digestSessions *service.DigestSessionStore,
	subscriptionService *service.SubscriptionService,
	oauth *service.OAuthService,
	openaiOAuth *service.OpenAIOAuthService,
	geminiOAuth *service.GeminiOAuthService,
	antigravityOAuth *service.AntigravityOAuthService,
	geminiCachedContent *service.GeminiCachedContentService,
	grokOAuth *service.GrokOAuthService,
	openAIGateway *service.OpenAIGatewayService,
	backupSvc *service.BackupService,
	channelMonitorRunner *service.ChannelMonitorRunner,
	quotaFlusher *service.UserPlatformQuotaUsageFlusher,
	upstreamBillingProbe *service.UpstreamBillingProbeService,
	ollamaCloudUsage *service.OllamaCloudUsageService,
	opencodeGoUsage *service.OpenCodeGoUsageService,
	auditLog *service.AuditLogService,
	openAIAutoReset *service.OpenAIQuotaAutoResetService,
	contentModeration *service.ContentModerationService,
	pluginManager *service.PluginManager,
	usagePolicyService *service.UsagePolicyService,
	billingOutboxWorker *service.BillingOutboxWorker,
	runtime *workerruntime.Runtime,
) func() {
	return provideAppLifecycle(entClient, rdb, opsMetricsCollector, opsAggregation, opsAlertEvaluator, opsCleanup, opsScheduledReport, opsService, opsIngressReject, apiKeyService, authCacheInvalidationWorker, schedulerSnapshot, tokenRefresh, cnProviderBalanceCheck, codexVersionSync, claudeCodeVersionSync, proxyExpiry, openAIRequestTimezoneRefreshWorker, usageCleanup, pricing, billingCache, usageRecordWorkerPool, usageBillingLanes, balanceNotify, digestSessions, subscriptionService, oauth, openaiOAuth, geminiOAuth, antigravityOAuth, geminiCachedContent, grokOAuth, openAIGateway, backupSvc, channelMonitorRunner, quotaFlusher, upstreamBillingProbe, ollamaCloudUsage, opencodeGoUsage, auditLog, openAIAutoReset, contentModeration, pluginManager, usagePolicyService, billingOutboxWorker, runtime).Cleanup
}
