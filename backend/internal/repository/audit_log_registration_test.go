//go:build unit

package repository

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestRegistrationAuditPostgres(t *testing.T) {
	db := scopedAdminKeyTestDB(t)
	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "180_audit_logs.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)
	repo := NewAuditLogRepository(db)
	ctx := context.Background()
	for _, log := range []*service.AuditLog{
		{Method: "POST", Path: service.AuditSendVerifyCodePath, StatusCode: 429, RequestID: "req_1",
			Extra: map[string]any{"masked_email": "u***r@example.com", "registration_reason": "VERIFY_CODE_TOO_FREQUENT"}},
		{Method: "POST", Path: service.AuditRegisterPath, StatusCode: 400, RequestID: "reqX1",
			RequestBody: "legacy-sensitive-data", Extra: map[string]any{"query": "legacy-sensitive-query"}},
		{Method: "POST", Path: service.AuditRegisterPath, StatusCode: 200},
		{Method: "POST", Path: "/api/v1/auth/login", StatusCode: 400},
		{Method: "GET", Path: service.AuditRegisterPath, StatusCode: 400},
	} {
		require.NoError(t, repo.Insert(ctx, log))
	}
	for query, total := range map[string]int{"": 2, "req_1": 1, "U***r@": 1, "legacy-sensitive": 0, "%": 0} {
		page, err := repo.List(ctx, &service.AuditLogFilter{RegistrationFailed: true, Query: query})
		require.NoError(t, err)
		require.Equal(t, total, page.Total, query)
		require.Len(t, page.Logs, total)
		for _, log := range page.Logs {
			require.NotContains(t, log.Extra, "query")
			detail, err := repo.GetByID(ctx, log.ID)
			require.NoError(t, err)
			require.Empty(t, detail.RequestBody)
			require.NotContains(t, detail.Extra, "query")
		}
	}
	all, err := repo.List(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, 5, all.Total)
}
