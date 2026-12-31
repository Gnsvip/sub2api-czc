package service

import (
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/sysutil"
)

// The forwarding allowance is independent of the request-body admission
// budget. Return zero on real pressure, never round up to fit a request.
func codexForwardMiB(limit, free uint64, freeKnown bool) int64 {
	budget := uint64(64 << 30)
	if limit == 0 || !freeKnown {
		budget = 512 << 20 // Missing telemetry cannot justify a larger allowance.
	}
	if limit != 0 {
		budget = min(budget, limit/4)
	}
	if freeKnown {
		budget = min(budget, free/2)
	}
	if budget < 32<<20 {
		return 0
	}
	return int64(budget >> 20)
}

type codexBudgetCache struct {
	mu    sync.Mutex
	until time.Time
	mib   int64
}

func (c *codexBudgetCache) get(now time.Time, sample func() int64) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !now.Before(c.until) {
		c.mib = sample()
		c.until = now.Add(time.Second)
	}
	return c.mib
}

var codexBudget codexBudgetCache

// CodexAutoForwardBudgetMiB samples process constraints at most once per
// second, without holding the reservation or metrics locks during system I/O.
func CodexAutoForwardBudgetMiB() int64 {
	return codexBudget.get(time.Now(), func() int64 {
		limit := sysutil.MemoryLimitBytes()
		free, known := sysutil.MemoryHeadroomBytes()
		return codexForwardMiB(limit, free, known)
	})
}
