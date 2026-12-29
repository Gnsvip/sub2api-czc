package service

import (
	"container/list"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenAIFirstTokenTurnMovable(t *testing.T) {
	require.False(t, FirstTokenTurnMovable([]byte(`{"input":"`+strings.Repeat("x", 4<<20)+`"}`)))
	require.False(t, FirstTokenTurnMovable([]byte(`{"input":[`+strings.Repeat(`{"role":"user","content":"q"},`, 1024)+`{"role":"user","content":"last"}]}`)))
	for _, body := range []string{
		`{"input":"hello"}`,
		`{"messages":[{"role":"user","content":"question"}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]},{"type":"function_call","name":"go","call_id":"a","arguments":"{}"},{"type":"function_call_output","call_id":"a","output":"ok"}]}`,
	} {
		require.True(t, FirstTokenTurnMovable([]byte(body)), body)
	}
	for _, body := range []string{
		`{"input":"a","previous_response_id":"resp_a"}`,
		`{"input":"a","conversation":"conv_a"}`,
		`{"input":"a","input":"b"}`,
		`{"input":[{"role":"user","content":"hi"},{"type":"reasoning","encrypted_content":"cipher"}]}`,
		`{"input":[{"role":"user","content":"hi"},{"type":"function_call_output","call_id":"a","output":"x"}]}`,
		`{"input":[{"role":"user","content":"hi"},{"type":"compaction_trigger"}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,ABCD"}]}]}`,
	} {
		require.False(t, FirstTokenTurnMovable([]byte(body)), body)
	}
}

func TestOpenAIFirstTokenAffinityWindow(t *testing.T) {
	h := &firstTokenHistoryStore{entries: make(map[firstTokenScope]*list.Element)}
	scope := firstTokenScope{1}
	now := time.Now()
	require.Equal(t, 1, h.record(scope, 1, true, now))
	require.Equal(t, 1, h.record(scope, 1, true, now.Add(11*time.Minute)))
	require.Empty(t, h.snapshot(scope, now.Add(11*time.Minute)))
	require.Equal(t, 2, h.record(scope, 1, true, now.Add(12*time.Minute)))
	require.Equal(t, []int64{1}, h.snapshot(scope, now.Add(16*time.Minute)))
	require.Empty(t, h.snapshot(scope, now.Add(17*time.Minute)))
	require.Zero(t, h.record(scope, 1, false, now.Add(18*time.Minute)))
	require.Equal(t, 1, h.record(scope, 1, true, now.Add(19*time.Minute)))
}

func TestOpenAIFirstTokenAffinitySelection(t *testing.T) {
	for _, mode := range []string{"legacy", "batch", "advanced", "weighted", "near"} {
		t.Run(mode, func(t *testing.T) {
			t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			cfg := newSchedulerTestSubscriptionPriorityConfig()
			cfg.Gateway.Scheduling.LoadBatchEnabled = mode != "legacy"
			accounts := []Account{
				{ID: 49001, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, Extra: astraHealthyTestExtra(nil)},
				{ID: 49002, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 2, Extra: astraHealthyTestExtra(nil)},
			}
			if mode == "near" {
				accounts[0].Extra = astraHealthyTestExtra(nearLimitExtra(96, 0))
			}
			session, model := t.Name(), "gpt-5.1"
			key := &APIKey{ID: 12, UserID: 34}
			bind := "openai:" + session
			cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{bind: 49001}}
			s := &OpenAIGatewayService{cfg: cfg, cache: cache, accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{}),
				rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(strconv.FormatBool(mode == "advanced" || mode == "weighted"), strconv.FormatBool(mode == "weighted"))}
			request := func() context.Context {
				return WithFirstTokenAffinity(context.Background(), key, session, model, "high", true)
			}
			t.Cleanup(func() {
				RecordFirstTokenAffinity(request(), 49001, false)
				RecordFirstTokenAffinity(request(), 49002, false)
			})
			pick := func(ctx context.Context, excluded map[int64]struct{}, want int64) {
				t.Helper()
				got, _, err := s.SelectAccountWithScheduler(ctx, nil, "", session, model, excluded, OpenAIUpstreamTransportAny, false)
				if want == 0 {
					require.ErrorIs(t, err, ErrNoAvailableAccounts)
					require.Nil(t, got)
					return
				}
				require.NoError(t, err)
				require.NotNil(t, got)
				if got.ReleaseFunc != nil {
					defer got.ReleaseFunc()
				}
				require.Equal(t, want, got.Account.ID)
			}
			first := request()
			require.Equal(t, 1, RecordFirstTokenAffinity(first, 49001, true))
			require.Equal(t, 1, RecordFirstTokenAffinity(first, 49001, true))
			second := request()
			require.Equal(t, 2, RecordFirstTokenAffinity(second, 49001, true))
			pick(second, nil, 49001) // Same request retains its snapshot.
			for _, other := range []context.Context{
				WithFirstTokenAffinity(context.Background(), key, session, model, "low", true),
				WithFirstTokenAffinity(context.Background(), key, session, model, "high", false),
				WithFirstTokenAffinity(context.Background(), &APIKey{ID: 13, UserID: 34}, session, model, "high", true),
				WithFirstTokenAffinity(context.Background(), &APIKey{ID: 12, UserID: 35}, session, model, "high", true),
			} {
				require.Nil(t, firstTokenPreferredExclusions(other, nil, session, model, nil))
			}
			third := request()
			pick(third, nil, 49002)
			require.Equal(t, int64(49001), cache.sessionBindings[bind], "admission alone is not success")
			RecordFirstTokenAffinity(third, 49002, true)
			require.Equal(t, int64(49001), cache.sessionBindings[bind])
			hard := map[int64]struct{}{49002: {}}
			pick(request(), hard, 49001)
			require.Len(t, hard, 1)
			pick(request(), map[int64]struct{}{49001: {}, 49002: {}}, 0)
			next := request()
			pick(next, nil, 49002)
			RecordFirstTokenAffinity(next, 49002, false)
			require.Equal(t, int64(49002), cache.sessionBindings[bind], "successful alternative binds")
		})
	}
}

func TestOpenAIFirstTokenAffinityLateLocalTimeout(t *testing.T) {
	key := &APIKey{ID: 932, UserID: 713}
	request := func() context.Context {
		return WithFirstTokenAffinity(context.Background(), key, t.Name(), "test", "high", true)
	}
	older := context.WithValue(request(), firstTokenTurnKey{}, &firstTokenTurn{start: time.Now().Add(-time.Second)})
	require.Zero(t, RecordFirstTokenAffinity(request(), 1, false))
	require.Zero(t, RecordFirstTokenAffinity(older, 1, true))
	require.Equal(t, 1, RecordFirstTokenAffinity(request(), 1, true))
	require.Nil(t, firstTokenPreferredExclusions(request(), nil, t.Name(), "test", nil))
	require.Equal(t, 2, RecordFirstTokenAffinity(request(), 1, true))
	guardian := context.WithValue(request(), openAIGuardianParentAffinityContextKey{}, openAIGuardianParentAffinity{currentSessionHash: t.Name()})
	require.Nil(t, firstTokenPreferredExclusions(guardian, nil, t.Name(), "test", nil))
	require.NotEmpty(t, firstTokenPreferredExclusions(request(), nil, t.Name(), "test", nil))
	RecordFirstTokenAffinity(request(), 1, false)
}
