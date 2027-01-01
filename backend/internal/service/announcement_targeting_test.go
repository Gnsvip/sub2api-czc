package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAnnouncementTargeting_Matches_EmptyMatchesAll(t *testing.T) {
	var targeting AnnouncementTargeting
	require.True(t, targeting.Matches(0, nil, false))
	require.True(t, targeting.Matches(123.45, map[int64]struct{}{1: {}}, true))
}

func TestAnnouncementTargeting_Audience(t *testing.T) {
	for _, tc := range []struct {
		audience string
		standard bool
		svip     bool
	}{
		{"all", true, true},
		{"standard", true, false},
		{"svip", false, true},
	} {
		t.Run(tc.audience, func(t *testing.T) {
			targeting, err := (AnnouncementTargeting{Audience: tc.audience}).NormalizeAndValidate()
			require.NoError(t, err)
			require.Equal(t, tc.audience, targeting.Audience)
			require.Equal(t, tc.standard, targeting.Matches(10000, nil, false))
			require.Equal(t, tc.svip, targeting.Matches(0, nil, true))
		})
	}
	unknown := AnnouncementTargeting{Audience: "unknown"}
	_, err := unknown.NormalizeAndValidate()
	require.ErrorIs(t, err, ErrAnnouncementInvalidTarget)
	require.False(t, unknown.Matches(10, nil, false))
	require.False(t, unknown.Matches(10, nil, true))
}

func TestAnnouncementTargeting_NormalizeAndValidate_RejectsEmptyGroup(t *testing.T) {
	targeting := AnnouncementTargeting{
		AnyOf: []AnnouncementConditionGroup{
			{AllOf: nil},
		},
	}
	_, err := targeting.NormalizeAndValidate()
	require.Error(t, err)
	require.ErrorIs(t, err, ErrAnnouncementInvalidTarget)
}

func TestAnnouncementTargeting_NormalizeAndValidate_RejectsInvalidCondition(t *testing.T) {
	targeting := AnnouncementTargeting{
		AnyOf: []AnnouncementConditionGroup{
			{
				AllOf: []AnnouncementCondition{
					{Type: "balance", Operator: "between", Value: 10},
				},
			},
		},
	}
	_, err := targeting.NormalizeAndValidate()
	require.Error(t, err)
	require.ErrorIs(t, err, ErrAnnouncementInvalidTarget)
}

func TestAnnouncementTargeting_Matches_AndOrSemantics(t *testing.T) {
	targeting := AnnouncementTargeting{
		AnyOf: []AnnouncementConditionGroup{
			{
				AllOf: []AnnouncementCondition{
					{Type: AnnouncementConditionTypeBalance, Operator: AnnouncementOperatorGTE, Value: 100},
					{Type: AnnouncementConditionTypeSubscription, Operator: AnnouncementOperatorIn, GroupIDs: []int64{10}},
				},
			},
			{
				AllOf: []AnnouncementCondition{
					{Type: AnnouncementConditionTypeBalance, Operator: AnnouncementOperatorLT, Value: 5},
				},
			},
		},
	}

	// 命中第 2 组（balance < 5）
	require.True(t, targeting.Matches(4.99, nil, false))
	require.False(t, targeting.Matches(5, nil, false))

	// 命中第 1 组（balance >= 100 AND 订阅 in [10]）
	subs := map[int64]struct{}{10: {}}
	require.False(t, targeting.Matches(100, map[int64]struct{}{}, false))
	require.False(t, targeting.Matches(99.9, subs, false))
	require.True(t, targeting.Matches(100, subs, false))

	// 任一条件组命中也不能绕过用户类型，SVIP 仍需满足条件组。
	targeting.Audience = "svip"
	require.False(t, targeting.Matches(4.99, nil, false))
	require.False(t, targeting.Matches(100, subs, false))
	require.False(t, targeting.Matches(99.9, subs, true))
	require.True(t, targeting.Matches(100, subs, true))
	require.True(t, targeting.Matches(4.99, nil, true))
}
