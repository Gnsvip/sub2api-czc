package repository

import (
	"context"
	"database/sql"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Successful HTTP and WebSocket TTFTs are already persisted. Merge them with exceptions,
// excluding only the same billable attempt (not the earlier timed-out account).
// A timeout with no observed content never enters the latency distribution.
// Keep costs NULL until corroborated; an unknown amount is not a free request.
const firstTokenStatsSQL = `
WITH exceptions AS MATERIALIZED (
    SELECT b.account_id, b.api_key_id, b.request_id, b.model, b.effort, b.first_token_ms,
           b.timed_out, b.cancel_requested, b.cancel_confirmed, b.retry, b.not_sent,
           b.billable, b.consecutive, b.upstream_cost, settled.amount AS local_cost,
           b.upstream_completed_after_timeout, b.canceled_reason, b.completed,
           b.transport, b.requested_model, b.upstream_model
    FROM first_token_attempts b
    LEFT JOIN LATERAL (` + firstTokenSettledCostSQL + `) settled ON b.billable
    WHERE b.created_at >= NOW() - INTERVAL '24 hours' AND b.api_key_id IS NOT NULL
), observations AS (
    SELECT account_id, model, effort, first_token_ms, timed_out, cancel_requested,
           cancel_confirmed, retry, consecutive, upstream_cost, local_cost,
           NOT not_sent AND upstream_cost IS NULL AS unknown_cost,
           timed_out AND upstream_completed_after_timeout AS late_completion,
           -- A missing or delayed bill is not a zero-dollar settlement.
           NOT not_sent AND (local_cost = 0 OR
               (NOT billable AND (timed_out OR cancel_requested OR canceled_reason <> ''
                   OR (retry AND NOT completed)))) AS unbilled,
           transport, requested_model, upstream_model
    FROM exceptions
    UNION ALL
    SELECT u.account_id, u.model,
           COALESCE(u.reasoning_effort,''), u.first_token_ms, FALSE, FALSE,
           FALSE, FALSE, 0, NULL::numeric, NULL::numeric, FALSE, FALSE, FALSE,
           CASE WHEN u.openai_ws_mode OR u.request_type = 3 THEN 'ws' ELSE 'http' END,
           COALESCE(NULLIF(u.requested_model,''),u.model), COALESCE(NULLIF(u.upstream_model,''),u.model)
    FROM usage_logs u
    JOIN accounts a ON a.id = u.account_id AND a.platform = 'openai'
    LEFT JOIN groups g ON g.id = u.group_id
    WHERE u.created_at >= NOW() - INTERVAL '24 hours'
      AND (u.stream OR u.openai_ws_mode OR u.request_type = 3) AND u.first_token_ms >= 0
      AND u.inbound_endpoint = '/v1/responses'
      AND NOT u.native_compaction_v2
      -- Keep the column statistics visible to PostgreSQL. COALESCE on both
      -- counters can reduce a day's traffic estimate to a single row, making
      -- the anti-join rescan every exception for every successful request.
      AND (u.image_count IS NULL OR u.image_count=0)
      AND (u.video_count IS NULL OR u.video_count=0)
      AND (g.id IS NULL OR g.platform = 'openai')
      AND NOT EXISTS (
          SELECT 1 FROM exceptions e
          WHERE e.billable AND e.api_key_id = u.api_key_id
            AND e.account_id = u.account_id AND e.request_id = u.request_id
      )
)
SELECT GROUPING(account_id) AS total, COALESCE(account_id, 0),
       COALESCE(model,''), COALESCE(effort,''), COUNT(*) AS attempts,
       COUNT(*) FILTER (WHERE timed_out) AS timeouts,
       COUNT(*) FILTER (WHERE cancel_requested),
       COUNT(*) FILTER (WHERE cancel_confirmed AND cancel_requested),
       COUNT(*) FILTER (WHERE retry), COALESCE(MAX(consecutive),0),
       COUNT(first_token_ms),
       percentile_disc(0.50) WITHIN GROUP (ORDER BY first_token_ms),
       percentile_disc(0.95) WITHIN GROUP (ORDER BY first_token_ms),
       percentile_disc(0.99) WITHIN GROUP (ORDER BY first_token_ms),
       COUNT(upstream_cost), COUNT(local_cost), COUNT(*) FILTER (WHERE unknown_cost),
       SUM(upstream_cost)::text, SUM(local_cost)::text,
       (SUM(upstream_cost) FILTER (WHERE retry))::text,
       (SUM(upstream_cost) FILTER (WHERE unbilled AND upstream_cost > 0))::text,
       COUNT(*) FILTER (WHERE late_completion),
       COALESCE(transport,''), COALESCE(requested_model,''), COALESCE(upstream_model,'')
FROM observations
GROUP BY GROUPING SETS ((), (account_id, model, effort, transport, requested_model, upstream_model))
ORDER BY total DESC, timeouts DESC, attempts DESC, 2, 3, 4, transport, requested_model, upstream_model
LIMIT 101`

const firstTokenRecentSQL = `
SELECT b.attempt_id, b.request_id, b.upstream_request_id, b.account_id, b.model,
       b.effort, b.first_token_ms, b.timed_out, b.cancel_requested, b.cancel_confirmed,
       b.retry, b.not_sent, b.completed, b.consecutive, b.canceled_reason,
       b.created_at, b.upstream_cost::text, settled.amount::text, b.upstream_completed_after_timeout,
       b.transport, b.requested_model, b.upstream_model
FROM (
    SELECT * FROM first_token_attempts
    WHERE created_at >= NOW() - INTERVAL '24 hours' AND api_key_id IS NOT NULL
    ORDER BY created_at DESC, attempt_id LIMIT 50
) b LEFT JOIN LATERAL (` + firstTokenSettledCostSQL + `) settled ON b.billable
ORDER BY b.created_at DESC, b.attempt_id`

func (r *settingRepository) ReadFirstTokenMetrics(ctx context.Context) (*service.FirstTokenMetrics, error) {
	db, err := ProvideSQLDB(r.client)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	result := &service.FirstTokenMetrics{
		WindowHours: 24, Breakdown: []service.FirstTokenStats{}, Recent: []service.FirstTokenAttemptView{},
	}
	rows, err := tx.QueryContext(ctx, firstTokenStatsSQL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var total int
		var st service.FirstTokenStats
		if err := rows.Scan(&total, &st.AccountID, &st.Model, &st.Effort,
			&st.Attempts, &st.Timeouts, &st.CancelRequested, &st.CancelConfirmed,
			&st.Retries, &st.ConsecutiveTimeouts, &st.FirstTokenSamples, &st.P50MS,
			&st.P95MS, &st.P99MS, &st.UpstreamConfirmed, &st.LocalConfirmed,
			&st.UnknownCosts, &st.UpstreamCost, &st.LocalCost, &st.RetryCost,
			&st.UpstreamUnbilledCost, &st.UpstreamCompletedAfterTimeout,
			&st.Transport, &st.RequestedModel, &st.UpstreamModel); err != nil {
			return nil, err
		}
		if total == 1 {
			result.Summary = st
		} else {
			result.Breakdown = append(result.Breakdown, st)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	recent, err := tx.QueryContext(ctx, firstTokenRecentSQL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = recent.Close() }()
	for recent.Next() {
		var e service.FirstTokenAttemptView
		if err := recent.Scan(&e.AttemptID, &e.RequestID, &e.UpstreamRequestID,
			&e.AccountID, &e.Model, &e.Effort, &e.FirstTokenMS, &e.TimedOut, &e.CancelRequested,
			&e.CancelConfirmed, &e.Retry, &e.NotSent, &e.Completed, &e.Consecutive, &e.CanceledReason,
			&e.CreatedAt, &e.UpstreamCost, &e.LocalCost, &e.UpstreamCompletedAfterTimeout,
			&e.Transport, &e.RequestedModel, &e.UpstreamModel); err != nil {
			return nil, err
		}
		result.Recent = append(result.Recent, e)
	}
	if err := recent.Err(); err != nil {
		return nil, err
	}
	return result, tx.Commit()
}
