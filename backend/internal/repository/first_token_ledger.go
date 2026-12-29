package repository

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Cleanup is amortized over writes, never over normal unsigned traffic. The
// time predicates in claims and lookups enforce expiry even on an idle site.
var firstTokenWriteCount atomic.Uint64
var firstTokenPruning atomic.Bool

func pruneFirstTokenLedger(db *sql.DB) {
	if firstTokenWriteCount.Add(1)%128 != 1 || !firstTokenPruning.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer firstTokenPruning.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = db.ExecContext(ctx, `
WITH expired_attempts AS (
    DELETE FROM first_token_attempts WHERE ctid IN (
        SELECT ctid FROM first_token_attempts WHERE created_at < NOW() - INTERVAL '7 days'
        ORDER BY created_at LIMIT 1024 FOR UPDATE SKIP LOCKED
    )
), expired_bindings AS (
    DELETE FROM first_token_relay_bindings WHERE ctid IN (
        SELECT ctid FROM first_token_relay_bindings WHERE created_at < NOW() - INTERVAL '24 hours'
        ORDER BY created_at LIMIT 1024 FOR UPDATE SKIP LOCKED
    )
)
DELETE FROM first_token_request_claims WHERE ctid IN (
    SELECT ctid FROM first_token_request_claims WHERE created_at < NOW() - INTERVAL '24 hours'
    ORDER BY created_at LIMIT 1024 FOR UPDATE SKIP LOCKED
)`)
	}()
}

func (r *settingRepository) firstTokenWrite(ctx context.Context, query string, args ...any) error {
	db, err := ProvideSQLDB(r.client)
	if err != nil {
		return err
	}
	pruneFirstTokenLedger(db)
	result, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return service.ErrFirstTokenEvidenceConflict
	}
	return err
}

// Upserts merge independent facts, never overwrite a conflicting identity,
// known amount or original timestamp. An early receipt supplies only the
// physical attempt ID, account ID and possibly the upstream request ID.
func (r *settingRepository) SaveFirstTokenAttempt(ctx context.Context, e service.FirstTokenAttempt) error {
	return r.firstTokenWrite(ctx, `
INSERT INTO first_token_attempts AS old (
    attempt_id, account_id, api_key_id, request_id, upstream_request_id, model, effort,
    first_token_ms, timed_out, cancel_requested, cancel_confirmed, retry, not_sent,
    billable, completed, consecutive, canceled_reason, requested_model, upstream_model, transport
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)
ON CONFLICT (attempt_id) DO UPDATE SET
    api_key_id = EXCLUDED.api_key_id, request_id = EXCLUDED.request_id,
    upstream_request_id = COALESCE(NULLIF(old.upstream_request_id,''), EXCLUDED.upstream_request_id),
    model = EXCLUDED.model, effort = EXCLUDED.effort,
    requested_model = EXCLUDED.requested_model, upstream_model = EXCLUDED.upstream_model,
    transport = EXCLUDED.transport,
    first_token_ms = COALESCE(old.first_token_ms, EXCLUDED.first_token_ms),
    timed_out = old.timed_out OR EXCLUDED.timed_out,
    cancel_requested = old.cancel_requested OR EXCLUDED.cancel_requested,
    cancel_confirmed = old.cancel_confirmed OR EXCLUDED.cancel_confirmed,
    retry = old.retry OR EXCLUDED.retry, not_sent = old.not_sent OR EXCLUDED.not_sent,
    billable = old.billable OR EXCLUDED.billable, completed = old.completed OR EXCLUDED.completed,
    consecutive = GREATEST(old.consecutive, EXCLUDED.consecutive),
    canceled_reason = COALESCE(NULLIF(old.canceled_reason,''), EXCLUDED.canceled_reason)
WHERE old.account_id = EXCLUDED.account_id
    AND (old.api_key_id IS NULL OR (old.api_key_id = EXCLUDED.api_key_id AND old.request_id = EXCLUDED.request_id
        AND old.model = EXCLUDED.model AND old.effort = EXCLUDED.effort
        AND old.requested_model = EXCLUDED.requested_model AND old.upstream_model = EXCLUDED.upstream_model
        AND old.transport = EXCLUDED.transport))
    AND (old.upstream_request_id = '' OR EXCLUDED.upstream_request_id = ''
        OR old.upstream_request_id = EXCLUDED.upstream_request_id)
    AND NOT (EXCLUDED.not_sent AND (old.upstream_cost IS NOT NULL OR old.billable OR old.cancel_confirmed))
    AND NOT (old.upstream_completed_after_timeout AND (EXCLUDED.not_sent OR EXCLUDED.cancel_confirmed OR NOT EXCLUDED.timed_out))
    AND NOT (old.not_sent AND (EXCLUDED.billable OR EXCLUDED.cancel_confirmed))`,
		e.AttemptID, e.AccountID, e.APIKeyID, e.RequestID, e.UpstreamRequestID, e.Model, e.Effort,
		e.FirstTokenMS, e.TimedOut, e.CancelRequested, e.CancelConfirmed, e.Retry, e.NotSent,
		e.Billable, e.Completed, e.Consecutive, e.CanceledReason, e.RequestedModel, e.UpstreamModel, e.Transport)
}

func (r *settingRepository) SaveFirstTokenReceipt(ctx context.Context, attemptID string, accountID int64, upstreamRequestID, costUSD string, cancelConfirmed bool) error {
	return r.firstTokenWrite(ctx, `
INSERT INTO first_token_attempts AS old
    (attempt_id, account_id, upstream_request_id, upstream_cost, cancel_confirmed)
VALUES ($1, $2, $3, NULLIF($4::text,'')::numeric, $5)
ON CONFLICT (attempt_id) DO UPDATE SET
    upstream_cost = COALESCE(old.upstream_cost, EXCLUDED.upstream_cost),
    upstream_request_id = COALESCE(NULLIF(old.upstream_request_id,''), EXCLUDED.upstream_request_id),
    cancel_confirmed = old.cancel_confirmed OR EXCLUDED.cancel_confirmed
WHERE old.account_id = EXCLUDED.account_id AND NOT old.not_sent
    AND NOT (old.upstream_completed_after_timeout AND EXCLUDED.cancel_confirmed)
    AND (old.upstream_request_id = '' OR EXCLUDED.upstream_request_id = ''
        OR old.upstream_request_id = EXCLUDED.upstream_request_id)
    AND (old.upstream_cost IS NULL OR EXCLUDED.upstream_cost IS NULL OR old.upstream_cost = EXCLUDED.upstream_cost)`,
		attemptID, accountID, upstreamRequestID, costUSD, cancelConfirmed)
}

func (r *settingRepository) BindFirstTokenRelay(ctx context.Context, requestID string, apiKeyID int64, attemptID string) error {
	return r.firstTokenWrite(ctx, `
INSERT INTO first_token_relay_bindings AS old (request_id, api_key_id, attempt_id)
VALUES ($1, $2, $3) ON CONFLICT (api_key_id, attempt_id) DO UPDATE
SET request_id = old.request_id WHERE old.request_id = EXCLUDED.request_id
    AND old.created_at > NOW() - INTERVAL '24 hours'`, requestID, apiKeyID, attemptID)
}

func (r *settingRepository) ConfirmFirstTokenRelayCompletion(ctx context.Context, requestID string, apiKeyID int64, attemptID string) error {
	return r.firstTokenWrite(ctx, `
UPDATE first_token_relay_bindings SET completed_after_timeout = TRUE
WHERE request_id = $1 AND api_key_id = $2 AND attempt_id = $3
  AND created_at > NOW() - INTERVAL '24 hours'`, requestID, apiKeyID, attemptID)
}

func (r *settingRepository) BindFirstTokenRelayWSCharge(ctx context.Context, requestID string, apiKeyID int64, attemptID, wsRequestID string) error {
	return r.firstTokenWrite(ctx, `
UPDATE first_token_relay_bindings SET ws_request_id = $4
WHERE request_id = $1 AND api_key_id = $2 AND attempt_id = $3
  AND (ws_request_id IS NULL OR ws_request_id = $4)
  AND created_at > NOW() - INTERVAL '24 hours'`, requestID, apiKeyID, attemptID, wsRequestID)
}

func (r *settingRepository) FirstTokenRelayCompleted(ctx context.Context, apiKeyID int64, attemptID string) (bool, error) {
	db, err := ProvideSQLDB(r.client)
	if err != nil {
		return false, err
	}
	var completed bool
	err = db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM first_token_relay_bindings
    WHERE api_key_id = $1 AND attempt_id = $2 AND completed_after_timeout
      AND created_at > NOW() - INTERVAL '24 hours'
)`, apiKeyID, attemptID).Scan(&completed)
	return completed, err
}

func (r *settingRepository) SaveFirstTokenCompletion(ctx context.Context, attemptID string, accountID int64, upstreamRequestID string) error {
	return r.firstTokenWrite(ctx, `
INSERT INTO first_token_attempts AS old
    (attempt_id, account_id, upstream_request_id, upstream_completed_after_timeout)
VALUES ($1, $2, $3, TRUE)
ON CONFLICT (attempt_id) DO UPDATE SET
    upstream_completed_after_timeout = TRUE,
    upstream_request_id = COALESCE(NULLIF(old.upstream_request_id,''), EXCLUDED.upstream_request_id)
WHERE old.account_id = EXCLUDED.account_id AND NOT old.not_sent AND NOT old.cancel_confirmed
    AND (old.api_key_id IS NULL OR old.timed_out)
    AND (old.upstream_request_id = '' OR EXCLUDED.upstream_request_id = ''
        OR old.upstream_request_id = EXCLUDED.upstream_request_id)`,
		attemptID, accountID, upstreamRequestID)
}

func (r *settingRepository) ClaimFirstTokenRequest(ctx context.Context, apiKeyID int64, idempotencyHash, payloadHash string) (bool, error) {
	err := r.firstTokenWrite(ctx, `
INSERT INTO first_token_request_claims AS old (api_key_id, key_hash, payload_hash)
VALUES ($1, $2, $3) ON CONFLICT (api_key_id, key_hash) DO UPDATE
SET payload_hash = EXCLUDED.payload_hash, created_at = NOW()
WHERE old.created_at <= NOW() - INTERVAL '24 hours'`, apiKeyID, idempotencyHash, payloadHash)
	if errors.Is(err, service.ErrFirstTokenEvidenceConflict) {
		return false, nil
	}
	return err == nil, err
}

// Outbox enqueue alone does not prove a debit. A matching fingerprint in the
// transactional claim table (or its archive) proves the command committed,
// even if the finalization worker crashed after commit. Only the actual balance
// or subscription debit counts, never provider estimates or quota counters.
const firstTokenSettledCostSQL = `
SELECT ( (o.command #>> '{billing,BalanceCost}')::numeric +
         CASE WHEN o.command #>> '{billing,SubscriptionID}' IS NOT NULL
              THEN (o.command #>> '{billing,SubscriptionCost}')::numeric
              ELSE 0 END )::numeric(20,8) AS amount
FROM billing_attempt_outbox o
WHERE o.api_key_id = b.api_key_id
    AND o.attempt_id = regexp_replace(b.request_id, '^attempt:', '')
    AND o.command->>'request_id' = b.request_id
    AND o.command #>> '{billing,RequestID}' = b.request_id
    AND o.command #>> '{billing,APIKeyID}' = b.api_key_id::text
    AND (b.account_id IS NULL OR o.command #>> '{billing,AccountID}' = b.account_id::text)
    AND o.command #>> '{billing,RequestFingerprint}' = o.request_fingerprint
    AND o.request_fingerprint <> ''
    AND (EXISTS (SELECT 1 FROM usage_billing_dedup d
         WHERE d.request_id = b.request_id AND d.api_key_id = b.api_key_id
           AND d.request_fingerprint = o.request_fingerprint)
      OR EXISTS (SELECT 1 FROM usage_billing_dedup_archive d
         WHERE d.request_id = b.request_id AND d.api_key_id = b.api_key_id
           AND d.request_fingerprint = o.request_fingerprint))`

func (r *settingRepository) FirstTokenLocalCost(ctx context.Context, requestID string, apiKeyID int64, attemptID string) (string, bool, error) {
	db, err := ProvideSQLDB(r.client)
	if err != nil {
		return "", false, err
	}
	var amount sql.NullString
	err = db.QueryRowContext(ctx, `
SELECT settled.amount::text FROM (
    SELECT COALESCE(ws_request_id,request_id) AS request_id, api_key_id,
           NULL::bigint AS account_id, created_at AS bound_at
    FROM first_token_relay_bindings
    WHERE api_key_id = $1 AND attempt_id = $2
      AND ($3::text = '' OR request_id = $3 OR ws_request_id = $3)
      AND created_at > NOW() - INTERVAL '24 hours'
) b CROSS JOIN LATERAL (`+firstTokenSettledCostSQL+`
    AND o.created_at >= b.bound_at) settled`, apiKeyID, attemptID, requestID).Scan(&amount)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return amount.String, amount.Valid && err == nil, err
}
