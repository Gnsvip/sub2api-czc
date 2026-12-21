//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestChannelMonitorV2IdleProbeIsolation(t *testing.T) {
	ctx := context.Background()
	r := &channelMonitorV2Repository{db: integrationDB}
	cfg, err := r.GetConfig(ctx)
	require.NoError(t, err)
	require.NotNil(t, cfg.IdleProbes)
	group := mustCreateGroup(t, integrationEntClient, &service.Group{Name: "idle-probe-isolation", Platform: service.PlatformOpenAI, RateMultiplier: 1})
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM channel_monitor_v2_idle_probes WHERE group_id=$1", group.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE group_id=$1", group.ID)
		_ = integrationEntClient.Group.DeleteOneID(group.ID).Exec(ctx)
	})
	target := service.ChannelMonitorV2ProbeTarget{GroupID: group.ID, Model: "gpt-5.4"}
	cfg.GroupIDs = []int64{group.ID}
	cfg.IdleProbes.Targets = []service.ChannelMonitorV2ProbeTarget{target}
	period := 5 * time.Minute
	var now time.Time
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT now()").Scan(&now))
	slot := now.UTC().Truncate(period)
	claim := func() string {
		platform, err := r.ClaimIdleProbe(ctx, target, cfg.Version, []string{group.Platform}, slot, period)
		require.NoError(t, err)
		return platform
	}
	// The raw error is newer than all rollups. It must still suppress a paid call.
	logID, err := NewOpsRepository(integrationDB).InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{
		GroupID: &group.ID, RequestID: "idle-probe-skip", ErrorPhase: "upstream", ErrorType: "upstream_error",
		StatusCode: 503, Severity: "error", ErrorMessage: "busy", CreatedAt: now,
	})
	require.NoError(t, err)
	require.Empty(t, claim())
	_, err = integrationDB.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE id=$1", logID)
	require.NoError(t, err)
	require.Equal(t, group.Platform, claim())
	require.Empty(t, claim())
	previous := slot.Add(-period)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO channel_monitor_v2_idle_probes
		(group_id,bucket_start,checked_at,platform,model) VALUES ($1,$2,$2,$3,$4)`, group.ID, previous, group.Platform, target.Model)
	require.NoError(t, err)
	failed := service.ChannelMonitorV2ProbeOutcome{Attempts: []service.ChannelMonitorV2ProbeAttempt{
		{AccountID: 1, Model: target.Model, StatusCode: 503, DurationMS: 50, Reason: "no_channel"},
		{AccountID: 2, Model: target.Model, StatusCode: 503, DurationMS: 80, Reason: "no_account"},
	}}
	for _, at := range []time.Time{previous, slot} {
		require.NoError(t, r.FinishIdleProbe(ctx, group.ID, at, period, time.Second, failed, 2, 8000))
	}
	history, err := r.ListIdleProbes(ctx, group.ID, nil)
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.Equal(t, "warning", history[1].Status)
	require.Equal(t, 1, history[1].ConsecutiveFailures)
	require.Equal(t, "critical", history[0].Status)
	require.Equal(t, 2, history[0].ConsecutiveFailures)
	require.Equal(t, failed.Attempts, history[0].Attempts)
	older, err := r.ListIdleProbes(ctx, group.ID, &slot)
	require.NoError(t, err)
	require.Len(t, older, 1)
	filter := service.ChannelMonitorV2Filter{Start: slot.Add(-time.Hour), End: slot.Add(30 * time.Minute), Bucket: 30 * time.Minute,
		RestrictGroups: true, AllowedGroupIDs: []int64{group.ID}}
	matrix, err := r.GetMatrix(ctx, filter, *cfg, service.ChannelMonitorV2GroupByPlatformGroup, false)
	require.NoError(t, err)
	require.Len(t, matrix.Items, 1)
	row := matrix.Items[0]
	require.NotEmpty(t, row.Buckets)
	require.NotNil(t, row.Availability)
	require.Equal(t, "probe", row.Availability.Source)
	require.Equal(t, "critical", row.Availability.State)
	require.Nil(t, row.Health.Score)
	require.Zero(t, row.Metrics.RequestCount)
	require.Zero(t, row.Metrics.CacheRateDenominator)
	require.Zero(t, row.Metrics.TTFT.SampleCount)
	recovered := service.ChannelMonitorV2ProbeOutcome{Attempts: []service.ChannelMonitorV2ProbeAttempt{
		failed.Attempts[0], {AccountID: 2, Model: target.Model, StatusCode: 200, DurationMS: 7350},
	}}
	for i, elapsed := range []time.Duration{7999 * time.Millisecond, 8 * time.Second, 9 * time.Second} {
		at := slot.Add(time.Duration(i+1) * period)
		_, err = integrationDB.ExecContext(ctx, `INSERT INTO channel_monitor_v2_idle_probes
			(group_id,bucket_start,checked_at,platform,model) VALUES ($1,$2,$2,$3,$4)`, group.ID, at, group.Platform, target.Model)
		require.NoError(t, err)
		recovered.Incomplete = i == 2
		require.NoError(t, r.FinishIdleProbe(ctx, group.ID, at, period, elapsed, recovered, 2, 8000))
		require.NoError(t, r.FinishIdleProbe(ctx, group.ID, at, period, elapsed, failed, 2, 8000))
	}
	history, err = r.ListIdleProbes(ctx, group.ID, nil)
	require.NoError(t, err)
	require.Len(t, history, 5)
	require.Equal(t, "healthy", history[2].Status)
	require.Zero(t, history[2].ConsecutiveFailures)
	require.Equal(t, "warning", history[1].Status)
	require.Zero(t, history[1].ConsecutiveFailures)
	require.Equal(t, "incomplete", history[0].Status)
	require.Zero(t, history[0].ConsecutiveFailures)
	filter.AllowedGroupIDs = nil
	matrix, err = r.GetMatrix(ctx, filter, *cfg, service.ChannelMonitorV2GroupByPlatformGroup, false)
	require.NoError(t, err)
	require.Empty(t, matrix.Items)
}

// 配额模式 repo 层集成测试：
//   - Create/GetByID/Update 的 check_mode/account_id 往返
//   - InsertHistoryBatch → ListHistory / ListLatestForMonitorIDs 的 quota JSONB 回读
//     （裸 SQL 列 + scanMonitorQuota），以及探活模式旧行 quota=NULL 的兼容
//
// 注意 channelMonitorRepository 的 GetByID/裸 SQL 走全局 client（不识别 tx ctx），
// 因此本文件用 integrationEntClient 直连 + t.Cleanup 显式清理，不走 testEntTx 回滚。

func TestChannelMonitorQuotaModeRoundTrip(t *testing.T) {
	ctx := context.Background()
	repo := NewChannelMonitorRepository(integrationEntClient, integrationDB)

	account := mustCreateAccount(t, integrationEntClient, &service.Account{
		Name: "quota-linked-kimi", Platform: domain.PlatformKimi, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-kimi", "account_mode": service.AccountModeCoding},
	})
	t.Cleanup(func() {
		_ = integrationEntClient.Account.DeleteOneID(account.ID).Exec(ctx)
	})

	created := &service.ChannelMonitor{
		Name:             "kimi-quota-roundtrip",
		Provider:         service.MonitorProviderKimi,
		APIMode:          service.MonitorAPIModeChatCompletions,
		Endpoint:         "",
		APIKey:           "encrypted-empty",
		PrimaryModel:     "quota",
		Enabled:          true,
		IntervalSeconds:  60,
		CheckMode:        service.MonitorCheckModeQuota,
		AccountID:        &account.ID,
		BodyOverrideMode: service.MonitorBodyOverrideModeOff,
	}
	require.NoError(t, repo.Create(ctx, created))
	t.Cleanup(func() {
		_ = repo.Delete(ctx, created.ID)
	})

	loaded, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, service.MonitorCheckModeQuota, loaded.CheckMode)
	require.NotNil(t, loaded.AccountID)
	require.Equal(t, account.ID, *loaded.AccountID)

	// Update：切换模式并清空关联账号（probe 化）。
	loaded.CheckMode = service.MonitorCheckModeProbe
	loaded.AccountID = nil
	loaded.Endpoint = "https://api.moonshot.cn"
	require.NoError(t, repo.Update(ctx, loaded))

	reloaded, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, service.MonitorCheckModeProbe, reloaded.CheckMode)
	require.Nil(t, reloaded.AccountID)

	// 重新绑定账号。
	reloaded.CheckMode = service.MonitorCheckModeQuotaProbe
	reloaded.AccountID = &account.ID
	require.NoError(t, repo.Update(ctx, reloaded))
	final, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, service.MonitorCheckModeQuotaProbe, final.CheckMode)
	require.NotNil(t, final.AccountID)
}

func TestChannelMonitorHistoryQuotaRoundTrip(t *testing.T) {
	ctx := context.Background()
	repo := NewChannelMonitorRepository(integrationEntClient, integrationDB)

	monitor := &service.ChannelMonitor{
		Name:             "quota-history-roundtrip",
		Provider:         service.MonitorProviderOpenAI,
		APIMode:          service.MonitorAPIModeChatCompletions,
		Endpoint:         "https://api.openai.com",
		APIKey:           "encrypted",
		PrimaryModel:     "gpt-test",
		ExtraModels:      []string{"gpt-extra"},
		Enabled:          true,
		IntervalSeconds:  60,
		BodyOverrideMode: service.MonitorBodyOverrideModeOff,
	}
	require.NoError(t, repo.Create(ctx, monitor))
	t.Cleanup(func() {
		_ = repo.Delete(ctx, monitor.ID) // histories 级联删除
	})

	now := time.Now().UTC()
	rows := []*service.ChannelMonitorHistoryRow{
		{
			MonitorID: monitor.ID, Model: "gpt-test", Status: service.MonitorStatusOperational,
			Message: "ok", CheckedAt: now,
			Quota: &domain.MonitorQuotaSnapshot{
				Source:    "usage",
				Success:   true,
				PlanLevel: "PRO",
				Tiers: []domain.MonitorQuotaTier{
					{Window: "5h", UsedPercent: 42.5, Used: 17, Limit: 40, ResetAt: now.Add(time.Hour).Format(time.RFC3339)},
				},
				FetchedAt: now,
			},
		},
		{
			// 探活模式旧行：无 quota（NULL 兼容）。
			MonitorID: monitor.ID, Model: "gpt-extra", Status: service.MonitorStatusOperational,
			Message: "ok", CheckedAt: now,
		},
	}
	require.NoError(t, repo.InsertHistoryBatch(ctx, rows))

	history, err := repo.ListHistory(ctx, monitor.ID, "", 10)
	require.NoError(t, err)
	require.Len(t, history, 2)

	byModel := map[string]*service.ChannelMonitorHistoryEntry{}
	for _, entry := range history {
		byModel[entry.Model] = entry
	}
	withQuota := byModel["gpt-test"]
	require.NotNil(t, withQuota.Quota)
	require.True(t, withQuota.Quota.Success)
	require.Equal(t, "usage", withQuota.Quota.Source)
	require.Equal(t, "PRO", withQuota.Quota.PlanLevel)
	require.Len(t, withQuota.Quota.Tiers, 1)
	require.Equal(t, "5h", withQuota.Quota.Tiers[0].Window)
	require.InDelta(t, 42.5, withQuota.Quota.Tiers[0].UsedPercent, 0.001)
	require.Nil(t, byModel["gpt-extra"].Quota, "probe rows must read back as NULL quota")

	// 用户视图聚合：主模型最近一行带快照。
	latest, err := repo.ListLatestForMonitorIDs(ctx, []int64{monitor.ID})
	require.NoError(t, err)
	primaryRows := latest[monitor.ID]
	require.NotEmpty(t, primaryRows)
	var primaryQuota *domain.MonitorQuotaSnapshot
	for _, row := range primaryRows {
		if row.Model == "gpt-test" {
			primaryQuota = row.Quota
		}
	}
	require.NotNil(t, primaryQuota, "ListLatestForMonitorIDs must surface quota for the primary model")
	require.True(t, primaryQuota.Success)
}
