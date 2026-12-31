package middleware

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const smallCodexTurnKey = "codex_small_turn_policy"
const codexInputStatsKey = "codex_input_stats"
const recoveryGuard = "X-Sub2api-Recovery-Guard"
const recoveryMessage = "Request too large. Use /compact over HTTP if supported. If compaction also exceeds the limit, reopen a smaller local history or start a new session. Do not retry the same payload."

var recoveryBusy = errors.New("Codex recovery slot occupied")

type codexEntry struct {
	until time.Time // zero while the owning operation is in flight
	size  int64
}

type codexAdmission struct {
	forwardBytes        int64
	forwardQueue        codexForwardQueue
	forwardByUser       map[int64]int64
	autoBudgetMiB       func() int64
	canResize           func(context.Context, *int64) bool
	recovery            codexRecoveryCapacity
	discarding          chan struct{}
	mu                  sync.Mutex
	operations, windows map[[32]byte]*codexEntry
}

func newCodexAdmission() *codexAdmission {
	return &codexAdmission{
		forwardByUser: make(map[int64]int64), autoBudgetMiB: service.CodexAutoForwardBudgetMiB,
		discarding: make(chan struct{}, 2),
		operations: make(map[[32]byte]*codexEntry), windows: make(map[[32]byte]*codexEntry),
	}
}

// Keep only bounded digests. Never evict an active operation, including when
// remote compaction takes longer than the post-completion cooldown.
func (a *codexAdmission) claim(key [32]byte) (owner *codexEntry, duplicate bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if old := a.operations[key]; old != nil && (old.until.IsZero() || old.until.After(now)) {
		return nil, true
	}
	if !codexMakeRoom(a.operations, now) {
		return nil, false
	}
	entry := &codexEntry{}
	a.operations[key] = entry
	return entry, false
}

func (a *codexAdmission) finish(key [32]byte, owner *codexEntry, submitted bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.operations[key] != owner {
		return
	}
	if !submitted {
		delete(a.operations, key)
		return
	}
	owner.until = time.Now().Add(2 * time.Minute)
}

func codexMakeRoom(entries map[[32]byte]*codexEntry, now time.Time) bool {
	if len(entries) >= 4096 {
		for k, v := range entries {
			if !v.until.IsZero() && !v.until.After(now) {
				delete(entries, k)
			}
		}
	}
	return len(entries) < 4096
}

// size==0 consumes a compaction pair. A negative size is a once-per-window
// advisory, never an instruction to repeat a generation.
func (a *codexAdmission) window(key [32]byte, size int64) int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	old := a.windows[key]
	if size == 0 {
		delete(a.windows, key)
		if old != nil && old.until.After(now) {
			return old.size
		}
		return 0
	}
	if size < 0 && old != nil && old.until.After(now) {
		return -1
	}
	if !codexMakeRoom(a.windows, now) {
		return -1
	}
	a.windows[key] = &codexEntry{size: size, until: now.Add(2 * time.Minute)}
	return 0
}

func rejectCodexBusy(c *gin.Context) {
	c.Header("Retry-After", "10")
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": gin.H{"type": "rate_limit_error", "code": "recovery_busy", "message": "Long-session capacity is busy. Retry later."}})
}

func rejectRecoveryBusy(c *gin.Context, sample *service.CodexIngressSample) {
	if c.Request.Context().Err() != nil {
		c.AbortWithStatus(statusClientClosedRequest)
		return
	}
	sample.RecoveryBusy, sample.Busy = true, true
	rejectCodexBusy(c)
}

func codexDigest(key *service.APIKey, kind, session, id string) [32]byte {
	return sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%d/%s/%q/%q", key.UserID, key.ID, key.Group.ID, kind, session, id)))
}

func rejectCodexSize(c *gin.Context) {
	c.Header("X-Should-Retry", "false")
	c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": gin.H{"type": "invalid_request_error", "code": "request_too_large", "message": recoveryMessage}})
}

func codexPath(path string) (bool, bool) {
	path = strings.TrimRight(path, "/")
	base, explicit := strings.CutSuffix(path, "/compact")
	switch base {
	case "/v1/responses", "/responses", "/backend-api/codex/responses":
		return true, explicit
	}
	return false, false
}

// Install after authentication and before the first body-consuming middleware.
// The proxy marker can only tighten a limit, never grant recovery or routing.
func CodexLongSession(settings *service.SettingService, gatewayMax int64, eligibleRoutes ...func(context.Context, *int64) bool) gin.HandlerFunc {
	admission := newCodexAdmission()
	if len(eligibleRoutes) == 1 {
		admission.canResize = eligibleRoutes[0]
	}
	return func(c *gin.Context) {
		r := c.Request
		matched, explicit := codexPath(r.URL.Path)
		if !matched || (r.Method != http.MethodPost && r.Method != http.MethodGet) {
			c.Next()
			return
		}
		guard := r.Header.Get(recoveryGuard)
		// A legacy proxy must never silently acquire the upgraded limits.
		if len(r.Header.Values(recoveryGuard)) > 1 {
			guard = "1"
		}
		guarded := guard != ""
		r.Header.Del(recoveryGuard)
		key, ok := GetAPIKeyFromContext(c)
		eligible := ok && key != nil && key.Group != nil && key.Group.Platform == service.PlatformOpenAI
		official := openai.IsCodexOfficialClientRequestStrict(r.UserAgent()) || openai.IsCodexOfficialClientOriginator(r.Header.Get("originator")) || strings.HasPrefix(r.URL.Path, "/backend-api/codex/")
		var p service.CodexLongSessionPolicy
		if eligible {
			if cfg, err := settings.GetCodexLongSession(r.Context()); err == nil {
				p = cfg.ForGroup(key.Group.ID)
			} else if !guarded {
				c.Next()
				return
			}
		}
		enabled := p.Mode == "observe" || p.Mode == "smart"
		if r.Method == http.MethodGet {
			if eligible && official && !explicit {
				c.Request = r.WithContext(settings.WithCodexWebSocketPolicy(r.Context(), key.Group.ID, p))
			}
			c.Next()
			return
		}
		if !enabled && !guarded {
			c.Next()
			return
		}
		admission.http(c, key, p, official, explicit, guard, gatewayMax)
	}
}

// ActivateSmallCodexTurn reuses the handler's model, image and video
// decisions. No size or replay protection is deferred: explicit compact,
// V2, encoded and large requests always go through full admission.
func ActivateSmallCodexTurn(c *gin.Context, model string) {
	raw, ok := c.Get(smallCodexTurnKey)
	if !ok || !service.IsCodexTextModel(model) {
		return
	}
	p, ok := raw.(service.CodexLongSessionPolicy)
	if !ok {
		return
	}
	ctx := service.WithCodexLongSession(c.Request.Context(), p)
	c.Request = c.Request.WithContext(service.WithCodexHTTPState(ctx, false, false))
}

const codexOriginalImagesKey = "codex_original_images_for_review"

func CodexOriginalForReview(c *gin.Context) []byte {
	original, _ := c.Get(codexOriginalImagesKey)
	b, _ := original.([]byte)
	return b
}

func codexImageRequestSafe(r *http.Request, body []byte) bool {
	if !bytes.Contains(body, []byte("data:image/")) || !utf8.Valid(body) || !codexImageHeadersSafe(r) {
		return false
	}
	_, conflict := requestmodel.ConflictingField(r.Header.Get("Content-Type"), body)
	return !conflict
}

func codexImageHeadersSafe(r *http.Request) bool {
	if r.URL.RawQuery != "" || len(r.Trailer) != 0 {
		return false
	}
	if auth := r.Header.Get("Authorization"); auth != "" && !strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return false
	}
	for name := range r.Header {
		k := strings.ToLower(name)
		if strings.Contains(k, "signature") || strings.Contains(k, "digest") || strings.HasSuffix(k, "-sha256") ||
			k == "content-md5" || k == "x-sub2api-first-token" || k == "x-codex-turn-state" {
			return false
		}
	}
	return true
}

// All keys, groups and aliases share the same ledger, even across a policy
// change. Only automatic policies enforce the per-user share. Allow one
// otherwise valid large turn when the user has no reservations yet.
func (a *codexAdmission) reserveForward(user, n, budget int64, auto bool) (ok, userBusy bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reserveForwardLocked(user, n, budget, auto)
}

func (a *codexAdmission) reserveForwardLocked(user, n, budget int64, auto bool) (ok, userBusy bool) {
	if n > budget-a.forwardBytes {
		return false, false
	}
	if used := a.forwardByUser[user]; auto && used > 0 && n > budget/2-used {
		return false, true
	}
	a.forwardBytes += n
	a.forwardByUser[user] += n
	service.AddCodexForwardInFlight(n)
	return true, false
}

func (a *codexAdmission) releaseForward(user, n int64) {
	a.mu.Lock()
	a.forwardBytes -= n
	a.forwardByUser[user] -= n
	if a.forwardByUser[user] == 0 {
		delete(a.forwardByUser, user)
	}
	service.AddCodexForwardInFlight(-n)
	a.forwardQueue.notify()
	a.mu.Unlock()
}

func (a *codexAdmission) pendingPair(c *gin.Context, key *service.APIKey) bool {
	a.mu.Lock()
	empty := len(a.windows) == 0
	a.mu.Unlock()
	if empty {
		return false
	}
	id := codexTurnSession(c)
	if id == "" {
		return false
	}
	digest := codexDigest(key, "compact-pair", id, "")
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.windows[digest] != nil
}

func codexTurnSession(c *gin.Context) string {
	id := service.ExtractClientSessionID(c)
	if id == "" {
		id = strings.TrimSpace(c.GetHeader("x-codex-session-id"))
	}
	if len(id) > 256 {
		return ""
	}
	return id
}

// Only protected, length-delimited uploads can use this best-effort path.
// Refuse without decoding or allocating a second request body. Separate small
// discard slots let a busy recovery report 429 without waiting for inference.
func (a *codexAdmission) discard(c *gin.Context, limits *httputil.BodyReadLimits, guarded bool) {
	r := c.Request
	if !guarded || r.ProtoMajor != 1 || r.ContentLength <= limits.RawBytes || r.ContentLength > httputil.MaxExplicitDecodedBodySize || r.Context().Err() != nil {
		return
	}
	select {
	case a.discarding <- struct{}{}:
		defer func() { <-a.discarding }()
	default:
		return
	}
	start := time.Now()
	limits.RawBytes += httputil.DiscardRejectedUpload(c.Writer, r, r.ContentLength-limits.RawBytes, 2*time.Second)
	limits.Read += time.Since(start)
}

func (a *codexAdmission) http(c *gin.Context, key *service.APIKey, p service.CodexLongSessionPolicy, official, explicit bool, guard string, gatewayMax int64) {
	guarded, v2 := guard != "", guard == "2"
	r := c.Request
	smart := p.Mode == "smart"
	// Old proxies (and unrecognized guard values) keep their original
	// recovery ceiling, even if the group now allows larger V2 requests.
	if guarded && !v2 {
		p.RecoveryMiB = min(p.RecoveryMiB, 96)
	}
	maxBytes := int64(0)
	// Custom thresholds below the prior route limits only apply after
	// the model and operation have been classified. Keep other models' budgets.
	decodedMax := int64(0)
	threshold := p.HardMiB << 20
	if smart {
		decodedMax = max(p.RecoveryMiB<<20, int64(64<<20))
		if guarded {
			maxBytes = max(p.RecoveryMiB<<20, int64(50<<20))
			decodedMax = maxBytes
		}
	}
	if guarded {
		if !smart {
			maxBytes = 50 << 20
			decodedMax = maxBytes
		}
		if !v2 || !smart {
			threshold = min(threshold, int64(50<<20))
		} else if p.HistoryImagesEnabled && official && !explicit && a.canResize != nil {
			// Raw upload headroom is for safe re-encoding only. The ordinary
			// post-rewrite and verified remote compaction caps still apply.
			maxBytes, decodedMax = httputil.MaxExplicitDecodedBodySize, httputil.MaxExplicitDecodedBodySize
		}
	}
	if gatewayMax > 0 {
		if maxBytes > 0 {
			maxBytes = min(maxBytes, gatewayMax)
		}
		if decodedMax > 0 {
			decodedMax = min(decodedMax, gatewayMax)
		}
	}
	limits := httputil.BodyReadLimits{MaxDecoded: decodedMax}
	sample := service.CodexIngressSample{Compact: explicit}
	observed := p.Mode == "smart" || p.Mode == "observe"
	var lease *codexRecoveryLease
	var session string
	defer func() {
		lease.release()
		if !observed {
			return
		}
		sample.Raw, sample.Decoded = limits.RawBytes, limits.DecodedBytes
		sample.Read, sample.Decode = limits.Read, limits.Decode
		sample.Large = sample.Decoded >= p.StatsMiB<<20
		sample.Success = service.CodexHTTPCompleted(c.Request.Context()) && c.Writer.Status() < 400 && c.Request.Context().Err() == nil
		if sample.Success && sample.Compact && session != "" {
			a.window(codexDigest(key, "compact-pair", session, ""), sample.Decoded)
		}
		sample.Record(c)
	}()
	preflight := max(threshold, int64(50<<20))
	var sizeKey [32]byte
	var rememberSize, probeImages bool
	if smart && official && guarded && !explicit && r.ContentLength > threshold {
		// A checkpoint can leave user images above the threshold. Inspect
		// the next history so the retained-image guard can stop a second
		// billed compaction, even if the prior stream ended ambiguously.
		id := codexTurnSession(c)
		inspect := id != "" && a.recentWindow(codexDigest(key, "compact-inspect", id, ""))
		if !inspect {
			sizeKey, rememberSize = codexSizeRetryKey(c, key, p, threshold, guard)
			sample.Duplicate = rememberSize && a.recentWindow(sizeKey)
		}
		// Above 50 MiB the guarded route would reject non-text requests too.
		// Never infer an ordinary turn from a missing compaction header.
		if r.ContentLength > preflight && r.ContentLength <= maxBytes && !sample.Duplicate {
			ordinary := v2 && !inspect && codexDeclaredOrdinaryTurn(r)
			if ordinary || r.ContentLength > p.RecoveryMiB<<20 {
				resizable := v2 && p.HistoryImagesEnabled && a.canResize != nil &&
					codexImageHeadersSafe(r) && !service.ProtectCodexTurnMetadata(r.Header, nil) &&
					a.canResize(r.Context(), key.GroupID)
				if !resizable {
					maxBytes = preflight
				} else if enc := r.Header.Get("Content-Encoding"); enc == "" || strings.EqualFold(enc, "identity") {
					probeImages = true
				}
			}
		}
	}
	if sample.Duplicate || (maxBytes > 0 && r.ContentLength > maxBytes) {
		sample.EarlyTooLarge, sample.Rejected = true, true
		a.discard(c, &limits, guarded)
		rejectCodexSize(c)
		return
	}
	if maxBytes > 0 {
		r.Body = http.MaxBytesReader(c.Writer, r.Body, maxBytes)
	}
	// An unmarked route may also handle larger, unrelated requests. Those
	// retain the standard gateway limit and never borrow the recovery slot.
	early := smart && (guarded || explicit || r.Header.Get("Content-Encoding") != "" && decodedMax > 64<<20)
	if early {
		limits.Admit = func(n int64) error {
			if n <= preflight {
				return nil
			}
			if maxBytes > 0 && n > maxBytes {
				return &http.MaxBytesError{Limit: maxBytes}
			}
			if n > httputil.MaxExplicitDecodedBodySize || (limits.DecodedBytes > 0 && n > decodedMax) {
				return &http.MaxBytesError{Limit: decodedMax}
			}
			if lease == nil {
				lease = a.tryRecovery(r.Context(), n)
				if lease == nil {
					return recoveryBusy
				}
				sample.RecoveryAdmitted = true
			} else if !lease.grow(r.Context(), n) {
				return recoveryBusy
			}
			return nil
		}
	}
	// Known-length recovery uploads compete for a slot before allocating memory.
	var body []byte
	var err error
	if early && r.ContentLength > preflight {
		err = limits.Admit(r.ContentLength)
	}
	var peekTime time.Duration
	if err == nil && probeImages {
		// Peek only when the sole remaining way to fit is an image rewrite.
		// Replay the exact buffered bytes through all normal limits.
		const prefixBytes = 32 << 10
		if httputil.ReserveRequestBodyMemory(r.Context(), prefixBytes) == nil {
			start := time.Now()
			reader := bufio.NewReaderSize(r.Body, prefixBytes)
			r.Body = struct {
				io.Reader
				io.Closer
			}{reader, r.Body}
			prefix, peekErr := reader.Peek(prefixBytes)
			peekTime = time.Since(start)
			if peekErr == nil && service.CodexHistoryPrefixProtected(prefix) {
				_, _ = reader.Discard(len(prefix))
				limits.Read, limits.RawBytes = peekTime, int64(len(prefix))
				sample.EarlyTooLarge, sample.Rejected = true, true
				a.discard(c, &limits, true)
				rejectCodexSize(c)
				return
			}
		}
	}
	if err == nil {
		body, err = httputil.ReadBodyLimited(r, &limits)
		limits.Read += peekTime
	}
	c.Set(gatewayBodyReadMsKey, (limits.Read + limits.Decode).Milliseconds())
	if err != nil {
		var tooBig *http.MaxBytesError
		switch {
		case errors.Is(err, recoveryBusy):
			if r.Context().Err() != nil {
				c.AbortWithStatus(statusClientClosedRequest)
				return
			}
			// Draining a slow HTTP/1 upload can itself cancel the request
			// context. Preserve the original capacity rejection in that case.
			a.discard(c, &limits, guarded)
			sample.RecoveryBusy, sample.Busy = true, true
			rejectCodexBusy(c)
		case errors.As(err, &tooBig):
			sample.Rejected = true
			rejectCodexSize(c)
		default:
			if errors.Is(err, httputil.ErrRequestBodyMemoryBudget) {
				a.discard(c, &limits, guarded)
			}
			AbortRequestBodyReadFailure(c, err)
		}
		return
	}
	requestmodel.ResetRequestBody(r, body)
	if !observed {
		c.Next()
		return
	}
	n := int64(len(body))
	doc := requestmodel.TrimUTF8BOM(body)
	// Unknown gateways may have rewritten the Codex UA. An explicit compact
	// endpoint or structural trigger still identifies the operation.
	trigger := !explicit && service.HasCompactionTriggerInInput(doc)
	sample.Compact = explicit || trigger
	// A post-compact turn must consume its pair at admission, not after
	// potentially minutes of streaming or a concurrent compaction.
	checkBudget := smart && (p.ForwardBudgetAuto || p.ForwardBudgetMiB > 0) && n >= 8<<20
	small := (!guarded || (n <= 50<<20 && limits.RawBytes <= 50<<20)) && !checkBudget && !sample.Compact && limits.Decode == 0 && n < p.StatsMiB<<20 && n <= threshold && limits.RawBytes <= threshold && lease == nil
	if small && (!official || !a.pendingPair(c, key)) {
		if official {
			c.Set(smallCodexTurnKey, p)
		}
		c.Next()
		observed = official && service.CodexLongSessionObserved(c.Request.Context())
		return
	}
	text := (official || sample.Compact) && service.IsCodexTextBody(gjson.GetBytes(doc, "model").Str, doc)
	extended := smart && (n > threshold || limits.RawBytes > threshold)
	if guarded && (n > 50<<20 || limits.RawBytes > 50<<20) && !text {
		sample.Rejected = true
		rejectCodexSize(c)
		return
	}
	if !text {
		lease.release()
		lease = nil
		observed = false
		if limits.Decode > 0 && n > 64<<20 {
			rejectCodexSize(c)
			return
		}
		c.Next()
		return
	}
	if n >= p.StatsMiB<<20 {
		stats := &requestmodel.ResponseInputStats{}
		c.Set(codexInputStatsKey, stats)
		r = r.WithContext(service.WithCodexInputStats(r.Context(), stats))
		defer func() {
			sample.HistoryImages = stats.HistoryImageBytes + sample.ImageSavings
		}()
	}
	protectHistory := !sample.Compact && (n >= p.SoftMiB<<20 || (p.HistoryImagesEnabled && n >= p.HistoryImagesMiB<<20)) && service.ProtectCodexTurnMetadata(r.Header, doc)
	sample.Soft = n >= p.SoftMiB<<20 && !sample.Compact && n <= p.HardMiB<<20 && !protectHistory
	session = codexTurnSession(c)
	// Check immutable limits before spending memory or CPU on image work.
	canResize := smart && official && p.HistoryImagesEnabled && !sample.Compact && !protectHistory &&
		n >= p.HistoryImagesMiB<<20 && n <= httputil.MaxExplicitDecodedBodySize && limits.RawBytes <= httputil.MaxExplicitDecodedBodySize &&
		(!extended || v2) && a.canResize != nil && codexImageRequestSafe(r, doc)
	if extended && !canResize && (n > p.RecoveryMiB<<20 || limits.RawBytes > p.RecoveryMiB<<20) {
		sample.Rejected = true
		rejectCodexSize(c)
		return
	}
	if canResize && a.canResize(r.Context(), key.GroupID) {
		next, count, reason := service.ReduceCodexHistoryImages(r.Context(), body, p.HistoryImagesMiB<<20)
		c.Header("X-Sub2api-History-Images", reason)
		if count > 0 && int64(len(next)) <= threshold {
			sample.ImagesReduced = int64(count)
			sample.ImageSavings = n - int64(len(next))
			// Keep original bytes for moderation and session identity. Replace
			// only the per-request replay reader, never the client history.
			c.Set(codexOriginalImagesKey, body)
			defer c.Set(codexOriginalImagesKey, nil)
			requestmodel.ResetRequestBody(r, next)
			extended = false
		} else if extended && (reason == "budget" || reason == "busy") {
			sample.Busy = true
			c.Header("Retry-After", "1")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "server_error", "code": "history_images_busy", "message": "Image processing capacity is busy."}})
			return
		}
	}
	// Some clients reinstall user images together with a new checkpoint.
	// If this exact set has already failed the ordinary size check, a second
	// paid V2 compaction won't make those same retained bytes fit.
	if extended && !explicit && session != "" && n <= p.RecoveryMiB<<20 {
		if fingerprint, ok := service.CodexRetainedImagesKey(doc, threshold); ok {
			digest := codexDigest(key, "retained-images", session, string(fingerprint[:]))
			block := !sample.Compact
			if block {
				a.window(digest, n)
			} else {
				a.mu.Lock()
				entry := a.windows[digest]
				block = entry != nil && entry.until.After(time.Now())
				a.mu.Unlock()
			}
			if block {
				sample.Rejected, sample.Duplicate = true, sample.Compact
				c.Header("X-Should-Retry", "false")
				c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": gin.H{
					"type": "invalid_request_error", "code": "retained_images_too_large",
					"message": "Codex kept the original user images after compaction. Do not repeat /compact. Keep the original thread and resume a smaller copy or start a new thread with the required images.",
				}})
				return
			}
		}
	}
	if extended && (n > p.RecoveryMiB<<20 || limits.RawBytes > p.RecoveryMiB<<20 || !sample.Compact || !service.IsCodexRecoveryEnvelope(doc, explicit)) {
		if rememberSize && !sample.Compact {
			a.window(sizeKey, n)
		}
		sample.Rejected = true
		rejectCodexSize(c)
		return
	}
	if extended && lease == nil {
		lease = a.tryRecovery(r.Context(), max(n, limits.RawBytes))
		if lease == nil {
			rejectRecoveryBusy(c, &sample)
			return
		}
		sample.RecoveryAdmitted = true
	}
	// Projected ordinary turns retain only their ingress and forwarding budgets.
	if lease != nil && !extended {
		lease.release()
		lease = nil
	}
	// ResetRequestBody sets the exact prepared JSON length for both chunked
	// and encoded uploads. The original bytes remain charged to ingress.
	// Hold a single forwarding reservation across account retries and SSE.
	if checkBudget && r.ContentLength >= 8<<20 {
		charge, budget := 4*r.ContentLength, p.ForwardBudgetMiB<<20
		if p.ForwardBudgetAuto {
			// Pressure is temporary, including a zero allowance. Return a
			// retryable busy result instead of disabling the guard or a 413.
			budget = a.autoBudgetMiB() << 20
		} else if charge > budget {
			sample.Rejected, sample.ForwardTooLarge = true, true
			c.Header("X-Should-Retry", "false")
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": gin.H{"type": "invalid_request_error", "code": "responses_forward_too_large", "message": "Request exceeds the forwarding memory budget. Reduce the history or attachments."}})
			return
		}
		// The ingress reservation remains held. Do not queue a request that
		// already holds recovery memory, or retain a second resized copy.
		waitBytes := n
		if lease != nil || sample.ImagesReduced > 0 {
			waitBytes = 0
		}
		result := a.admitForward(r.Context(), key.UserID, charge, budget, p.ForwardBudgetAuto, waitBytes)
		if result.canceled {
			c.AbortWithStatus(statusClientClosedRequest)
			return
		}
		if !result.admitted {
			sample.Busy, sample.ForwardBusy = true, true
			sample.ForwardUserBusy = result.userBusy
			result.logRejection(r.Context(), charge)
			c.Header("Retry-After", "1")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "server_error", "code": "responses_forward_busy", "message": "Large request capacity is busy. Try again later."}})
			return
		}
		defer a.releaseForward(key.UserID, charge)
		if r.Context().Err() != nil {
			c.AbortWithStatus(statusClientClosedRequest)
			return
		}
	}
	ctx := service.WithCodexLongSession(r.Context(), p)
	ctx = service.WithCodexHTTPState(ctx, sample.Compact, n >= p.StatsMiB<<20)
	c.Request = r.WithContext(ctx)
	if sample.Compact || n >= p.StatsMiB<<20 {
		id := codexOperationID(r)
		byBody := id == "" && smart && extended && sample.Compact && session != ""
		if id != "" || byBody {
			var idKey [32]byte
			switch {
			case byBody:
				idKey = codexCompactionDigest(key, session, doc)
			case sample.Compact:
				idKey = codexDigest(key, "compact", session, id)
			default:
				idKey = codexDigest(key, "turn", session, id)
			}
			owner, duplicate := a.claim(idKey)
			sample.Duplicate = duplicate
			if smart && owner == nil && !duplicate {
				sample.Busy = true
				rejectCodexBusy(c)
				return
			}
			if smart && duplicate {
				rejectCodexDuplicate(c)
				return
			}
			if owner != nil {
				defer func() {
					keep := service.CodexHTTPSubmitted(ctx)
					if byBody {
						// A definitive refusal (e.g. the next hop was busy)
						// must not strand the thread behind our replay fence.
						keep = service.CodexUnsafeReplay(ctx) || service.CodexHTTPCompleted(ctx)
					}
					a.finish(idKey, owner, keep)
				}()
			}
		}
	}
	if smart && sample.Compact && session != "" {
		defer a.window(codexDigest(key, "compact-inspect", session, ""), 1)
	}
	if !sample.Compact && session != "" {
		sample.Previous = a.window(codexDigest(key, "compact-pair", session, ""), 0)
	}
	// No currently verified Codex build resumes this turn on receiving a
	// synthetic context_length_exceeded. Never inject it based only on UA.
	// Report the threshold out-of-band and preserve the original response.
	if smart && sample.Soft && (session == "" || a.window(codexDigest(key, "advice", session, ""), -1) == 0) {
		sample.Hint = true
		c.Header("X-Sub2api-Context-Advice", "compact-before-next-turn")
	}
	c.Next()
}
