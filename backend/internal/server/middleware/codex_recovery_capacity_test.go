//go:build unit

package middleware

import (
	"context"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

func TestCodexLongSessionRecoveryLiveBudget(t *testing.T) {
	const mib = 1 << 20
	ctx := context.Background()
	a := newCodexAdmission()
	budget := int64(1936)
	a.autoBudgetMiB = func() int64 { return budget }

	// A slow 99.4 MiB upload must leave room for a second recovery.
	slow := a.tryRecovery(ctx, 994*mib/10)
	require.NotNil(t, slow)
	second := a.tryRecovery(ctx, 128*mib)
	require.NotNil(t, second)
	budget = 968 // 2 * (100 + 128 + 256)
	third := a.tryRecovery(ctx, 256*mib)
	require.NotNil(t, third)
	require.Nil(t, a.tryRecovery(ctx, mib))
	third.release()

	// Capacity can contract below the amount already held. No active
	// reservation is reclaimed, and releasing one cannot erase another.
	budget = 256
	require.Nil(t, a.tryRecovery(ctx, mib))
	slow.release()
	slow.release()
	require.Nil(t, a.tryRecovery(ctx, 1))
	second.release()
	require.Nil(t, a.tryRecovery(ctx, 128*mib+1))
	exact := a.tryRecovery(ctx, 128*mib)
	require.NotNil(t, exact)
	exact.release()

	budget = 0
	require.Nil(t, a.tryRecovery(ctx, 1))
	budget = 1
	require.Nil(t, a.tryRecovery(ctx, 1))
	budget = 2
	small := a.tryRecovery(ctx, 1)
	require.NotNil(t, small)
	require.Nil(t, a.tryRecovery(ctx, 1))
	small.release()
	require.Zero(t, a.recovery)
}

func TestCodexLongSessionRecoveryGrowth(t *testing.T) {
	ctx := context.Background()
	a := newCodexAdmission()
	budget := int64(256)
	var probes int
	a.autoBudgetMiB = func() int64 {
		probes++
		return budget
	}
	lease := a.tryRecovery(ctx, 96<<20+1)
	require.NotNil(t, lease)
	// A decoder may count from zero again. Never shrink a reservation
	// while the original wire buffer may still exist.
	require.True(t, lease.grow(ctx, 1))
	require.True(t, lease.grow(ctx, 97<<20))
	require.Equal(t, 1, probes)
	require.True(t, lease.grow(ctx, 128<<20))
	require.False(t, lease.grow(ctx, 128<<20+1))
	require.Nil(t, a.tryRecovery(ctx, 1))
	budget = 512
	require.True(t, lease.grow(ctx, 256<<20))
	require.False(t, lease.grow(ctx, 256<<20+1))
	require.Equal(t, codexRecoveryCapacity{active: 1, usedMiB: 512}, a.recovery)
	lease.release()
	require.False(t, lease.grow(ctx, 1))
	require.Zero(t, a.recovery)
}

func TestCodexLongSessionRecoveryCanceledRead(t *testing.T) {
	a := newCodexAdmission()
	a.autoBudgetMiB = func() int64 { return 256 }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.Nil(t, a.tryRecovery(ctx, 0))
	require.Nil(t, a.tryRecovery(ctx, -1))
	require.Nil(t, a.tryRecovery(ctx, httputil.MaxExplicitDecodedBodySize+1))
	func() {
		lease := a.tryRecovery(ctx, 128<<20)
		require.NotNil(t, lease)
		defer lease.release()
		cancel()
		require.False(t, lease.grow(ctx, 1))
		// Cancellation alone cannot make the request's memory reusable
		// before the body reader and handler unwind.
		require.Nil(t, a.tryRecovery(context.Background(), 128<<20))
	}()
	canceled := a.tryRecovery(ctx, 128<<20)
	require.Nil(t, canceled)
	canceled.release()
	next := a.tryRecovery(context.Background(), 128<<20)
	require.NotNil(t, next)
	next.release()
	require.Zero(t, a.recovery)
}

func TestCodexLongSessionRecoveryConcurrent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		budget int64
		want   int
	}{
		{"memory", 968, 4},
		{"parallelism", 64 << 10, codexMaxRecoveries},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newCodexAdmission()
			a.autoBudgetMiB = func() int64 { return tc.budget }
			var leases [32]*codexRecoveryLease
			var wg sync.WaitGroup
			for i := range leases {
				wg.Add(1)
				go func() {
					defer wg.Done()
					leases[i] = a.tryRecovery(context.Background(), 100<<20)
				}()
			}
			wg.Wait()
			admitted := 0
			for _, lease := range leases {
				if lease != nil {
					admitted++
					wg.Add(1)
					go func() {
						defer wg.Done()
						lease.release()
					}()
				}
			}
			wg.Wait()
			require.Equal(t, tc.want, admitted)
			require.Zero(t, a.recovery)
		})
	}
}
