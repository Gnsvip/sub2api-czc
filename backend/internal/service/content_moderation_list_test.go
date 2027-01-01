package service

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

type contentModerationListFilterRepo struct {
	contentModerationTestRepo
	filter ContentModerationLogFilter
	items  []ContentModerationLog
}

func (r *contentModerationListFilterRepo) ListLogs(_ context.Context, filter ContentModerationLogFilter) ([]ContentModerationLog, *pagination.PaginationResult, error) {
	r.filter = filter
	return r.items, &pagination.PaginationResult{Total: int64(len(r.items)), Page: 1, PageSize: filter.Pagination.PageSize}, nil
}

func (r *contentModerationListFilterRepo) ListUserSecurityRecords(_ context.Context, userID int64, limit, offset int) ([]ContentModerationLog, error) {
	if userID != 7 || limit != 21 || offset != 20 {
		return nil, context.Canceled
	}
	return r.items, nil
}

func TestContentModerationMyRecordsIsolatedProjection(t *testing.T) {
	owner, other := int64(7), int64(8)
	repo := &contentModerationListFilterRepo{}
	for i := 0; i < 21; i++ {
		repo.items = append(repo.items, ContentModerationLog{
			UserID: &owner, Model: "model-A", InputExcerpt: "me@example.org",
			UserEmail: "hidden-user", MatchedKeyword: "private-rule", ArchiveID: "staff-only",
			DispositionTarget: "api_key", DispositionTransitioned: true,
		})
	}
	svc := &ContentModerationService{repo: repo}
	data, err := svc.ListMySecurityRecords(context.Background(), owner, 2)
	require.NoError(t, err)
	require.Len(t, data.Items, 20)
	require.True(t, data.HasMore)
	require.True(t, data.Items[0].KeyPaused)
	require.Equal(t, "model-A", data.Items[0].Model)
	body, err := json.Marshal(data)
	require.NoError(t, err)
	for _, private := range []string{"me@example.org", "hidden-user", "private-rule", "staff-only", "user_id"} {
		require.NotContains(t, string(body), private)
	}
	repo.items[0].UserID = &other
	data, err = svc.ListMySecurityRecords(context.Background(), owner, 2)
	require.Error(t, err)
	require.Nil(t, data)
}

func TestContentModerationServiceGetLog_ReturnsAnyActionByID(t *testing.T) {
	repo := &contentModerationListFilterRepo{
		items: []ContentModerationLog{{ID: 41, Action: ContentModerationActionAllow}},
	}
	svc := &ContentModerationService{repo: repo}

	item, err := svc.GetLog(context.Background(), 41)

	require.NoError(t, err)
	require.Equal(t, int64(41), item.ID)
	require.NotNil(t, repo.filter.LogID)
	require.Equal(t, int64(41), *repo.filter.LogID)
	require.Empty(t, repo.filter.Result)
	require.Equal(t, 1, repo.filter.Pagination.PageSize)
}

func TestContentModerationServiceGetLog_NotFound(t *testing.T) {
	svc := &ContentModerationService{repo: &contentModerationListFilterRepo{}}

	item, err := svc.GetLog(context.Background(), 404)

	require.Nil(t, item)
	require.Error(t, err)
	require.Equal(t, http.StatusNotFound, infraerrors.Code(err))
	require.Equal(t, "CONTENT_MODERATION_LOG_NOT_FOUND", infraerrors.Reason(err))
}

func TestContentModerationServiceListLogs_AllowsOnlyAuditRecordViews(t *testing.T) {
	tests := []struct {
		name     string
		result   string
		expected string
	}{
		{name: "defaults to violation blocked view", result: "pass", expected: ContentModerationLogResultViolationBlocked},
		{name: "normalizes upstream safety", result: " UPSTREAM_SAFETY ", expected: "upstream_safety"},
		{name: "cyber policy", result: ContentModerationLogResultCyberPolicy, expected: ContentModerationLogResultCyberPolicy},
		{name: "usage policy", result: ContentModerationLogResultUsagePolicy, expected: ContentModerationLogResultUsagePolicy},
		{name: "violation blocked", result: ContentModerationLogResultViolationBlocked, expected: ContentModerationLogResultViolationBlocked},
		{name: "legacy content blocked", result: ContentModerationLogResultContentBlocked, expected: ContentModerationLogResultViolationBlocked},
		{name: "legacy blocked", result: ContentModerationLogResultBlocked, expected: ContentModerationLogResultViolationBlocked},
		{name: "restricted", result: ContentModerationLogResultRestricted, expected: ContentModerationLogResultRestricted},
		{name: "normalizes risky shadow", result: " RISKY_SHADOW ", expected: ContentModerationLogResultRiskyShadow},
		{name: "review unavailable", result: ContentModerationLogResultReviewFailure, expected: ContentModerationLogResultReviewFailure},
		{name: "evidence capacity", result: ContentModerationLogResultEvidenceCapacityExceeded, expected: ContentModerationLogResultEvidenceCapacityExceeded},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &contentModerationListFilterRepo{}
			svc := &ContentModerationService{repo: repo}

			_, _, err := svc.ListLogs(context.Background(), ContentModerationLogFilter{
				Pagination: pagination.PaginationParams{
					Page:      -1,
					PageSize:  1000,
					SortOrder: "",
				},
				Result: tt.result,
			})

			require.NoError(t, err)
			require.Equal(t, tt.expected, repo.filter.Result)
			require.Equal(t, 1, repo.filter.Pagination.Page)
			require.Equal(t, 100, repo.filter.Pagination.PageSize)
			require.Equal(t, pagination.SortOrderDesc, repo.filter.Pagination.SortOrder)
		})
	}
}
