package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// A response.create has a single absolute deadline. Transport activity such as
// response.created, in_progress and ping frames must not extend it.
type openAIWSFirstTokenGuard struct {
	start                        time.Time
	deadline                     time.Time
	model, upstreamModel, effort string
	progress                     bool
	disconnect                   string
}

func (s *OpenAIGatewayService) wsFirstTokenGuard(ctx context.Context, c *gin.Context, account *Account, start time.Time, model, effort string) openAIWSFirstTokenGuard {
	g := openAIWSFirstTokenGuard{start: start, model: model, effort: effort}
	p := s.httpFirstTokenPolicy(ctx, c, account, true, false, effort).limit(ctx, start)
	g.disconnect = p.disconnect
	if p.timeout > 0 {
		g.deadline = start.Add(p.timeout)
	}
	return g
}

func (g *openAIWSFirstTokenGuard) interruptOnDisconnect() bool {
	return g.disconnect != "never" && (g.disconnect != "before_first" || !g.progress)
}

// A successful write or an accepted interrupt is not a cancellation. Require
// a correlated terminal interruption, validated by the existing WS tracker.
func recordFirstTokenWSInterrupt(ctx context.Context, state *openAIWSInterruptState, interrupted bool) {
	a := tokenSend(ctx)
	if a == nil || state == nil || !state.requested {
		return
	}
	a.canceled.Store(true)
	a.event.CancelConfirmed = interrupted && state.accepted && state.terminal && state.failure == nil
}

func (g *openAIWSFirstTokenGuard) limit(timeout time.Duration) time.Duration {
	if g.progress || g.deadline.IsZero() {
		return timeout
	}
	return min(timeout, time.Until(g.deadline))
}

func (g *openAIWSFirstTokenGuard) expired() bool {
	return !g.progress && !g.deadline.IsZero() && !time.Now().Before(g.deadline)
}

func (g *openAIWSFirstTokenGuard) observe(ctx context.Context, event string, frame []byte) {
	if g.progress || event == "" || event == "error" || event == "response.failed" || event == "response.incomplete" || event == "response.cancelled" || event == "response.canceled" {
		return
	}
	if openAIWSStartsFirstOutput(frame, event) {
		g.progress = true
		observeFirstToken(ctx)
	}
}

func openAIWSStartsFirstOutput(frame []byte, event string) bool {
	data := openAIWSPayloadStringView(frame)
	// A delta with no content is just a preamble, including extension types
	// that the HTTP client-output classifier cannot yet recognize.
	if strings.HasSuffix(event, ".delta") {
		return openAIStreamDataStartsVisibleOutput(data, event)
	}
	if !strings.HasPrefix(event, "response.") {
		return false
	}
	return openAIStreamDataStartsClientOutput(data, event) || openAIStreamDataStartsVisibleOutput(data, event)
}

// Native WS connections can carry many turns. Match RecordUsage's WS ID
// selection; the handshake x-request-id identifies a connection, not a turn.
// No usage, payment, relay receipt or cancellation acknowledgement is inferred.
func (s *OpenAIGatewayService) recordWSFirstTokenException(ctx context.Context, c *gin.Context, account *Account, g openAIWSFirstTokenGuard, responseID string, sent, timeout bool) {
	if account == nil || account.Platform != PlatformOpenAI {
		return
	}
	responseID = strings.TrimSpace(responseID)
	if !firstTokenValidID(responseID, 256) {
		responseID = ""
	}
	if a := tokenSend(ctx); a != nil {
		// HTTP -> WS has its own attempt and finalizer. Do not insert twice.
		a.event.Transport = "ws"
		if responseID != "" {
			a.event.RequestID = responseID
			a.event.UpstreamRequestID = responseID
		}
		return
	}
	apiKeyID := getAPIKeyIDFromContext(c)
	if apiKeyID <= 0 || account.ID <= 0 || s == nil || s.settingService == nil {
		return
	}
	e := FirstTokenAttempt{
		AttemptID: uuid.NewString(), RequestID: responseID, UpstreamRequestID: responseID,
		AccountID: account.ID, APIKeyID: apiKeyID, Model: truncateUTF8(g.model, 256), Effort: truncateUTF8(g.effort, 64),
		Transport: "ws", RequestedModel: truncateUTF8(g.model, 256), UpstreamModel: truncateUTF8(g.upstreamModel, 256),
		TimedOut: timeout, NotSent: !sent, CancelRequested: sent && timeout,
	}
	if e.RequestID == "" {
		e.RequestID = resolveUsageBillingRequestID(ctx, "")
	}
	switch {
	case !sent:
		e.CanceledReason = "before_dispatch"
	case timeout:
		e.CanceledReason = "first_token_timeout"
	default:
		e.CanceledReason = "delivery_unknown"
	}
	if err := s.settingService.RecordFirstTokenAttempt(ctx, e); err != nil {
		logger.FromContext(ctx).Warn("openai.first_token_ledger_write_failed", zap.String("attempt_id", e.AttemptID), zap.Error(err))
	}
}

// Sending an interrupt only requests cancellation. Neither a successful write
// nor retiring the socket proves that the provider stopped generating.
func (s *OpenAIGatewayService) wsFirstTokenTimeout(ctx context.Context, c *gin.Context, account *Account, lease *openAIWSConnLease, g openAIWSFirstTokenGuard, state *openAIWSInterruptState, sent bool) *UpstreamFailoverError {
	markFirstTokenTimeout(ctx, !sent)
	phase := "before_dispatch"
	interrupted := false
	if sent {
		phase = "websocket_first_semantic_output"
		if raw := state.automaticRequest(); len(raw) > 0 {
			interrupted = lease.WriteJSONWithContextTimeout(context.WithoutCancel(ctx), json.RawMessage(raw), 250*time.Millisecond) == nil
		}
		lease.conn.abort()
		lease.MarkBroken()
	}
	responseID := ""
	if state != nil {
		responseID = state.responseID
	}
	proxyID, proxyName := opsUpstreamWSProxyAttribution(account)
	err := s.recordFirstOutputTimeout(ctx, c, account, proxyID, proxyName, g.start, g.model, g.effort, g.deadline.Sub(g.start), phase, lease.HandshakeHeaders(), false,
		fmt.Sprintf(" sent=%t cancel_requested=%t interrupt_written=%t retry_allowed=false response_id=%q", sent, sent, interrupted, truncateUTF8(responseID, maxUsageUpstreamRequestIDLen)))
	err.NextAccountAction = NextAccountStop
	err.Reason = OpenAIHTTPFirstTokenTimeoutReason
	s.recordWSFirstTokenException(ctx, c, account, g, responseID, sent, true)
	return err
}

func firstTokenWSDeliveryUncertain(ctx context.Context) {
	if a := tokenSend(ctx); a != nil {
		a.uncertain = true
	}
}
