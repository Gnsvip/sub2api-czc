package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

type announcementRepoStub struct {
	item *Announcement
}

func (s *announcementRepoStub) Create(_ context.Context, a *Announcement) error {
	s.item = a
	return nil
}

func (s *announcementRepoStub) GetByID(_ context.Context, _ int64) (*Announcement, error) {
	if s.item == nil {
		return nil, ErrAnnouncementNotFound
	}
	return s.item, nil
}

func (s *announcementRepoStub) Update(_ context.Context, a *Announcement) error {
	s.item = a
	return nil
}

func (*announcementRepoStub) Delete(context.Context, int64) error {
	return nil
}

func (*announcementRepoStub) List(context.Context, pagination.PaginationParams, AnnouncementListFilters) ([]Announcement, *pagination.PaginationResult, error) {
	return nil, nil, nil
}

func (s *announcementRepoStub) ListActive(context.Context, time.Time) ([]Announcement, error) {
	if s.item != nil {
		return []Announcement{*s.item}, nil
	}
	return nil, nil
}

type announcementUserStub struct {
	UserRepository
	user User
}

func (s *announcementUserStub) GetByID(context.Context, int64) (*User, error) {
	return &s.user, nil
}

func (s *announcementUserStub) ListWithFilters(context.Context, pagination.PaginationParams, UserListFilters) ([]User, *pagination.PaginationResult, error) {
	return []User{s.user}, nil, nil
}

type announcementSubStub struct{ UserSubscriptionRepository }

func (*announcementSubStub) ListActiveByUserID(context.Context, int64) ([]UserSubscription, error) {
	return nil, nil
}

type announcementReadStub struct {
	AnnouncementReadRepository
	marked bool
}

func (*announcementReadStub) GetReadMapByUser(context.Context, int64, []int64) (map[int64]time.Time, error) {
	return nil, nil
}

func (*announcementReadStub) GetReadMapByUsers(context.Context, int64, []int64) (map[int64]time.Time, error) {
	return nil, nil
}

func (s *announcementReadStub) MarkRead(context.Context, int64, int64, time.Time) error {
	s.marked = true
	return nil
}

func TestAnnouncementServiceAudienceUsesCurrentVIP(t *testing.T) {
	ctx := context.Background()
	repo := &announcementRepoStub{item: &Announcement{
		ID: 42, Status: AnnouncementStatusActive, NotifyMode: AnnouncementNotifyModePopup,
		Targeting: AnnouncementTargeting{Audience: "svip"},
	}}
	users := &announcementUserStub{user: User{ID: 7, Balance: 10000}}
	reads := &announcementReadStub{}
	svc := NewAnnouncementService(repo, reads, users, &announcementSubStub{})
	for _, vip := range []bool{false, true, false} {
		users.user.IsVIP = vip
		for _, unreadOnly := range []bool{false, true} {
			items, err := svc.ListForUser(ctx, 7, unreadOnly)
			require.NoError(t, err)
			require.Equal(t, vip, len(items) == 1)
		}
		rows, _, err := svc.ListUserReadStatus(ctx, 42, pagination.PaginationParams{}, "")
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, vip, rows[0].Eligible)

		reads.marked = false
		err = svc.MarkRead(ctx, 7, 42)
		if vip {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, ErrAnnouncementNotFound)
		}
		require.Equal(t, vip, reads.marked)
	}
}

func TestAnnouncementServiceLegacyEditPreservesAudience(t *testing.T) {
	repo := &announcementRepoStub{item: &Announcement{
		ID: 42, Targeting: AnnouncementTargeting{Audience: "svip"},
	}}
	svc := NewAnnouncementService(repo, nil, nil, nil)
	input := &UpdateAnnouncementInput{Targeting: &AnnouncementTargeting{}}
	updated, err := svc.Update(context.Background(), 42, input)
	require.NoError(t, err)
	require.Equal(t, "svip", updated.Targeting.Audience)
	input.Targeting.Audience = "all"
	updated, err = svc.Update(context.Background(), 42, input)
	require.NoError(t, err)
	require.Equal(t, "all", updated.Targeting.Audience)
}

func TestAnnouncementServiceCreateRejectsEqualStartEndTimes(t *testing.T) {
	repo := &announcementRepoStub{}
	svc := NewAnnouncementService(repo, nil, nil, nil)
	now := time.Unix(1776790020, 0)

	_, err := svc.Create(context.Background(), &CreateAnnouncementInput{
		Title:      "公告",
		Content:    "内容",
		Status:     AnnouncementStatusActive,
		NotifyMode: AnnouncementNotifyModePopup,
		StartsAt:   &now,
		EndsAt:     &now,
	})
	require.ErrorIs(t, err, ErrAnnouncementInvalidSchedule)
}

func TestAnnouncementServiceUpdateRejectsEqualStartEndTimes(t *testing.T) {
	repo := &announcementRepoStub{
		item: &Announcement{
			ID:         1,
			Title:      "公告",
			Content:    "内容",
			Status:     AnnouncementStatusActive,
			NotifyMode: AnnouncementNotifyModePopup,
		},
	}
	svc := NewAnnouncementService(repo, nil, nil, nil)
	now := time.Unix(1776790020, 0)
	startsAt := &now
	endsAt := &now

	_, err := svc.Update(context.Background(), 1, &UpdateAnnouncementInput{
		StartsAt: &startsAt,
		EndsAt:   &endsAt,
	})
	require.ErrorIs(t, err, ErrAnnouncementInvalidSchedule)
}
