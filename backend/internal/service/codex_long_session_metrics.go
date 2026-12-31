package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"net/http"
)

// Process-local, bounded cardinality. Keys below are constants, never derived
// from request bodies, credentials, user IDs or upstream error strings.
var codexTotals = struct {
	sync.Mutex
	counters map[string]int64
	failures map[string]int64
}{counters: map[string]int64{}, failures: map[string]int64{}}

var codexForwardInFlight atomic.Int64

// AddCodexForwardInFlight tracks reserved bytes, not measured RSS.
func AddCodexForwardInFlight(delta int64) {
	codexForwardInFlight.Add(delta)
}

// Queue counters change at admission, not when a potentially long SSE ends.
type CodexForwardQueueEvent uint8

const (
	CodexForwardQueued CodexForwardQueueEvent = iota
	CodexForwardGranted
	CodexForwardExpired
	CodexForwardCanceled
	CodexForwardQueueFull
)

func RecordCodexForwardQueue(event CodexForwardQueueEvent) {
	codexTotals.Lock()
	defer codexTotals.Unlock()
	m := codexTotals.counters
	switch event {
	case CodexForwardQueued:
		m["forward_waited"]++
		m["forward_queue_depth"]++
	case CodexForwardGranted:
		m["forward_admitted_after_wait"]++
		m["forward_queue_depth"]--
	case CodexForwardExpired:
		m["forward_wait_timeout"]++
		m["forward_queue_depth"]--
	case CodexForwardCanceled:
		m["forward_wait_canceled"]++
		m["forward_queue_depth"]--
	case CodexForwardQueueFull:
		m["forward_queue_full"]++
	}
}

func CodexLongSessionMetrics() map[string]any {
	autoMiB := CodexAutoForwardBudgetMiB()
	codexTotals.Lock()
	defer codexTotals.Unlock()
	result := make(map[string]any)
	result["forward_auto_mib"] = autoMiB
	inflight := codexForwardInFlight.Load()
	result["forward_inflight_bytes"] = inflight
	available := (autoMiB << 20) - inflight
	if available < 0 {
		available = 0
	}
	result["forward_available_bytes"] = available
	result["forward_global_busy"] = codexTotals.counters["forward_busy"] - codexTotals.counters["forward_user_busy"]
	for _, name := range []string{"forward_queue_depth", "forward_waited", "forward_admitted_after_wait", "forward_wait_timeout", "forward_queue_full", "forward_wait_canceled"} {
		result[name] = codexTotals.counters[name]
	}
	for _, name := range []string{"recovery_admitted", "recovery_busy", "early_413"} {
		result[name] = codexTotals.counters[name]
	}
	result["forward_user_busy"] = codexTotals.counters["forward_user_busy"]
	for _, name := range []string{"requests", "large_requests", "soft_candidates", "soft_hints", "rejected_413", "upstream_413", "duplicates", "busy", "raw_bytes", "decoded_bytes", "history_image_bytes", "forwarded_bytes", "transfer_before_bytes", "transfer_saved_bytes", "transfer_compressed", "transfer_415", "delta_hit", "delta_skip", "delta_fallback", "delta_failed", "delta_saved_bytes", "compact_attempts", "compact_success", "compact_failed", "compact_before_bytes", "compact_after_bytes", "compact_pairs", "ws_message_bytes", "ws_rejected", "history_images_reduced", "history_images_saved_bytes", "forward_busy", "forward_too_large"} {
		result[name] = codexTotals.counters[name]
	}
	for _, stage := range []string{"read", "decode", "queue", "upload", "first", "compress"} {
		n := codexTotals.counters[stage+"_samples"]
		var ms float64
		if n > 0 {
			ms = float64(codexTotals.counters[stage+"_us"]) / float64(n) / 1000
		}
		result["avg_"+stage+"_ms"] = ms
		result[stage+"_samples"] = n
	}
	failures := map[string]int64{}
	for k, v := range codexTotals.failures {
		failures[k] = v
	}
	result["failures"] = failures
	return result
}

func codexDuration(m map[string]int64, key string, d time.Duration) {
	if d > 0 {
		m[key+"_samples"]++
		m[key+"_us"] += d.Microseconds()
	}
}

func RecordCodexTransfer(ctx context.Context, encoding string, before, after int64, duration time.Duration) {
	if !CodexLongSessionObserved(ctx) || before < 0 || after < 0 {
		return
	}
	codexTotals.Lock()
	defer codexTotals.Unlock()
	m := codexTotals.counters
	m["forwarded_bytes"] += after
	if encoding == "ws" {
		return
	}
	m["transfer_before_bytes"] += before
	if encoding == "gzip" || encoding == "zstd" {
		m["transfer_compressed"]++
		if before > after {
			m["transfer_saved_bytes"] += before - after
		}
	}
	codexDuration(m, "compress", duration)
}

func RecordCodexUpload(ctx context.Context, elapsed time.Duration) {
	if !CodexLongSessionObserved(ctx) {
		return
	}
	codexTotals.Lock()
	codexDuration(codexTotals.counters, "upload", elapsed)
	codexTotals.Unlock()
}

func RecordCodexTransferRejected(ctx context.Context) {
	if !CodexLongSessionObserved(ctx) {
		return
	}
	codexTotals.Lock()
	codexTotals.counters["transfer_415"]++
	codexTotals.Unlock()
}

func RecordCodexDelta(ctx context.Context, outcome string, before, after int64) {
	if !CodexLongSessionObserved(ctx) {
		return
	}
	switch outcome {
	case "hit", "skip", "fallback", "failed":
	default:
		return
	}
	codexTotals.Lock()
	defer codexTotals.Unlock()
	m := codexTotals.counters
	m["delta_"+outcome]++
	if outcome == "hit" && before > after && after > 0 {
		m["delta_saved_bytes"] += before - after
	}
}

type CodexIngressSample struct {
	ImagesReduced, ImageSavings                                               int64
	ForwardBusy, ForwardUserBusy, ForwardTooLarge                             bool
	RecoveryAdmitted, RecoveryBusy, EarlyTooLarge                             bool
	Raw, Decoded, HistoryImages                                               int64
	Read, Decode                                                              time.Duration
	Large, Soft, Hint, Duplicate, Busy, Rejected, WebSocket, Compact, Success bool
	Previous                                                                  int64
}

func (s CodexIngressSample) Record(c *gin.Context) {
	codexTotals.Lock()
	defer codexTotals.Unlock()
	m := codexTotals.counters
	m["requests"]++
	m["history_images_reduced"] += s.ImagesReduced
	m["history_images_saved_bytes"] += s.ImageSavings
	if s.ForwardBusy {
		m["forward_busy"]++
		if s.ForwardUserBusy {
			m["forward_user_busy"]++
		}
	}
	if s.ForwardTooLarge {
		m["forward_too_large"]++
	}
	// Admission may happen before the body identifies a compaction request.
	if s.RecoveryAdmitted {
		m["recovery_admitted"]++
	}
	if s.RecoveryBusy {
		m["recovery_busy"]++
	}
	if s.EarlyTooLarge {
		m["early_413"]++
	}
	if s.WebSocket {
		m["ws_message_bytes"] += s.Decoded
	} else {
		m["raw_bytes"] += s.Raw
		m["decoded_bytes"] += s.Decoded
		codexDuration(m, "read", s.Read)
		codexDuration(m, "decode", s.Decode)
		if c != nil {
			if _, first, ok := OpenAIResponseAccessTiming(c); ok {
				codexDuration(m, "first", first)
			}
			if v, _ := c.Get(openAISlowTimingKey); v != nil {
				if t, ok := v.(*OpenAISlowTiming); ok && t != nil {
					var queue time.Duration
					if t.userSlotAt > t.routingAt && t.routingAt > 0 {
						queue = t.userSlotAt - t.routingAt
					}
					if t.accountSlotAt > t.accountWaitAt && t.accountWaitAt > 0 {
						queue += t.accountSlotAt - t.accountWaitAt
					}
					codexDuration(m, "queue", queue)
					for _, a := range t.attempts {
						if a != nil {
							if got, written := a.connection.Load(), a.written.Load(); got > 0 && written > got {
								codexDuration(m, "upload", time.Duration(written-got))
							}
						}
					}
				}
			}
		}
	}
	if s.Large {
		m["large_requests"]++
	}
	if s.Soft {
		m["soft_candidates"]++
	}
	if s.Hint {
		m["soft_hints"]++
	}
	if s.Duplicate {
		m["duplicates"]++
	}
	if s.Busy {
		m["busy"]++
	}
	if s.Rejected {
		if s.WebSocket {
			m["ws_rejected"]++
		} else {
			m["rejected_413"]++
		}
	}
	m["history_image_bytes"] += s.HistoryImages
	if s.Previous > 0 {
		m["compact_pairs"]++
		m["compact_before_bytes"] += s.Previous
		m["compact_after_bytes"] += s.Decoded
	}
	if s.Compact {
		m["compact_attempts"]++
		if s.Success {
			m["compact_success"]++
		} else {
			m["compact_failed"]++
			reason := "incomplete"
			switch {
			case s.Busy:
				reason = "busy"
			case s.Rejected:
				reason = "too_large"
			case s.Duplicate:
				reason = "duplicate"
			case c != nil && c.Request.Context().Err() != nil:
				reason = "canceled"
			case c != nil && c.Writer.Status() == 413:
				reason = "upstream_413"
			case c != nil && c.Writer.Status() >= 500:
				reason = "gateway"
			case c != nil && c.Writer.Status() >= 400:
				reason = "rejected"
			}
			codexTotals.failures[reason]++
		}
	}
}

// A completed HTTP response and a successful downstream write are separate
// facts. In particular an SSE error after a heartbeat still has status 200.
type codexHTTPState struct {
	compact, large                                     bool
	success, unsafe, upstream413, submitted, unaryItem atomic.Bool
	compactItems                                       atomic.Int32
	completed                                          atomic.Bool
}
type codexHTTPStateKey struct{}

func WithCodexHTTPState(ctx context.Context, compact, large bool) context.Context {
	return context.WithValue(ctx, codexHTTPStateKey{}, &codexHTTPState{compact: compact, large: large})
}
func codexHTTP(ctx context.Context) *codexHTTPState {
	if ctx == nil {
		return nil
	}
	st, _ := ctx.Value(codexHTTPStateKey{}).(*codexHTTPState)
	return st
}
func CodexHTTPCompleted(ctx context.Context) bool {
	st := codexHTTP(ctx)
	return st != nil && st.success.Load()
}
func MarkCodexHTTPSuccess(c *gin.Context) {
	if st := codexHTTP(c.Request.Context()); st != nil && (!st.compact || (!isOpenAINativeCompactionV2(c) && st.unaryItem.Load()) || (st.completed.Load() && st.compactItems.Load() == 1)) {
		st.success.Store(true)
	}
}

func RecordCodexUpstream413(ctx context.Context) {
	if st := codexHTTP(ctx); st != nil && st.upstream413.CompareAndSwap(false, true) {
		codexTotals.Lock()
		codexTotals.counters["upstream_413"]++
		codexTotals.Unlock()
	}
}
func CodexReplayProtected(ctx context.Context) bool {
	st := codexHTTP(ctx)
	return st != nil && (st.compact || st.large) && CodexLongSessionActive(ctx)
}
func CodexUnsafeReplay(ctx context.Context) bool {
	st := codexHTTP(ctx)
	return st != nil && st.unsafe.Load() && CodexReplayProtected(ctx)
}

func CodexHTTPSubmitted(ctx context.Context) bool {
	st := codexHTTP(ctx)
	return st != nil && (st.submitted.Load() || st.success.Load())
}

func markCodexHTTPAttempt(ctx context.Context, resp *http.Response, err error, handed bool) {
	st := codexHTTP(ctx)
	if st == nil {
		return
	}
	if !handed && resp == nil && err != nil && openAIImagesPreSendFailure(err) != "" {
		return
	}
	st.submitted.Store(true)
	if resp != nil && resp.StatusCode == 413 {
		RecordCodexUpstream413(ctx)
	}
	// An accepted request or an unknown delivery must not restart a paid
	// generation on reset, missing terminal output or an upstream timeout.
	if resp == nil || resp.StatusCode < 400 || resp.StatusCode >= 500 || resp.StatusCode == 408 {
		st.unsafe.Store(true)
	}
}

func observeCodexCompactEvent(c *gin.Context, event string, body []byte) {
	if c == nil || c.Request == nil {
		return
	}
	st := codexHTTP(c.Request.Context())
	if st == nil || !st.compact {
		return
	}
	switch event {
	case "response.output_item.done":
		if isResponsesCompactionItemType(gjson.GetBytes(body, "item.type").Str) {
			st.compactItems.Add(1)
		}
	case "response.completed":
		st.completed.Store(true)
	case "json":
		st.unaryItem.Store(responsesOutputHasCompactionItem(body))
	}
}
