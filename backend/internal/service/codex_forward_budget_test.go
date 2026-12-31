//go:build unit

package service

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCodexLongSessionAutoBudget(t *testing.T) {
	for _, tc := range []struct {
		name        string
		limit, free uint64
		known       bool
		want        int64
	}{
		{"small instance", 8 << 30, 5 << 30, true, 2048},
		{"larger instance", 24 << 30, 18 << 30, true, 6144},
		{"pressure", 24 << 30, 201 << 20, true, 100},
		{"no minimum floor", 8 << 30, (64 << 20) - 1, true, 0},
		{"exact minimum", 128 << 20, 64 << 20, true, 32},
		{"exhausted", 8 << 30, 0, true, 0},
		{"missing both", 0, 0, false, 512},
		{"missing free", 1 << 30, 0, false, 256},
		{"missing limit", 0, 128 << 20, true, 64},
		{"ceiling", math.MaxUint64, math.MaxUint64, true, 65536},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, codexForwardMiB(tc.limit, tc.free, tc.known))
		})
	}
}

func TestCodexLongSessionAutoBudgetRefresh(t *testing.T) {
	var cache codexBudgetCache
	now := time.Now()
	calls := 0
	sample := func() int64 {
		calls++
		return int64(calls-1) * 1024
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if cache.get(now, sample) != 0 {
				t.Error("an exhausted budget was not cached")
			}
		}()
	}
	wg.Wait()
	require.Zero(t, cache.get(now.Add(time.Second-time.Nanosecond), sample))
	require.Equal(t, int64(1024), cache.get(now.Add(time.Second), sample))
	require.Equal(t, 2, calls)
}
