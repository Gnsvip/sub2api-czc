package repository

import (
	"context"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.OpenAIQuotaAuthFailureRepository = (*accountRepository)(nil)

// SetOpenAIOAuthErrorIfCredentialsUnchanged makes an authoritative quota 401
// visible to the existing Codex recovery queue without clobbering new tokens,
// an administrator pause, or a different account error. The scheduling event
// commits atomically with the state transition.
func (r *accountRepository) SetOpenAIOAuthErrorIfCredentialsUnchanged(ctx context.Context, id int64, credentials map[string]any, proxyID *int64, errorMsg string) (bool, error) {
	if scoped := r.accountTransactionScope(ctx); scoped != r {
		return scoped.SetOpenAIOAuthErrorIfCredentialsUnchanged(ctx, id, credentials, proxyID, errorMsg)
	}
	if !service.CodexLoginCanRecoverState(service.StatusError, errorMsg) || errorMsg == service.CodexAuthorizationPending {
		return false, nil
	}
	expected, err := json.Marshal(normalizeJSONMap(credentials))
	if err != nil {
		return false, err
	}
	result, err := r.sql.ExecContext(ctx, `WITH updated AS (
 UPDATE accounts AS a SET
 extra=CASE WHEN a.schedulable
 THEN COALESCE(a.extra,'{}'::jsonb)||'{"openai_codex_auth_auto_paused":true}'::jsonb
 ELSE COALESCE(a.extra,'{}'::jsonb)-'openai_codex_auth_auto_paused' END,
 status='error',error_message=$2,schedulable=FALSE,updated_at=NOW()
 WHERE a.id=$1 AND `+codexLoginAccountSQL+`
 AND a.status='active' AND a.credentials=$3::jsonb
 AND a.proxy_id IS NOT DISTINCT FROM $4
 AND COALESCE(a.credentials->>'access_token','') NOT LIKE 'at-%'
 RETURNING a.id
 ) INSERT INTO scheduler_outbox(event_type,account_id,group_id,payload)
 SELECT $5,updated.id,NULL,NULL FROM updated`, id, errorMsg, string(expected), proxyID, service.SchedulerOutboxEventAccountChanged)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return false, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, id)
	return true, nil
}
