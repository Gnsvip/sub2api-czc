package repository

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestFirstTokenHandoffLeaseAndCooldown(t *testing.T) {
	const (
		session = "openai:1234567890abcdef"
		scope   = "api-key-one"
		group   = int64(42)
		a       = int64(9007199254740992)
		b       = a + 1 // Redis account comparisons must preserve all 64 bits.
	)
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewGatewayCache(client).(*gatewayCache)
	ctx := context.Background()
	acquire := func(owner string, expected int64, want bool) {
		t.Helper()
		ok, err := cache.AcquireFirstTokenHandoff(ctx, group, session, scope, owner, expected, time.Minute)
		require.NoError(t, err)
		require.Equal(t, want, ok)
	}
	commit := func(owner string, want bool) {
		t.Helper()
		ok, err := cache.CommitFirstTokenHandoff(ctx, group, session, scope, owner, a, b, time.Hour, 5*time.Minute)
		require.NoError(t, err)
		require.Equal(t, want, ok)
	}
	check := func(expected int64) {
		t.Helper()
		got, err := cache.GetSessionAccountID(ctx, group, session)
		require.NoError(t, err)
		require.Equal(t, expected, got)
	}

	acquire("missing", a, false)
	require.NoError(t, cache.SetSessionAccountID(ctx, group, session, a, time.Hour))
	acquire("stale", b, false)
	acquire("failed", a, true)
	acquire("parallel", a, false)
	check(a)
	require.NoError(t, cache.ReleaseFirstTokenHandoff(ctx, group, session, scope, "failed"))
	acquire("expired", a, true)
	mr.FastForward(time.Minute)
	acquire("winner", a, true)
	commit("expired", false)
	require.NoError(t, cache.ReleaseFirstTokenHandoff(ctx, group, session, scope, "expired"))
	check(a)
	commit("winner", true)
	check(b)
	require.NoError(t, cache.ReleaseFirstTokenHandoff(ctx, group, session, scope, "winner"))
	mr.FastForward(5*time.Minute - time.Millisecond)
	acquire("early", b, false)
	ok, err := cache.AcquireFirstTokenHandoff(ctx, group, session, "api-key-two", "independent", b, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	mr.FastForward(time.Millisecond)
	acquire("after", b, true)
	check(b)
}

func TestFirstTokenHandoffConcurrent(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewGatewayCache(client).(*gatewayCache)
	ctx := context.Background()
	const session = "openai:12ab"
	require.NoError(t, cache.SetSessionAccountID(ctx, 8, session, 1, time.Hour))

	type result struct {
		lease string
		ok    bool
		err   error
	}
	const attempts = 8
	results := make(chan result, attempts)
	for i := 0; i < attempts; i++ {
		go func(lease string) {
			ok, err := cache.AcquireFirstTokenHandoff(ctx, 8, session, "scope", lease, 1, time.Minute)
			results <- result{lease, ok, err}
		}(strconv.Itoa(i))
	}
	var winners []string
	for i := 0; i < attempts; i++ {
		got := <-results
		require.NoError(t, got.err)
		if got.ok {
			winners = append(winners, got.lease)
		}
	}
	require.Len(t, winners, 1)
	// An intervening non-latency failover always takes precedence.
	require.NoError(t, cache.SetSessionAccountID(ctx, 8, session, 3, time.Hour))
	ok, err := cache.CommitFirstTokenHandoff(ctx, 8, session, "scope", winners[0], 1, 2, time.Hour, 5*time.Minute)
	require.NoError(t, err)
	require.False(t, ok)
	got, err := cache.GetSessionAccountID(ctx, 8, session)
	require.NoError(t, err)
	require.Equal(t, int64(3), got)
	require.NoError(t, cache.ReleaseFirstTokenHandoff(ctx, 8, session, "scope", winners[0]))
	ok, err = cache.AcquireFirstTokenHandoff(ctx, 8, session, "scope", "other", 3, time.Minute)
	require.NoError(t, err)
	require.True(t, ok, "a rejected handoff must not start cooldown")
}

func TestGatewayCacheCompareAndBindSessionAccountID(t *testing.T) {
	const (
		groupID    = int64(7)
		session    = "cas-session"
		account    = int64(9401)
		other      = int64(9499)
		neither    = int64(8123)
		bindTTL    = 10 * time.Minute
		initialTTL = 2 * time.Minute
	)
	for _, tt := range []struct {
		name        string
		current     int64 // 0 = 键不存在
		replaceable []int64
		write       bool
		// refresh keeps the value and only renews the TTL.
		refresh   bool
		wantValue int64
	}{
		{name: "missing key is written", write: true, wantValue: account},
		{name: "account itself only refreshes", current: account, refresh: true, wantValue: account},
		{name: "replaceable account is replaced", current: other, replaceable: []int64{neither, other}, write: true, wantValue: account},
		{name: "third account is left alone", current: other, replaceable: []int64{neither}, wantValue: other},
		{name: "third account without replaceables is left alone", current: other, wantValue: other},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			cache := NewGatewayCache(client)
			comparable, ok := cache.(service.GatewayStickySessionCompareCache)
			require.True(t, ok, "the Redis cache must expose the compare capability")
			ctx := context.Background()
			if tt.current != 0 {
				require.NoError(t, cache.SetSessionAccountID(ctx, groupID, session, tt.current, initialTTL))
			}

			bound, err := comparable.CompareAndBindSessionAccountID(ctx, groupID, session, account, tt.replaceable, bindTTL)
			require.NoError(t, err)
			require.Equal(t, tt.write || tt.refresh, bound, "the write must be decided on the current value alone")

			got, err := cache.GetSessionAccountID(ctx, groupID, session)
			require.NoError(t, err)
			require.Equal(t, tt.wantValue, got)
			ttl := mr.TTL(buildSessionKey(groupID, session))
			if tt.write || tt.refresh {
				require.Greater(t, ttl, bindTTL-time.Minute, "a write must carry the new TTL")
				require.LessOrEqual(t, ttl, bindTTL)
				return
			}
			require.Greater(t, ttl, initialTTL-time.Minute, "a left-alone key keeps its TTL")
			require.LessOrEqual(t, ttl, initialTTL)
		})
	}
}

func TestGatewayCacheCompareAndRollbackSessionAccountID(t *testing.T) {
	const (
		groupID     = int64(7)
		session     = "rollback-session"
		tentative   = int64(9499)
		original    = int64(9401)
		concurrent  = int64(8123)
		initialTTL  = 3 * time.Minute
		fallbackTTL = 10 * time.Minute
	)
	for _, tt := range []struct {
		name      string
		current   int64 // 0 = missing
		restore   int64 // 0 = delete
		wantActed bool
		wantValue int64 // 0 = expect missing
	}{
		{name: "matching tentative restores original", current: tentative, restore: original, wantActed: true, wantValue: original},
		{name: "matching tentative deletes when restore is zero", current: tentative, restore: 0, wantActed: true, wantValue: 0},
		{name: "concurrent rebind is left untouched on restore", current: concurrent, restore: original, wantActed: false, wantValue: concurrent},
		{name: "concurrent rebind is left untouched on delete", current: concurrent, restore: 0, wantActed: false, wantValue: concurrent},
		{name: "missing key is no-op", current: 0, restore: original, wantActed: false, wantValue: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			cache := NewGatewayCache(client)
			rollbackable, ok := cache.(service.GatewayStickySessionRollbackCache)
			require.True(t, ok, "the Redis cache must expose the rollback capability")
			ctx := context.Background()
			if tt.current != 0 {
				require.NoError(t, cache.SetSessionAccountID(ctx, groupID, session, tt.current, initialTTL))
			}

			acted, err := rollbackable.CompareAndRollbackSessionAccountID(ctx, groupID, session, tentative, tt.restore, fallbackTTL)
			require.NoError(t, err)
			require.Equal(t, tt.wantActed, acted)

			got, err := cache.GetSessionAccountID(ctx, groupID, session)
			if tt.wantValue == 0 {
				require.ErrorIs(t, err, service.ErrStickySessionNotFound)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantValue, got)
			ttl := mr.TTL(buildSessionKey(groupID, session))
			require.Greater(t, ttl, initialTTL-time.Minute, "restored or untouched key preserves remaining TTL")
			require.LessOrEqual(t, ttl, initialTTL)
		})
	}

	t.Run("restoring a persisted key without TTL applies fallbackTTL", func(t *testing.T) {
		mr := miniredis.RunT(t)
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		cache := NewGatewayCache(client)
		rollbackable, ok := cache.(service.GatewayStickySessionRollbackCache)
		require.True(t, ok)
		ctx := context.Background()
		key := buildSessionKey(groupID, session)
		require.NoError(t, mr.Set(key, "9499"))

		acted, err := rollbackable.CompareAndRollbackSessionAccountID(ctx, groupID, session, tentative, original, fallbackTTL)
		require.NoError(t, err)
		require.True(t, acted)

		got, err := cache.GetSessionAccountID(ctx, groupID, session)
		require.NoError(t, err)
		require.Equal(t, original, got)
		ttl := mr.TTL(key)
		require.Greater(t, ttl, fallbackTTL-time.Minute)
		require.LessOrEqual(t, ttl, fallbackTTL)
	})
}
