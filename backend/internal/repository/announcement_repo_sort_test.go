package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/announcement"
	"github.com/Wei-Shaw/sub2api/ent/enttest"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	_ "modernc.org/sqlite"
)

func TestAnnouncementListOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		params pagination.PaginationParams
		wantBy string
		want   string
	}{
		{
			name:   "default created_at desc",
			params: pagination.PaginationParams{},
			wantBy: "created_at",
			want:   "desc",
		},
		{
			name: "title asc",
			params: pagination.PaginationParams{
				SortBy:    "title",
				SortOrder: "ASC",
			},
			wantBy: "title",
			want:   "asc",
		},
		{
			name: "status desc",
			params: pagination.PaginationParams{
				SortBy:    "status",
				SortOrder: "desc",
			},
			wantBy: "status",
			want:   "desc",
		},
		{
			name: "invalid falls back",
			params: pagination.PaginationParams{
				SortBy:    "sideways",
				SortOrder: "wat",
			},
			wantBy: "created_at",
			want:   "desc",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gotBy, gotOrder := announcementListOrder(tt.params)
			if gotBy != tt.wantBy || gotOrder != tt.want {
				t.Fatalf("announcementListOrder(%+v) = (%q, %q), want (%q, %q)", tt.params, gotBy, gotOrder, tt.wantBy, tt.want)
			}
		})
	}
}

func TestAnnouncementAudienceStatusCompatibility(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("PRAGMA foreign_keys = ON")
	require.NoError(t, err)
	client := enttest.NewClient(t, enttest.WithOptions(dbent.Driver(entsql.OpenDB(dialect.SQLite, db))))
	t.Cleanup(func() { _ = client.Close() })
	repo := NewAnnouncementRepository(client)
	ctx := context.Background()

	create := func(audience string) *service.Announcement {
		t.Helper()
		a := &service.Announcement{
			Title: "公告", Content: "正文", Status: "active", NotifyMode: "popup",
			Targeting: service.AnnouncementTargeting{Audience: audience},
		}
		require.NoError(t, repo.Create(ctx, a))
		require.Equal(t, "active", a.Status)
		return a
	}
	svip := create("svip")
	legacy := create("")
	standard := create("standard")
	public := create("all")

	// 模拟旧二进制的 active 查询，定向公告在回滚后不可见。
	legacyIDs := func() []int64 {
		t.Helper()
		ids, err := client.Announcement.Query().Where(announcement.StatusEQ("active")).IDs(ctx)
		require.NoError(t, err)
		return ids
	}
	require.ElementsMatch(t, []int64{legacy.ID, public.ID}, legacyIDs())
	for _, item := range []*service.Announcement{svip, standard} {
		stored, err := client.Announcement.Get(ctx, item.ID)
		require.NoError(t, err)
		require.Equal(t, announcementAudienceActive, stored.Status)
		got, err := repo.GetByID(ctx, item.ID)
		require.NoError(t, err)
		require.Equal(t, "active", got.Status)
		require.Equal(t, item.Targeting.Audience, got.Targeting.Audience)
	}

	// 受限状态与受众不一致时，详情、筛选、计数和用户可见列表一律按草稿处理。
	for _, audience := range []string{"", "all", "unknown"} {
		broken := create("svip")
		err := client.Announcement.UpdateOneID(broken.ID).
			SetTargeting(service.AnnouncementTargeting{Audience: audience}).Exec(ctx)
		require.NoError(t, err)
		got, err := repo.GetByID(ctx, broken.ID)
		require.NoError(t, err)
		require.Equal(t, "draft", got.Status)
		require.False(t, got.IsActiveAt(time.Now()))
	}
	visible, err := repo.ListActive(ctx, time.Now())
	require.NoError(t, err)
	require.Len(t, visible, 4)
	for _, item := range visible {
		require.Equal(t, "active", item.Status)
	}
	params := pagination.PaginationParams{Page: 1, PageSize: 10, SortBy: "status", SortOrder: "asc"}
	active, page, err := repo.List(ctx, params, service.AnnouncementListFilters{Status: "active"})
	require.NoError(t, err)
	require.EqualValues(t, 4, page.Total)
	require.Len(t, active, 4)
	for i, item := range []*service.Announcement{svip, legacy, standard, public} {
		require.Equal(t, item.ID, active[i].ID)
		require.Equal(t, "active", active[i].Status)
	}
	drafts, page, err := repo.List(ctx, params, service.AnnouncementListFilters{Status: "draft"})
	require.NoError(t, err)
	require.EqualValues(t, 3, page.Total)
	require.Len(t, drafts, 3)

	// 修改受众时同步切换底层状态，归档仍按原规则处理。
	svip.Targeting.Audience = "all"
	require.NoError(t, repo.Update(ctx, svip))
	public.Targeting.Audience = "standard"
	require.NoError(t, repo.Update(ctx, public))
	standard.Status = "archived"
	require.NoError(t, repo.Update(ctx, standard))
	require.ElementsMatch(t, []int64{legacy.ID, svip.ID}, legacyIDs())
	visible, err = repo.ListActive(ctx, time.Now())
	require.NoError(t, err)
	require.Len(t, visible, 3)
}
