package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

type firstTokenTurnKey struct{}
type firstTokenAttemptKey struct{}

// A turn is private to a single inbound streaming Responses request. Neither
// compatibility retries nor a provider switch can obtain a fresh total budget.
type firstTokenTurn struct {
	settings                                            *FirstTokenSettings
	start                                               time.Time
	group, keyID                                        int64
	model, effort, billingID, logicalID, requestedModel string
	peer                                                *firstTokenPeer
	budgetEnd                                           time.Time
	fixed                                               bool
	movable                                             bool
	sends                                               int
	timeoutRetried                                      bool
	handoff                                             *firstTokenHandoff
}

type firstTokenSend struct {
	turn                             *firstTokenTurn
	event                            FirstTokenAttempt
	relay                            *firstTokenRelayTarget
	progress                         atomic.Bool
	sent, expired, unsent, uncertain bool
	canceled                         atomic.Bool
	completedLate                    bool
	confirmed                        bool
}

func tokenTurn(ctx context.Context) *firstTokenTurn {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(firstTokenTurnKey{}).(*firstTokenTurn)
	return t
}
func tokenSend(ctx context.Context) *firstTokenSend {
	if ctx == nil {
		return nil
	}
	a, _ := ctx.Value(firstTokenAttemptKey{}).(*firstTokenSend)
	return a
}

func firstTokenEffort(body []byte, model string) string {
	if e := extractOpenAIReasoningEffortFromBody(body, model); e != nil {
		return *e
	}
	return ""
}

func (t *firstTokenTurn) setBudget(budget time.Duration) {
	t.budgetEnd = time.Time{}
	if budget > 0 {
		t.budgetEnd = t.start.Add(budget)
	}
	if t.peer != nil && (t.budgetEnd.IsZero() || t.peer.end.Before(t.budgetEnd)) {
		t.budgetEnd = t.peer.end
	}
}

func (t *firstTokenTurn) expired() bool {
	return t != nil && !t.budgetEnd.IsZero() && !time.Now().Before(t.budgetEnd)
}

// The queue timer is disarmed before dispatch. Upstream waits use the same
// absolute deadline and disarm at first progress, never cutting a valid stream.
func (s *OpenAIGatewayService) PrepareFirstTokenTurn(c *gin.Context, key *APIKey, model, requestedModel string, body []byte) (stopQueue func(), finish func(), err error) {
	ctx := c.Request.Context()
	t := &firstTokenTurn{start: time.Now(), settings: s.settingService.firstTokenSettings(ctx), keyID: key.ID,
		model: model, requestedModel: requestedModel, effort: firstTokenEffort(body, model), billingID: resolveUsageBillingRequestID(ctx, "")}
	if key.GroupID != nil {
		t.group = *key.GroupID
	}
	if t.settings != nil && t.settings.RelayEnabled {
		if err := s.acceptFirstTokenPeer(c, key, t); err != nil {
			return nil, nil, err
		}
	}
	t.setBudget(t.settings.Resolve(s.cfg, t.group, nil, t.effort, false).Budget)
	ctx = context.WithValue(ctx, firstTokenTurnKey{}, t)
	waitCtx, cancel := context.WithCancel(ctx)
	var timer *time.Timer
	if !t.budgetEnd.IsZero() {
		timer = time.AfterFunc(time.Until(t.budgetEnd), cancel)
	}
	stopQueue = sync.OnceFunc(func() {
		if timer != nil {
			timer.Stop()
		}
	})
	c.Request = c.Request.WithContext(waitCtx)
	return stopQueue, func() {
		stopQueue()
		// Do not make a successful response look like a client disconnect to
		// outer middleware merely because the queue timer is being released.
		if waitCtx.Err() == nil {
			c.Request = c.Request.WithContext(ctx)
		}
		cancel()
		t.handoff.release(ctx)
		t.peer.release()
	}, nil
}

func (s *OpenAIGatewayService) FirstTokenSession(ctx context.Context, c *gin.Context, key *APIKey, session string, body []byte) context.Context {
	t := tokenTurn(ctx)
	if t == nil {
		return ctx
	}
	stable := explicitOpenAISessionID(c, body) != ""
	if t.settings != nil && t.settings.RetryEnabled {
		// Existing, narrower proof for a dial failure in the SAME turn.
		t.movable = FirstTokenTurnMovable(body)
	}
	if !stable {
		return ctx
	}
	ctx = WithFirstTokenAffinity(ctx, key, session, t.model, t.effort, true)
	if a := firstTokenAffinityFrom(ctx); a != nil && len(a.avoid) > 0 {
		a.handoff = s.reserveFirstTokenHandoff(ctx, c, a, body)
		if a.handoff == nil {
			a.avoid = nil
		} else {
			t.handoff = a.handoff
		}
	}
	return ctx
}

func FirstTokenBudgetExpired(ctx context.Context) bool {
	t := tokenTurn(ctx)
	return t.expired() || (t != nil && t.peer.timedOut())
}

// Only an explicit key is deduplicated. Session IDs and identical prompts
// alone never suppress an intentional new turn.
func (s *OpenAIGatewayService) ClaimFirstTokenTurn(c *gin.Context, body []byte) (bool, error) {
	ctx := c.Request.Context()
	t := tokenTurn(ctx)
	if t == nil {
		return true, nil
	}
	id := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if id == "" {
		return true, nil
	}
	if len(id) > 256 {
		return false, ErrFirstTokenInvalidEvidence
	}
	k := sha256.Sum256([]byte("responses\x00" + id))
	b := sha256.Sum256(body)
	return s.settingService.ClaimFirstTokenRequest(ctx, t.keyID, hex.EncodeToString(k[:]), hex.EncodeToString(b[:]))
}

func (s *OpenAIGatewayService) ForwardFirstTokenTurn(ctx context.Context, c *gin.Context, account *Account, body []byte) (*OpenAIForwardResult, error) {
	t := tokenTurn(ctx)
	if t == nil || account.Platform != PlatformOpenAI {
		return s.Forward(ctx, c, account, body)
	}
	a := &firstTokenSend{turn: t, event: FirstTokenAttempt{AccountID: account.ID, APIKeyID: t.keyID, RequestID: t.billingID,
		Model: truncateUTF8(t.model, 256), RequestedModel: truncateUTF8(t.requestedModel, 256), Effort: truncateUTF8(t.effort, 64)}}
	ctx = context.WithValue(ctx, firstTokenAttemptKey{}, a)
	result, err := s.Forward(ctx, c, account, body)
	var fail *UpstreamFailoverError
	if errors.As(err, &fail) {
		if t.timeoutRetried || a.uncertain || a.progress.Load() || a.canceled.Load() || FirstTokenBudgetExpired(ctx) ||
			(a.expired && !a.unsent) || (a.sent && a.relay != nil && fail.StatusCode >= 500) {
			fail.NextAccountAction = NextAccountStop
			fail.RetryableOnSameAccount = false
		}
		if fail.Reason == OpenAIHTTPFirstTokenTimeoutReason && fail.ShouldRetryNextAccount() {
			t.timeoutRetried = true
		}
		if a.event.UpstreamRequestID == "" {
			a.event.UpstreamRequestID = FirstTokenRequestID(account, fail.ResponseHeaders)
		}
	}
	if a.event.UpstreamModel == "" {
		a.event.UpstreamModel = truncateUTF8(strings.TrimSpace(c.GetString(OpsUpstreamModelKey)), 256)
	}
	if result != nil {
		if result.OpenAIWSMode {
			a.event.Transport = "ws"
			if id := strings.TrimSpace(result.RequestID); firstTokenValidID(id, 256) {
				a.event.RequestID = id
				a.event.UpstreamRequestID = id
			}
		}
		if model := upstreamSentModel(result.Model, result.UpstreamModel); model != "" {
			a.event.UpstreamModel = truncateUTF8(model, 256)
		}
		if a.event.UpstreamRequestID == "" {
			a.event.UpstreamRequestID = FirstTokenRequestID(account, result.UpstreamHeaders)
		}
		if a.event.UpstreamRequestID == "" {
			a.event.UpstreamRequestID = truncateUTF8(result.RequestID, 256)
		}
		if result.FirstTokenMs != nil {
			v := int64(*result.FirstTokenMs)
			a.event.FirstTokenMS = &v
		}
		a.event.Billable = fail == nil && !a.unsent
		if a.event.Billable && t.peer != nil && result.OpenAIWSMode && firstTokenValidID(strings.TrimSpace(result.RequestID), 256) {
			if bindErr := s.settingService.BindFirstTokenRelayWSCharge(ctx, t.billingID, t.keyID, t.peer.id.attempt, strings.TrimSpace(result.RequestID)); bindErr != nil {
				logger.FromContext(ctx).Warn("openai.first_token_ws_binding_unknown", zap.String("attempt_id", a.event.AttemptID))
			}
		}
		a.event.Completed = err == nil && !result.ClientDisconnect
	}
	if a.sent || a.expired {
		s.finishFirstTokenSend(ctx, a)
	}
	return result, err
}

func beginFirstTokenSend(ctx context.Context) {
	a := tokenSend(ctx)
	if a == nil {
		return
	}
	t := a.turn
	if a.sent {
		// Only explicit compatibility rejections can reach another send here.
		a.event.UpstreamRequestID = ""
		a.relay = nil
	}
	a.sent = true
	a.event.AttemptID = uuid.NewString()
	a.event.Retry = t.sends > 0
	t.sends++
	logger.FromContext(ctx).Debug("openai.first_token_dispatch", zap.String("attempt_id", a.event.AttemptID),
		zap.String("request_id", t.billingID), zap.Int64("account_id", a.event.AccountID), zap.Bool("retry", a.event.Retry))
}

// Completion and debit are independent facts. Only an actual terminal
// frame after a verified notice can confirm this on the inner gateway.
func observeFirstTokenTerminal(ctx context.Context, event string, data []byte) {
	if event != "response.completed" && event != "response.done" {
		return
	}
	a := tokenSend(ctx)
	if a == nil || (a.turn.peer == nil && a.turn.handoff == nil) {
		return
	}
	a.confirmed = false
	if !gjson.ValidBytes(data) {
		return
	}
	root := parseRawJSONView(data)
	status := root.Get("response.status").String()
	if (status == "completed" || (event == "response.completed" && status == "")) &&
		root.Get("response").IsObject() && root.Get("response.error").Type == gjson.Null && root.Get("error").Type == gjson.Null {
		a.confirmed = true
		if a.turn.peer.timedOut() {
			a.completedLate = true
		}
	}
}

func observeFirstTokenFailure(ctx context.Context, usage *OpenAIUsage, data []byte) {
	a := tokenSend(ctx)
	if a == nil {
		return
	}
	// A relay can surface its own gateway timeout as an ordinary SSE error.
	// A failed turn can also carry metered input, even without a text delta.
	if openAIUsageHasTokens(usage) || a.relay != nil {
		a.uncertain = true
		return
	}
	for _, field := range []string{"code", "error.code", "response.error.code", "error.type", "response.error.type"} {
		switch gjson.GetBytes(data, field).String() {
		case "first_output_timeout", "upstream_timeout", "gateway_timeout", "request_timeout":
			a.uncertain = true
			return
		}
	}
}

func observeFirstToken(ctx context.Context) {
	if a := tokenSend(ctx); a != nil {
		a.progress.Store(true)
	}
}

func markFirstTokenTimeout(ctx context.Context, notSent bool) {
	if a := tokenSend(ctx); a != nil {
		a.expired = true
		a.unsent = notSent
		if a.event.AttemptID == "" {
			a.event.AttemptID = uuid.NewString()
		}
	}
}

func firstTokenUnsafeReplay(ctx context.Context) bool {
	a := tokenSend(ctx)
	return FirstTokenBudgetExpired(ctx) || (a != nil && (a.expired || a.progress.Load() || a.canceled.Load() || a.uncertain))
}

func firstTokenDialFailure(err error) bool {
	if openAIUpstreamRequestMayHaveReachedUpstreamViaPlugin(err) {
		return false
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

func (s *OpenAIGatewayService) finishFirstTokenSend(ctx context.Context, a *firstTokenSend) {
	t := a.turn
	e := a.event
	e.NotSent = a.unsent
	e.TimedOut = a.expired || t.peer.timedOut()
	e.CancelRequested = !e.NotSent && (e.TimedOut || a.canceled.Load())
	switch {
	case e.NotSent:
		e.CanceledReason = "before_dispatch"
	case e.TimedOut:
		e.CanceledReason = "first_token_timeout"
		if a.expired || (!a.progress.Load() && e.FirstTokenMS == nil && !e.Completed && !a.confirmed) {
			e.Consecutive = RecordFirstTokenAffinity(ctx, e.AccountID, true)
		}
	case ctx.Err() != nil || a.canceled.Load():
		e.CanceledReason = "downstream_disconnected"
		if !a.progress.Load() && e.FirstTokenMS == nil && !e.Completed && !a.uncertain && !a.confirmed {
			t.peer.rememberDisconnect(ctx, e.AccountID, t.start)
		}
	case a.uncertain:
		e.CanceledReason = "delivery_unknown"
	case e.Completed && (a.progress.Load() || e.FirstTokenMS != nil) && (t.handoff == nil || a.confirmed):
		RecordFirstTokenAffinity(ctx, e.AccountID, false)
	}
	if e.TimedOut || e.Retry || e.CanceledReason != "" {
		logger.FromContext(ctx).Info("openai.first_token_attempt", zap.String("attempt_id", e.AttemptID), zap.String("request_id", e.RequestID),
			zap.String("upstream_request_id", e.UpstreamRequestID), zap.Int64("account_id", e.AccountID), zap.Bool("retry", e.Retry),
			zap.Bool("cancel_requested", e.CancelRequested), zap.String("reason", e.CanceledReason), zap.Int("consecutive", e.Consecutive))
	}
	if a.completedLate && t.peer != nil {
		if err := s.settingService.ConfirmFirstTokenRelayCompletion(ctx, t.billingID, t.keyID, t.peer.id.attempt); err != nil {
			logger.FromContext(ctx).Warn("openai.first_token_completion_write_failed", zap.String("attempt_id", e.AttemptID))
		}
	}
	if err := s.settingService.RecordFirstTokenAttempt(ctx, e); err != nil {
		logger.FromContext(ctx).Warn("openai.first_token_ledger_write_failed", zap.String("attempt_id", e.AttemptID), zap.Error(err))
	}
	if a.relay != nil && !e.NotSent && (e.TimedOut || e.Retry || e.CanceledReason != "") {
		s.reconcileFirstTokenRelay(a.relay, e)
	}
}

// The transport keeps its bounded billing drain. The before_first watcher
// stops canceling once the first semantic event has arrived.
func (p openAIHTTPFirstTokenPolicy) watchDisconnect(ctx context.Context, req *http.Request) (*http.Request, func()) {
	a := tokenSend(ctx)
	// Media, compaction and other untracked HTTP paths have no semantic
	// progress signal. Do not turn before_first into an unconditional cancel
	// that could discard terminal usage after output on these paths.
	if p.disconnect == "before_first" && a == nil {
		return req, func() {}
	}
	var peer *firstTokenPeer
	if a != nil {
		peer = a.turn.peer
	}
	if p.disconnect != "before_first" && p.disconnect != "always" && peer == nil {
		return req, func() {}
	}
	child, cancel := context.WithCancel(req.Context())
	stop := func() bool { return true }
	if p.disconnect == "always" || p.disconnect == "before_first" {
		stop = context.AfterFunc(ctx, func() {
			if p.disconnect == "always" || !a.progress.Load() {
				if a != nil {
					a.canceled.Store(true)
				}
				cancel()
			}
		})
	}
	detach := peer.watch(cancel, a)
	return req.WithContext(child), func() { stop(); detach(); cancel() }
}
