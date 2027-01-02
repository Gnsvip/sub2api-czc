package service

import (
	"sync/atomic"

	"github.com/Wei-Shaw/sub2api/internal/pkg/sysutil"
)

const (
	DefaultContentModerationPendingBodyBudgetBytes int64 = 1 << 30
	minContentModerationBudgetMiB                        = 128
	maxContentModerationBudgetMiB                        = 8192
)

func detectContentModerationBudget() (autoMiB, limitMiB int64) {
	return contentModerationBudgetForMemory(sysutil.MemoryLimitBytes())
}

func contentModerationBudgetForMemory(memoryBytes uint64) (autoMiB, limitMiB int64) {
	if memoryBytes == 0 {
		const fallback = DefaultContentModerationPendingBodyBudgetBytes >> 20
		return fallback, fallback
	}

	// A zero budget would restore the 1 GiB default in TryReserve. The manual
	// input minimum must not inflate the budget on small cgroups.
	memoryMiB := int64(memoryBytes >> 20)
	limitMiB = min(max(memoryMiB/4, 1), maxContentModerationBudgetMiB)
	autoMiB = min(max(memoryMiB/8, 1), 4096)

	// Allow for reserved memory on nominal 8/16/32 GiB hosts. Only round up
	// when already within 1/16 of the next 256 MiB boundary.
	const step = 256
	rounded := (autoMiB + step - 1) / step * step
	if rounded-autoMiB <= rounded/16 {
		autoMiB = rounded
	}
	return min(autoMiB, limitMiB), limitMiB
}

// The configured value can be shared across nodes. Apply the local ceiling
// without overwriting the administrator's choice on larger nodes.
func effectiveContentModerationBudgetMiB(manualMiB, autoMiB, limitMiB int64) int64 {
	if manualMiB < minContentModerationBudgetMiB || manualMiB > maxContentModerationBudgetMiB {
		return min(autoMiB, limitMiB)
	}
	return min(manualMiB, limitMiB)
}

type ContentModerationPendingBodyBudget struct {
	inUse      atomic.Int64
	maxSeen    atomic.Int64
	rejections atomic.Int64
}

type ContentModerationPendingReservation struct {
	budget *ContentModerationPendingBodyBudget
	bytes  int64
	refs   atomic.Int64
}

func NewContentModerationPendingBodyBudget() *ContentModerationPendingBodyBudget {
	return &ContentModerationPendingBodyBudget{}
}

func (b *ContentModerationPendingBodyBudget) TryReserve(bytes, limit int64) (*ContentModerationPendingReservation, bool) {
	if b == nil {
		return nil, true
	}
	if bytes < 0 {
		bytes = 0
	}
	if limit <= 0 {
		limit = DefaultContentModerationPendingBodyBudgetBytes
	}
	for {
		current := b.inUse.Load()
		if bytes > limit-current {
			b.rejections.Add(1)
			return nil, false
		}
		if b.inUse.CompareAndSwap(current, current+bytes) {
			updateAtomicMaximum(&b.maxSeen, current+bytes)
			reservation := &ContentModerationPendingReservation{budget: b, bytes: bytes}
			reservation.refs.Store(1)
			return reservation, true
		}
	}
}

func (r *ContentModerationPendingReservation) Retain() bool {
	if r == nil {
		return false
	}
	for {
		refs := r.refs.Load()
		if refs <= 0 {
			return false
		}
		if r.refs.CompareAndSwap(refs, refs+1) {
			return true
		}
	}
}

func (r *ContentModerationPendingReservation) Release() {
	if r == nil {
		return
	}
	refs := r.refs.Add(-1)
	if refs == 0 && r.budget != nil {
		r.budget.inUse.Add(-r.bytes)
	}
}

func (b *ContentModerationPendingBodyBudget) InUse() int64 {
	if b == nil {
		return 0
	}
	return b.inUse.Load()
}

func (b *ContentModerationPendingBodyBudget) MaxSeen() int64 {
	if b == nil {
		return 0
	}
	return b.maxSeen.Load()
}

func (b *ContentModerationPendingBodyBudget) Rejections() int64 {
	if b == nil {
		return 0
	}
	return b.rejections.Load()
}

func updateAtomicMaximum(target *atomic.Int64, value int64) {
	for {
		current := target.Load()
		if value <= current || target.CompareAndSwap(current, value) {
			return
		}
	}
}
