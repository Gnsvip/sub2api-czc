package middleware

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"go.uber.org/zap"
)

// Wait only before submitting to the handler. The original ingress reservation
// stays charged. Limit both the number and decoded bytes held by waiting clients.
const (
	codexForwardMaxWait         = 2 * time.Second
	codexForwardMaxWaiting      = 8
	codexForwardMaxWaitingBytes = 128 << 20
)

// All fields are protected by codexAdmission.mu, shared across groups and aliases.
// The signal carries no grant. Every waiter must pass both live limits again.
type codexForwardQueue struct {
	users   map[int64]struct{}
	bytes   int64
	changed chan struct{}
}

func (q *codexForwardQueue) notify() {
	if q.changed != nil {
		close(q.changed)
		q.changed = nil
	}
}

type codexForwardDecision struct {
	admitted, canceled, userBusy bool
	budget, held, userHeld       int64
	reason                       string
}

func (d codexForwardDecision) logRejection(ctx context.Context, charge int64) {
	scope := "instance"
	if d.userBusy {
		scope = "user"
	}
	logger.FromContext(ctx).Info("codex.forward_busy",
		zap.String("scope", scope), zap.String("reason", d.reason),
		zap.Int64("budget_bytes", d.budget), zap.Int64("reserved_bytes", d.held),
		zap.Int64("user_reserved_bytes", d.userHeld), zap.Int64("requested_bytes", charge))
}

func (a *codexAdmission) admitForward(ctx context.Context, user, charge, budget int64, auto bool, waitBytes int64) (d codexForwardDecision) {
	if ctx.Err() != nil {
		d.canceled = true
		return
	}
	if ok, _ := a.reserveForward(user, charge, budget, auto); ok {
		d.admitted = true
		return
	}

	q := &a.forwardQueue
	var timer *time.Timer
	var refresh <-chan time.Time
	var deadline time.Time
	var outcome service.CodexForwardQueueEvent
	// Recheck under the same lock used to subscribe, so a release between
	// the first attempt and enqueue cannot strand a waiter.
	a.mu.Lock()
	defer func() {
		if timer != nil {
			timer.Stop()
			delete(q.users, user)
			q.bytes -= waitBytes
			service.RecordCodexForwardQueue(outcome)
		}
		a.mu.Unlock()
	}()
	for {
		if ctx.Err() != nil {
			d.canceled = true
			outcome = service.CodexForwardCanceled
			return
		}
		// At expiry, report the last failed check as a consistent snapshot.
		// A release or budget sample after the deadline cannot grant a slot.
		if timer != nil && !time.Now().Before(deadline) {
			d.reason = "timeout"
			outcome = service.CodexForwardExpired
			return
		}
		d.budget, d.held, d.userHeld = budget, a.forwardBytes, a.forwardByUser[user]
		d.admitted, d.userBusy = a.reserveForwardLocked(user, charge, budget, auto)
		if d.admitted {
			outcome = service.CodexForwardGranted
			return
		}
		if timer == nil {
			if charge > budget || waitBytes <= 0 {
				d.reason = "no_wait"
				return
			}
			_, waiting := q.users[user]
			if waiting || len(q.users) >= codexForwardMaxWaiting || waitBytes > min(budget/8, int64(codexForwardMaxWaitingBytes))-q.bytes {
				d.reason = "queue_full"
				service.RecordCodexForwardQueue(service.CodexForwardQueueFull)
				return
			}
			if q.users == nil {
				q.users = make(map[int64]struct{})
			}
			q.users[user] = struct{}{}
			q.bytes += waitBytes
			service.RecordCodexForwardQueue(service.CodexForwardQueued)
			deadline = time.Now().Add(codexForwardMaxWait)
			timer = time.NewTimer(time.Until(deadline))
			if auto {
				// Allow recovery from a temporary dip without a stream ending.
				// The automatic allowance itself is cached for one second.
				refresh = time.After(time.Second)
			}
		}
		if q.changed == nil {
			q.changed = make(chan struct{})
		}
		changed := q.changed
		a.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-timer.C:
		case <-changed:
		case <-refresh:
			refresh = nil
		}
		if auto && ctx.Err() == nil && time.Now().Before(deadline) {
			budget = a.autoBudgetMiB() << 20
		}
		a.mu.Lock()
	}
}
