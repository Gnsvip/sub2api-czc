package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountRepository_SetOpenAIOAuthErrorIfCredentialsUnchanged(t *testing.T) {
	for _, affected := range []int64{0, 1} {
		exec := &recordingSQLExecutor{result: rowsAffectedResult(affected)}
		repo := newAccountRepositoryWithSQL(nil, exec, nil)
		proxyID := int64(7)
		applied, err := repo.SetOpenAIOAuthErrorIfCredentialsUnchanged(context.Background(), 42,
			map[string]any{"access_token": "synthetic", "_token_version": 3}, &proxyID, "Token revoked (401): token_revoked")
		require.NoError(t, err)
		require.Equal(t, affected == 1, applied)
		require.Len(t, exec.execQueries, 1, "state and scheduler outbox must commit atomically")
		query := normalizeSQLWhitespace(exec.execQueries[0])
		require.Contains(t, query, "WITH updated AS")
		require.Contains(t, query, "a.credentials=$3::jsonb")
		require.Contains(t, query, "a.proxy_id IS NOT DISTINCT FROM $4")
		require.Contains(t, query, "a.status='active'")
		require.Contains(t, query, "CASE WHEN a.schedulable")
		require.Contains(t, query, "INSERT INTO scheduler_outbox")
		require.Contains(t, query, "FROM updated")
		require.Contains(t, exec.execArgs[0][2], `"_token_version":3`)
		require.Equal(t, &proxyID, exec.execArgs[0][3])
		require.Equal(t, service.SchedulerOutboxEventAccountChanged, exec.execArgs[0][4])
	}
}

func TestAccountRepository_SetOpenAIOAuthErrorRejectsNonRecoverableReason(t *testing.T) {
	exec := &recordingSQLExecutor{result: rowsAffectedResult(1)}
	repo := newAccountRepositoryWithSQL(nil, exec, nil)
	for _, reason := range []string{"unrelated error", "Authentication failed (401): account_deactivated", service.CodexAuthorizationPending} {
		applied, err := repo.SetOpenAIOAuthErrorIfCredentialsUnchanged(context.Background(), 42, nil, nil, reason)
		require.NoError(t, err)
		require.False(t, applied)
	}
	require.Empty(t, exec.execQueries)
}
