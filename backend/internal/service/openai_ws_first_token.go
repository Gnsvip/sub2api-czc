package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
)

// A response.create has a single absolute deadline. Transport activity such as
// response.created, in_progress and ping frames must not extend it.
type openAIWSFirstTokenGuard struct {
	start         time.Time
	deadline      time.Time
	model, effort string
	progress      bool
}

func (s *OpenAIGatewayService) wsFirstTokenGuard(ctx context.Context, c *gin.Context, account *Account, start time.Time, model, effort string) openAIWSFirstTokenGuard {
	g := openAIWSFirstTokenGuard{start: start, model: model, effort: effort}
	p := s.httpFirstTokenPolicy(ctx, c, account, true, false, effort).limit(ctx, start)
	if p.timeout > 0 {
		g.deadline = start.Add(p.timeout)
	}
	return g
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
	if event == "response.completed" || event == "response.done" || openAIStreamDataStartsClientOutput(openAIWSPayloadStringView(frame), event) || openAIStreamDataStartsVisibleOutput(openAIWSPayloadStringView(frame), event) {
		g.progress = true
		observeFirstToken(ctx)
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
	return err
}

func firstTokenWSDeliveryUncertain(ctx context.Context) {
	if a := tokenSend(ctx); a != nil {
		a.uncertain = true
	}
}
