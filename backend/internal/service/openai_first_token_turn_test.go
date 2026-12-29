package service

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Virtual time drives the real SSE scanner, not a comparison of constants.
// Only timings are used. No production requests or credentials are replayed.
func TestFirstTokenEffortDeadlineMatrix(t *testing.T) {
	normal := []int{30000, 59000, 59999, 60000, 60001, 61000, 75000, 90000, 119999, 120000, 120001, 150000,
		72024, 61421, 68754, 60301, 69779, 67824}
	for _, tc := range []struct {
		name, effort string
		limit        int
		samples      []int
	}{
		{"medium", "medium", 60000, normal},
		{"high", "high", 120000, normal},
		{"default_medium", "medium", 75000, []int{72024, 74999, 75000, 75001}},
		{"default_high", "high", 150000, []int{120001, 149999, 150000, 150001}},
		// The inner relay reserves 250ms of a two-second outer deadline.
		{"peer_2s", "high", 1750, []int{1749, 1751, 6049, 7659}},
	} {
		effort, limit := tc.effort, tc.limit
		for _, ms := range tc.samples {
			t.Run(fmt.Sprintf("%s_%dms", tc.name, ms), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s := newKeepaliveForwardService(0)
					if strings.HasPrefix(tc.name, "default_") {
						high := config.DefaultStreamHighEffortFirstTokenTimeout
						s.cfg.Gateway.StreamFirstTokenTimeout = config.DefaultStreamFirstTokenTimeout
						s.cfg.Gateway.StreamHighEffortFirstTokenTimeout = &high
					} else {
						s.cfg.Gateway.StreamFirstTokenTimeout = 60
						s.cfg.Gateway.OpenAIHighEffortFirstOutputTimeoutSeconds = 120
					}
					s.cfg.Gateway.StreamKeepaliveInterval = 10
					c, w := newKeepaliveForwardContext()
					account := &Account{ID: 18, Platform: PlatformOpenAI}
					ctx := c.Request.Context()
					start := time.Now()
					if tc.name == "peer_2s" {
						turn := &firstTokenTurn{start: start, peer: &firstTokenPeer{end: start.Add(1750 * time.Millisecond)}}
						ctx = context.WithValue(ctx, firstTokenTurnKey{}, turn)
					}
					p := s.httpFirstTokenPolicy(ctx, c, account, true, false, effort).limit(ctx, start)
					require.Equal(t, time.Duration(limit)*time.Millisecond, p.timeout)
					reader, writer := io.Pipe()
					defer reader.Close()
					stopped := make(chan struct{})
					done := make(chan struct{})
					defer func() { close(stopped); _ = reader.Close(); <-done }()
					go func() {
						defer close(done)
						defer writer.Close()
						_, _ = io.WriteString(writer, upstreamKeepaliveEvent)
						select {
						case <-stopped:
							return
						case <-time.After(time.Duration(ms) * time.Millisecond):
						}
						_, _ = io.WriteString(writer, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"visible\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":2,\"output_tokens\":1}}}\n\n")
					}()
					res, err := s.handleStreamingResponseWithReasoning(ctx, &http.Response{Body: reader, Header: http.Header{}, StatusCode: 200}, c, account, start, "test", "test", effort, p)
					if ms >= limit {
						var fail *UpstreamFailoverError
						require.ErrorAs(t, err, &fail)
						require.False(t, fail.ShouldRetryNextAccount())
						require.Equal(t, int64(limit), time.Since(start).Milliseconds())
						require.NotContains(t, w.Body.String(), "visible")
					} else {
						require.NoError(t, err)
						require.NotNil(t, res.firstTokenMs)
						require.Equal(t, ms, *res.firstTokenMs)
						require.Equal(t, 1, strings.Count(w.Body.String(), `"type":"response.output_text.delta"`), w.Body.String())
						require.Equal(t, 1, strings.Count(w.Body.String(), `"delta":"visible"`), w.Body.String())
						require.Equal(t, 1, strings.Count(w.Body.String(), `"type":"response.completed"`), w.Body.String())
					}
				})
			})
		}
	}
}

func TestFirstTokenBudgetAndRetryProof(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _ := newKeepaliveForwardContext()
		a := &Account{ID: 1, Platform: PlatformOpenAI}
		turn := &firstTokenTurn{start: time.Now(), movable: true}
		turn.setBudget(90 * time.Second)
		ctx := context.WithValue(c.Request.Context(), firstTokenTurnKey{}, turn)
		ctx = context.WithValue(ctx, firstTokenAttemptKey{}, &firstTokenSend{turn: turn})
		time.Sleep(20 * time.Second) // queue
		p := openAIHTTPFirstTokenPolicy{retry: true, timeout: 60 * time.Second}
		beginFirstTokenSend(ctx)
		require.Equal(t, 60*time.Second, p.limit(ctx, time.Now()).timeout)
		time.Sleep(60 * time.Second)
		apply := func() bool {
			return p.apply(ctx, c, a, &UpstreamFailoverError{StatusCode: 504}, "response_headers", "", nil).ShouldRetryNextAccount()
		}
		require.False(t, apply(), "close is not proof")
		p.unsent = firstTokenDialFailure(&net.OpError{Op: "dial", Err: context.DeadlineExceeded})
		require.True(t, apply())
		require.False(t, firstTokenDialFailure(&net.OpError{Op: "read", Err: context.DeadlineExceeded}))
		require.Equal(t, 10*time.Second, p.limit(ctx, time.Now()).timeout)
		beginFirstTokenSend(ctx)
		require.False(t, apply(), "no second replay")
		time.Sleep(10 * time.Second)
		require.True(t, FirstTokenBudgetExpired(ctx))
	})
}

func TestFirstTokenDisconnectOnlyUntilProgress(t *testing.T) {
	for _, policy := range []string{"default", "before_first", "always", "never", "legacy"} {
		for _, progress := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_after_%t", policy, progress), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a := &firstTokenSend{turn: &firstTokenTurn{}}
					ctx, stop := context.WithCancel(context.WithValue(context.Background(), firstTokenAttemptKey{}, a))
					req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
					p := openAIHTTPFirstTokenPolicy{disconnect: policy}
					if policy == "default" {
						c, _ := newKeepaliveForwardContext()
						p = newKeepaliveForwardService(0).httpFirstTokenPolicy(ctx, c, &Account{Platform: PlatformOpenAI}, true, false, "")
					}
					req, release := p.watchDisconnect(ctx, req)
					defer release()
					if progress {
						observeFirstToken(ctx)
					}
					stop()
					synctest.Wait()
					want := policy == "always" || (policy == "before_first" || policy == "default") && !progress
					require.Equal(t, want, req.Context().Err() != nil)
					require.Equal(t, want, a.canceled.Load())
				})
			})
		}
	}
}

func TestFirstTokenDisconnectRequiresTrackedProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(context.Background())
		req := httptest.NewRequest(http.MethodPost, "/v1/responses/compact", nil)
		req, release := (openAIHTTPFirstTokenPolicy{disconnect: "before_first"}).watchDisconnect(ctx, req)
		defer release()
		stop()
		synctest.Wait()
		require.NoError(t, req.Context().Err())
	})
}

func TestFirstTokenRelayProofAndScope(t *testing.T) {
	secret := strings.Repeat("z", 32)
	auth := "Bearer fake-test-peer"
	t.Setenv(firstTokenRelaySecretEnv, secret)
	e := firstTokenEnvelope{Action: "open", Request: uuid.NewString(), Attempt: uuid.NewString(), Issued: time.Now().UnixMilli()}
	proof := signFirstTokenEnvelope(e, auth, secret)
	_, ok := readFirstTokenEnvelope(proof, auth, secret)
	require.True(t, ok)
	for _, bad := range []struct{ proof, auth, secret string }{
		{proof, auth + "2", secret}, {proof + "x", auth, secret}, {proof, auth, strings.Repeat("a", 32)}, {"", auth, ""},
	} {
		_, ok = readFirstTokenEnvelope(bad.proof, bad.auth, bad.secret)
		require.False(t, ok)
	}
	e.Issued = time.Now().Add(-time.Minute).UnixMilli()
	_, ok = readFirstTokenEnvelope(signFirstTokenEnvelope(e, auth, secret), auth, secret)
	require.False(t, ok)
	s := newKeepaliveForwardService(0)
	account := &Account{ID: 14, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://peer.invalid"}, Extra: map[string]any{"first_token_relay_enabled": true}}
	a := &firstTokenSend{turn: &firstTokenTurn{}}
	ctx := context.WithValue(context.Background(), firstTokenAttemptKey{}, a)
	beginFirstTokenSend(ctx)
	for _, scheme := range []string{"http", "https"} {
		req := httptest.NewRequest("POST", scheme+"://peer.invalid/v1/responses", nil)
		req.Header.Set(firstTokenRelayHeader, "client-spoof")
		req.Header.Set("Authorization", auth)
		req = s.attachFirstTokenRelay(ctx, req, account, "", openAIHTTPFirstTokenPolicy{timeout: time.Minute, relay: true}, time.Now())
		if scheme == "http" {
			require.Empty(t, req.Header.Get(firstTokenRelayHeader))
			continue
		}
		require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
		opened, valid := readFirstTokenEnvelope(req.Header.Get(firstTokenRelayHeader), auth, secret)
		require.True(t, valid)
		require.Equal(t, a.event.AttemptID, opened.Attempt)
		require.Equal(t, "https://peer.invalid/v1/sub2api/first-token", a.relay.url)
	}
}
