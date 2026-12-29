package middleware

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const recoveryGuard = "X-Sub2api-Recovery-Guard"
const recoveryMessage = "Request too large. Use /compact over HTTP if supported. If compaction also exceeds the limit, reopen a smaller local history or start a new session. Do not retry the same payload."

var recoveryBusy = errors.New("Codex recovery slot occupied")

type codexEntry struct {
	until time.Time
	size  int64
}

type codexAdmission struct {
	recovery chan struct{}
	mu       sync.Mutex
	recent   map[[32]byte]codexEntry
}

func newCodexAdmission() *codexAdmission {
	return &codexAdmission{recovery: make(chan struct{}, 1), recent: make(map[[32]byte]codexEntry)}
}

// One limiter is shared by all aliases. Only digests of bounded identity
// fields are retained. Chat contents never participate in deduplication.
func (a *codexAdmission) remember(key [32]byte, size int64, take bool) (int64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if old, ok := a.recent[key]; ok {
		if take || now.After(old.until) {
			delete(a.recent, key)
		}
		if now.Before(old.until) {
			return old.size, true
		}
	}
	if take {
		return 0, false
	}
	if len(a.recent) >= 4096 {
		for k, v := range a.recent {
			if now.After(v.until) {
				delete(a.recent, k)
			}
		}
		if len(a.recent) >= 4096 {
			return 0, false
		}
	}
	a.recent[key] = codexEntry{now.Add(2 * time.Minute), size}
	return 0, false
}

func codexDigest(key *service.APIKey, kind, session, id string) [32]byte {
	return sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%d/%s/%q/%q", key.UserID, key.ID, key.Group.ID, kind, session, id)))
}

func rejectCodexSize(c *gin.Context) {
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
func CodexLongSession(settings *service.SettingService, gatewayMax int64) gin.HandlerFunc {
	admission := newCodexAdmission()
	return func(c *gin.Context) {
		r := c.Request
		matched, explicit := codexPath(r.URL.Path)
		if !matched || (r.Method != http.MethodPost && r.Method != http.MethodGet) {
			c.Next()
			return
		}
		guarded := r.Header.Get(recoveryGuard) == "1"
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
			if enabled && official && !explicit {
				c.Request = r.WithContext(service.WithCodexLongSession(r.Context(), p))
			}
			c.Next()
			return
		}
		if !enabled && !guarded {
			c.Next()
			return
		}
		admission.http(c, key, p, official, explicit, guarded, gatewayMax)
	}
}

func (a *codexAdmission) http(c *gin.Context, key *service.APIKey, p service.CodexLongSessionPolicy, official, explicit, guarded bool, gatewayMax int64) {
	r := c.Request
	smart := p.Mode == "smart"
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
		threshold = min(threshold, int64(50<<20))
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
	reserved := false
	var session string
	defer func() {
		if reserved {
			<-a.recovery
		}
		if !observed {
			return
		}
		sample.Raw, sample.Decoded = limits.RawBytes, limits.DecodedBytes
		sample.Read, sample.Decode = limits.Read, limits.Decode
		sample.Large = sample.Decoded >= p.StatsMiB<<20
		sample.Success = service.CodexHTTPCompleted(c.Request.Context()) && c.Writer.Status() < 400 && c.Request.Context().Err() == nil
		if sample.Success && sample.Compact && session != "" {
			a.remember(codexDigest(key, "compact-pair", session, ""), sample.Decoded, false)
		}
		sample.Record(c)
	}()
	if maxBytes > 0 {
		if r.ContentLength > maxBytes {
			sample.Rejected = true
			rejectCodexSize(c)
			return
		}
		r.Body = http.MaxBytesReader(c.Writer, r.Body, maxBytes)
	}
	preflight := max(threshold, int64(50<<20))
	if smart {
		limits.Admit = func(n int64) error {
			if reserved || n <= preflight {
				return nil
			}
			if maxBytes > 0 && n > maxBytes {
				return &http.MaxBytesError{Limit: maxBytes}
			}
			select {
			case a.recovery <- struct{}{}:
				reserved = true
				return nil
			default:
				return recoveryBusy
			}
		}
	}
	// Known-length recovery uploads compete for a slot before allocating memory.
	var body []byte
	var err error
	if smart && r.ContentLength > preflight {
		err = limits.Admit(r.ContentLength)
	}
	if err == nil {
		body, err = httputil.ReadBodyLimited(r, &limits)
	}
	c.Set(gatewayBodyReadMsKey, (limits.Read + limits.Decode).Milliseconds())
	if err != nil {
		var tooBig *http.MaxBytesError
		switch {
		case errors.Is(err, recoveryBusy):
			sample.Busy = true
			c.Header("Retry-After", "10")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": gin.H{"type": "rate_limit_error", "code": "recovery_busy", "message": "Another large recovery is running. Retry later."}})
		case errors.As(err, &tooBig):
			sample.Rejected = true
			rejectCodexSize(c)
		default:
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
	text := (official || sample.Compact) && service.IsCodexTextBody(gjson.GetBytes(doc, "model").Str, doc)
	extended := smart && (n > threshold || limits.RawBytes > threshold)
	if guarded && (n > 50<<20 || limits.RawBytes > 50<<20) && !text {
		sample.Rejected = true
		rejectCodexSize(c)
		return
	}
	if !text {
		observed = false
		if limits.Decode > 0 && n > 64<<20 {
			rejectCodexSize(c)
			return
		}
		c.Next()
		return
	}
	if n >= p.StatsMiB<<20 {
		sample.HistoryImages = service.CodexHistoricalImageBytes(doc)
	}
	sample.Soft = n >= p.SoftMiB<<20 && !sample.Compact && n <= p.HardMiB<<20 && !strings.EqualFold(gjson.GetBytes(doc, "request_kind").Str, "compaction")
	session = strings.TrimSpace(r.Header.Get("session_id"))
	if session == "" {
		session = strings.TrimSpace(r.Header.Get("x-codex-session-id"))
	}
	if len(session) > 256 {
		session = ""
	}
	if extended && (n > p.RecoveryMiB<<20 || limits.RawBytes > p.RecoveryMiB<<20 || !sample.Compact || !service.IsCodexRecoveryEnvelope(doc, explicit)) {
		sample.Rejected = true
		rejectCodexSize(c)
		return
	}
	if extended && !reserved {
		select {
		case a.recovery <- struct{}{}:
			reserved = true
		default:
			sample.Busy = true
			c.Header("Retry-After", "10")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": gin.H{"type": "rate_limit_error", "code": "recovery_busy", "message": "Another large recovery is running. Retry later."}})
			return
		}
	}
	if !sample.Compact && session != "" {
		sample.Previous, _ = a.remember(codexDigest(key, "compact-pair", session, ""), 0, true)
	}
	// No currently verified Codex build resumes this turn on receiving a
	// synthetic context_length_exceeded. Never inject it based only on UA.
	// Report the threshold out-of-band and preserve the original response.
	if smart && sample.Soft {
		sample.Hint = true
		c.Header("X-Sub2api-Context-Advice", "compact-before-next-turn")
	}
	ctx := service.WithCodexLongSession(r.Context(), p)
	ctx = service.WithCodexHTTPState(ctx, sample.Compact, n >= p.StatsMiB<<20)
	c.Request = r.WithContext(ctx)
	if sample.Compact || n >= p.StatsMiB<<20 {
		if id := strings.TrimSpace(r.Header.Get("Idempotency-Key")); len(id) > 0 && len(id) <= 256 {
			kind := "turn"
			if sample.Compact {
				kind = "compact"
			}
			idKey := codexDigest(key, kind, session, id)
			_, sample.Duplicate = a.remember(idKey, n, false)
			if smart && sample.Duplicate {
				c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": gin.H{"code": "duplicate_request", "type": "invalid_request_error", "message": "This operation was already received. Check its result before resubmitting."}})
				return
			}
			if !sample.Duplicate {
				defer func() {
					if !service.CodexHTTPSubmitted(ctx) {
						a.remember(idKey, 0, true)
					}
				}()
			}
		}
	}
	c.Next()
}
