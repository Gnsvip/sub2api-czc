package middleware

import (
	"context"
	"sync/atomic"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
)

// Bound parallel recovery work even on large hosts and with very low custom
// thresholds. The byte budget usually binds first on smaller machines.
const codexMaxRecoveries = 8

// Protected by codexAdmission.mu. Recovery starts before JSON classification
// and ends when the handler returns or a turn is reduced to ordinary size.
// It does not replace the body allocator or the forwarding reservation.
type codexRecoveryCapacity struct {
	active  int
	usedMiB int64
}

type codexRecoveryLease struct {
	owner *codexAdmission
	// Zero before admission, negative after release. Unchanged chunks
	// need no budget sample or admission lock.
	chargeMiB atomic.Int64
}

// Known-length uploads can be admitted before allocating a request body.
// Chunked or encoded uploads may need to grow as more data arrives.
func (a *codexAdmission) tryRecovery(ctx context.Context, maxBodyBytes int64) *codexRecoveryLease {
	l := &codexRecoveryLease{owner: a}
	if !l.grow(ctx, maxBodyBytes) {
		return nil
	}
	return l
}

func (l *codexRecoveryLease) grow(ctx context.Context, n int64) bool {
	if l == nil || ctx.Err() != nil || n <= 0 || n > httputil.MaxExplicitDecodedBodySize {
		return false
	}
	// Charge one rounded MiB per started MiB for each of the read chunks
	// and assembled body. The independent 4x forwarding gate still applies.
	charge := 2 * (1 + ((n - 1) >> 20))
	if l.chargeMiB.Load() >= charge {
		return true
	}
	a := l.owner
	budget := a.autoBudgetMiB()
	a.mu.Lock()
	defer a.mu.Unlock()
	held := l.chargeMiB.Load()
	if held < 0 || ctx.Err() != nil {
		return false
	}
	if held >= charge {
		return true
	}
	r := &a.recovery
	// A smaller live budget stops new admissions without revoking owners
	// that may still be reading data or waiting for an upstream response.
	if (held == 0 && r.active >= codexMaxRecoveries) || budget < r.usedMiB+charge-held {
		return false
	}
	if held == 0 {
		r.active++
	}
	r.usedMiB += charge - held
	l.chargeMiB.Store(charge)
	return true
}

// The request's deferred cleanup also covers canceled reads and handler
// failures. An early release and that cleanup can safely share one lease.
func (l *codexRecoveryLease) release() {
	if l == nil {
		return
	}
	a := l.owner
	a.mu.Lock()
	defer a.mu.Unlock()
	held := l.chargeMiB.Swap(-1)
	if held <= 0 {
		return
	}
	a.recovery.active--
	a.recovery.usedMiB -= held
}
