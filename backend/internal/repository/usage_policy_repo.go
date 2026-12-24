package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type usagePolicyRepository struct {
	db *sql.DB
}

func NewUsagePolicyRepository(db *sql.DB) service.UsagePolicyRepository {
	return &usagePolicyRepository{db: db}
}

// Temporary Usage Policy cooldowns share the configured window with local
// moderation, without converting an upstream refusal into a permanent ban.
// Only decisions that were eligible at the time can count after a settings change.
const usagePolicyCountSQL = `
SELECT count(*) FROM usage_policy_violations v
JOIN users u ON u.id = v.user_id
WHERE v.user_id = $1 AND (v.auto_banned OR v.skip_reason = 'below_threshold')
  AND v.created_at >= NOW() - $2 * INTERVAL '1 hour'
  AND v.created_at > COALESCE(u.content_moderation_reset_at, '-infinity'::timestamptz)`

func (r *contentModerationRepository) CurrentUsagePolicyCount(ctx context.Context, userID int64, hours int) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, usagePolicyCountSQL, userID, hours).Scan(&count)
	return count, err
}

// RecordViolation serializes a user's requests. The user state and the
// disposition either commit together or both roll back.
func (r *usagePolicyRepository) RecordViolation(ctx context.Context, v *service.UsagePolicyViolation) (out service.UsagePolicyDecision, inserted bool, err error) {
	if r == nil || r.db == nil || v == nil || v.UserID <= 0 {
		return out, false, errors.New("invalid usage policy violation")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return out, false, err
	}
	defer func() { _ = tx.Rollback() }()
	var status string
	var reset, until sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT status, content_moderation_reset_at, usage_policy_unban_at
FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, v.UserID).Scan(&status, &reset, &until)
	if err != nil {
		return out, false, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT key,value FROM settings WHERE key IN ($1,$2,$3,$4) ORDER BY key FOR SHARE`,
		service.SettingKeyRiskControlEnabled, service.SettingKeyContentModerationConfig, service.SettingKeyCyberPolicyUserAllowlist, service.SettingKeyUsagePolicyConfig)
	if err != nil {
		return out, false, err
	}
	values := make(map[string]string, 4)
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err = rows.Scan(&key, &value); err != nil {
			return out, false, err
		}
		values[key] = value
	}
	if err = rows.Err(); err != nil {
		return out, false, err
	}
	cfg, hours, skip := service.UsagePolicyRules(values, v.UserID)
	if !cfg.Enabled {
		return out, false, nil
	}
	now := time.Now()
	if v.CreatedAt.IsZero() {
		v.CreatedAt = now
	}
	out.Threshold = cfg.BanThreshold
	switch {
	case skip != "":
	case reset.Valid && !v.CreatedAt.After(reset.Time):
		skip = "before_unban"
	case v.CreatedAt.Before(now.Add(-time.Duration(hours) * time.Hour)):
		skip = "expired"
	case status != "active" && (status != "disabled" || !until.Valid):
		skip = "already_disabled"
	default:
		err = tx.QueryRowContext(ctx, usagePolicyCountSQL, v.UserID, hours).Scan(&out.Count)
		if err != nil {
			return out, false, err
		}
		out.Count++
		if out.Count < cfg.BanThreshold {
			skip = "below_threshold"
		}
	}
	out.Status = skip
	if skip == "" {
		out.Status = "disabled"
		if status == "disabled" {
			out.Status = "extended"
		}
	}
	var id int64
	err = tx.QueryRowContext(ctx, `
INSERT INTO usage_policy_violations (
    user_id, request_id, client_request_id, api_key_id, account_id, group_id,
    platform, model, inbound_endpoint, status_code, upstream_status_code,
    error_message, auto_banned, skip_reason, created_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
ON CONFLICT (request_id) WHERE request_id <> '' DO NOTHING
RETURNING id`,
		v.UserID, strings.TrimSpace(v.RequestID), strings.TrimSpace(v.ClientRequestID),
		v.APIKeyID, v.AccountID, v.GroupID, v.Platform, v.Model, v.InboundEndpoint,
		v.StatusCode, v.UpstreamStatusCode, v.ErrorMessage, out.Banned(), skip, v.CreatedAt).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return service.UsagePolicyDecision{}, false, nil
	}
	if err != nil {
		return out, false, fmt.Errorf("insert usage policy violation: %w", err)
	}
	if out.Banned() {
		_, err = tx.ExecContext(ctx, `UPDATE users SET status='disabled',
            usage_policy_unban_at=GREATEST(usage_policy_unban_at,$2),updated_at=NOW()
            WHERE id=$1`, v.UserID, now.Add(service.UsagePolicyUserBanDuration))
		if err != nil {
			return out, false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return out, false, err
	}
	return out, true, nil
}

func (r *usagePolicyRepository) ListKeyStats(ctx context.Context) ([]service.UsagePolicyKeyStat, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("usage policy repository is unavailable")
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT
    v.user_id,
    COALESCE(u.email, ''),
    COALESCE(u.username, ''),
    COALESCE(u.role, ''),
    v.api_key_id,
    COALESCE(k.name, ''),
    COALESCE(k.status, ''),
    COUNT(*)::int,
    BOOL_OR(v.auto_banned),
    MAX(v.created_at)
FROM usage_policy_violations v
LEFT JOIN users u ON u.id = v.user_id
LEFT JOIN api_keys k ON k.id = v.api_key_id
GROUP BY v.user_id, u.email, u.username, u.role, v.api_key_id, k.name, k.status
ORDER BY COUNT(*) DESC, MAX(v.created_at) DESC`)
	if err != nil {
		return nil, fmt.Errorf("list usage policy stats: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []service.UsagePolicyKeyStat
	for rows.Next() {
		var row service.UsagePolicyKeyStat
		var apiKeyID sql.NullInt64
		if err := rows.Scan(
			&row.UserID,
			&row.Email,
			&row.Username,
			&row.Role,
			&apiKeyID,
			&row.APIKeyName,
			&row.APIKeyStatus,
			&row.Count,
			&row.AutoBanned,
			&row.LastAt,
		); err != nil {
			return nil, err
		}
		if apiKeyID.Valid {
			id := apiKeyID.Int64
			row.APIKeyID = &id
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *usagePolicyRepository) UnbanDueUsers(ctx context.Context, limit int) ([]int64, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("usage policy repository is unavailable")
	}
	if limit <= 0 {
		limit = 100
	}
	rows, err := r.db.QueryContext(ctx, `
WITH due AS (
    SELECT id
    FROM users
    WHERE deleted_at IS NULL
      AND status = 'disabled'
      AND usage_policy_unban_at IS NOT NULL
      AND usage_policy_unban_at <= NOW()
    ORDER BY usage_policy_unban_at ASC
    LIMIT $1
    FOR UPDATE SKIP LOCKED
)
UPDATE users AS u
SET status = 'active', usage_policy_unban_at = NULL, updated_at = NOW()
FROM due
WHERE u.id = due.id
RETURNING u.id`, limit)
	if err != nil {
		return nil, fmt.Errorf("unban due usage policy users: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
