package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Consult the indexed source logs, not the delayed rollups. Never hold a DB
// connection for the duration of a probe. The unique key is the final guard
// against concurrent workers, restarts and uncertain upstream completion.
func (r *channelMonitorV2Repository) ClaimIdleProbe(ctx context.Context, t service.ChannelMonitorV2ProbeTarget,
	version int, platforms []string, slot time.Time, period time.Duration) (string, error) {
	var platform string
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO channel_monitor_v2_idle_probes (group_id,bucket_start,platform,model)
		SELECT g.id,$2,g.platform,$3 FROM groups g
		JOIN channel_monitor_v2_config c ON c.id=1 AND c.enabled AND c.version=$4
		WHERE g.id=$1 AND g.status='active' AND g.deleted_at IS NULL
		  AND g.platform = ANY($5) AND now() >= $2::timestamptz AND now() < $2::timestamptz + $6::interval
		  AND NOT EXISTS (SELECT 1 FROM channel_monitor_v2_idle_probes p
		                  WHERE p.group_id=g.id AND p.bucket_start >= now()-interval '1 hour'
		                    AND (p.bucket_start=$2 OR p.checked_at>now()-$6::interval+interval '5 seconds'))
		  AND NOT EXISTS (SELECT 1 FROM usage_logs u WHERE u.group_id=g.id AND u.created_at >= now()-$6::interval)
		  AND NOT EXISTS (SELECT 1 FROM ops_error_logs e WHERE e.group_id=g.id AND e.created_at >= now()-$6::interval)
		ON CONFLICT DO NOTHING RETURNING platform`,
		t.GroupID, slot, t.Model, version, pq.Array(platforms), fmt.Sprintf("%d seconds", int(period.Seconds()))).Scan(&platform)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return platform, err
}

func (r *channelMonitorV2Repository) FinishIdleProbe(ctx context.Context, id int64, slot time.Time,
	period, elapsed time.Duration, outcome service.ChannelMonitorV2ProbeOutcome, threshold int, slowMS int64) error {
	if len(outcome.Attempts) == 0 {
		return nil
	}
	attempts, err := json.Marshal(outcome.Attempts)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		WITH outcome AS (
		  SELECT p.group_id,p.bucket_start,
		    CASE WHEN $4 OR $9 THEN 0 ELSE 1+COALESCE(prev.consecutive_failures,0) END AS failures
		  FROM channel_monitor_v2_idle_probes p
		  LEFT JOIN channel_monitor_v2_idle_probes prev ON prev.group_id=p.group_id
		    AND prev.model=p.model AND prev.platform=p.platform AND prev.bucket_start=$3
		  WHERE p.group_id=$1 AND p.bucket_start=$2
		)
		UPDATE channel_monitor_v2_idle_probes p SET duration_ms=$5, consecutive_failures=o.failures, attempts=$8::jsonb,
		  status=CASE WHEN $9 THEN NULL
		              WHEN o.failures >= $6 THEN 'critical'
		              WHEN o.failures > 0 OR ($7::bigint > 0 AND $5::bigint >= $7::bigint) THEN 'warning'
		              ELSE 'healthy' END
		FROM outcome o WHERE p.group_id=o.group_id AND p.bucket_start=o.bucket_start AND p.duration_ms IS NULL`,
		id, slot, slot.Add(-period), outcome.Success(), elapsed.Milliseconds(), threshold, slowMS, string(attempts), outcome.Incomplete)
	return err
}

// Admin-only, paged by the existing (group_id,bucket_start) primary key.
// Neither the public matrix nor the aggregation queries read this JSON.
func (r *channelMonitorV2Repository) ListIdleProbes(ctx context.Context, id int64, before *time.Time) ([]service.ChannelMonitorV2ProbeRound, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT bucket_start,checked_at,model,COALESCE(status,'incomplete'),duration_ms,consecutive_failures,attempts
		FROM channel_monitor_v2_idle_probes
		WHERE group_id=$1 AND bucket_start < COALESCE($2::timestamptz, 'infinity'::timestamptz)
		  AND duration_ms IS NOT NULL
		ORDER BY bucket_start DESC LIMIT 20`, id, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rounds := make([]service.ChannelMonitorV2ProbeRound, 0)
	for rows.Next() {
		var round service.ChannelMonitorV2ProbeRound
		var data []byte
		if err := rows.Scan(&round.Slot, &round.CheckedAt, &round.Model, &round.Status, &round.DurationMS, &round.ConsecutiveFailures, &data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &round.Attempts); err != nil {
			return nil, err
		}
		rounds = append(rounds, round)
	}
	return rounds, rows.Err()
}

func channelMonitorV2BucketAvailability(metrics service.ChannelMonitorV2Metric, health service.ChannelMonitorV2Health,
	probe *service.ChannelMonitorV2Availability) *service.ChannelMonitorV2Availability {
	if traffic := service.ChannelMonitorV2TrafficAvailability(metrics, health); traffic != nil {
		return traffic
	}
	return probe
}

// Only the group matrix gets synthetic observations. Never merge them into
// metricAccumulator, latency histograms, leaderboards or health thresholds.
func (r *channelMonitorV2Repository) loadIdleObservations(ctx context.Context, filter service.ChannelMonitorV2Filter,
	cfg service.ChannelMonitorV2Config, groupBy service.ChannelMonitorV2GroupBy,
	groupInfo map[int64]channelMonitorV2GroupInfo,
	accs map[channelMonitorV2MatrixKey]*channelMonitorV2MatrixAccumulator) error {
	if len(groupInfo) == 0 || filter.Bucket <= 0 ||
		(groupBy != service.ChannelMonitorV2GroupByPlatformGroup && groupBy != service.ChannelMonitorV2GroupByPlatformGroupModel) {
		return nil
	}
	// For a 90m view, a 30m reservation may start before the visible window.
	// Filter and bin by the actual check time, using bucket_start as an index bound.
	scan := filter
	scan.Start = filter.Start.Add(-30 * time.Minute)
	where, args := channelMonitorV2Where(scan, cfg, "p")
	args = append([]any{fmt.Sprintf("%d seconds", int(filter.Bucket.Seconds())), filter.Start}, args...)
	bin := channelMonitorV2DateBinExpr("p.checked_at")
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT ON (p.platform,p.group_id,p.model,`+bin+`)
		p.platform,p.group_id,p.model,p.checked_at,p.status,p.duration_ms
		FROM channel_monitor_v2_idle_probes p `+shiftSQLPlaceholders(where, 2)+`
		AND p.status IS NOT NULL AND p.checked_at >= $2 AND p.checked_at < $4
		ORDER BY p.platform,p.group_id,p.model,`+bin+`,
		  CASE p.status WHEN 'critical' THEN 3 WHEN 'warning' THEN 2 ELSE 1 END DESC, p.checked_at DESC`, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var platform, model string
		var id int64
		var at time.Time
		var duration int64
		var state string
		if err := rows.Scan(&platform, &id, &model, &at, &state, &duration); err != nil {
			return err
		}
		info, ok := groupInfo[id]
		if !ok || info.platform != platform || !channelMonitorV2ModelSelected(filter, cfg, platform, model) {
			continue
		}
		key := channelMonitorV2MatrixDimensionKey(groupBy, cfg, platform, id, model)
		acc := accs[key]
		if acc == nil {
			// A specific model may not have a traffic row yet. Only seed it if
			// its group was included in the authorized platform/group catalog.
			if groupBy != service.ChannelMonitorV2GroupByPlatformGroupModel {
				continue
			}
			acc = &channelMonitorV2MatrixAccumulator{total: newMetricAccumulator(), buckets: make(map[string]*metricAccumulator), groupName: info.name}
			accs[key] = acc
		}
		bucket := at.UTC().Truncate(filter.Bucket).Format(time.RFC3339Nano)
		if acc.probes == nil {
			acc.probes = make(map[string]*service.ChannelMonitorV2Availability)
		}
		observation := &service.ChannelMonitorV2Availability{Source: "probe", State: state, CheckedAt: &at, DurationMS: &duration}
		// Keep the worst result within the cell. An intermittent failure
		// must not disappear behind a later successful check.
		if prev := acc.probes[bucket]; prev == nil || observationRank(state) > observationRank(prev.State) ||
			(state == prev.State && at.After(*prev.CheckedAt)) {
			acc.probes[bucket] = observation
		}
		if acc.buckets[bucket] == nil {
			acc.buckets[bucket] = newMetricAccumulator()
		}
	}
	return rows.Err()
}

func observationRank(state string) int {
	switch state {
	case "critical":
		return 3
	case "warning":
		return 2
	default:
		return 1
	}
}
