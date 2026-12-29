package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIFirstTokenWSAbsoluteDeadline(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.StreamFirstTokenTimeout = 20
	s := &OpenAIGatewayService{cfg: cfg}
	ctx := context.Background()
	c, _ := httpBridgeContext("ws-first-token")
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	g := s.wsFirstTokenGuard(ctx, c, account, time.Now().Add(-21*time.Second), "gpt-5.1", "")
	for _, kind := range []string{"response.created", "response.in_progress"} {
		g.observe(ctx, kind, []byte(`{"type":"`+kind+`"}`))
		require.True(t, g.expired())
	}
	g.observe(ctx, "response.output_text.delta", []byte(`{"type":"response.output_text.delta","delta":""}`))
	require.True(t, g.expired())
	upstream := &openAIWSCaptureConn{}
	conn := newOpenAIWSConn("timeout", 1, upstream, http.Header{"X-Request-Id": {"upstream-one"}})
	lease := &openAIWSConnLease{conn: conn}
	err := s.wsFirstTokenTimeout(ctx, c, account, lease, g, &openAIWSInterruptState{responseID: "resp_one"}, true)
	require.Equal(t, http.StatusGatewayTimeout, err.StatusCode)
	require.False(t, err.ShouldRetryNextAccount())
	require.False(t, err.RetryableOnSameAccount)
	require.True(t, conn.isClosed())
	require.Len(t, upstream.writes, 1)
	require.Equal(t, "response.interrupt", upstream.writes[0]["type"])
	require.Equal(t, "resp_one", upstream.writes[0]["response_id"])
	g = s.wsFirstTokenGuard(ctx, c, account, time.Now(), "gpt-5.1", "")
	g.observe(ctx, "response.output_text.delta", []byte(`{"type":"response.output_text.delta","delta":"ok"}`))
	require.True(t, g.progress)
	require.Equal(t, time.Minute, g.limit(time.Minute))
	cfg.Gateway.StreamFirstTokenTimeout = 0
	g = s.wsFirstTokenGuard(ctx, c, account, time.Now().Add(-time.Hour), "gpt-5.1", "")
	require.False(t, g.expired())
}

type firstTokenWSTestLedger struct {
	gatewayTTLSettingRepo
	firstTokenLedger
	events []FirstTokenAttempt
}

func (r *firstTokenWSTestLedger) SaveFirstTokenAttempt(_ context.Context, e FirstTokenAttempt) error {
	r.events = append(r.events, e)
	return nil
}

func TestOpenAIFirstTokenWSLedgerUsesTurnID(t *testing.T) {
	ctx := context.Background()
	c, _ := httpBridgeContext("ws-ledger")
	c.Set("api_key", &APIKey{ID: 501})
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	ledger := &firstTokenWSTestLedger{}
	s := &OpenAIGatewayService{settingService: &SettingService{settingRepo: ledger}}
	g := openAIWSFirstTokenGuard{model: "requested", upstreamModel: "mapped", effort: "high"}
	s.recordWSFirstTokenException(ctx, c, account, g, "resp_one", true, true)
	s.recordWSFirstTokenException(ctx, c, account, g, "resp_two", true, false)
	a := &firstTokenSend{}
	bridge := context.WithValue(ctx, firstTokenAttemptKey{}, a)
	s.recordWSFirstTokenException(bridge, c, account, g, "resp_http", true, true)
	require.Equal(t, "resp_http", a.event.RequestID)
	require.Equal(t, "ws", a.event.Transport)
	require.Len(t, ledger.events, 2, "the HTTP bridge finalizes its own attempt")
	one, two := ledger.events[0], ledger.events[1]
	require.Equal(t, "resp_one", one.RequestID)
	require.Equal(t, "resp_one", one.UpstreamRequestID)
	require.Equal(t, int64(501), one.APIKeyID)
	require.Equal(t, "requested", one.RequestedModel)
	require.Equal(t, "mapped", one.UpstreamModel)
	require.True(t, one.CancelRequested)
	require.False(t, one.CancelConfirmed)
	require.False(t, one.Billable)
	require.NotEqual(t, one.AttemptID, two.AttemptID)
	require.Equal(t, "resp_two", two.RequestID)
	require.Equal(t, "delivery_unknown", two.CanceledReason)
	require.False(t, two.TimedOut)
	require.False(t, two.CancelRequested)
}

func TestOpenAIFirstTokenWSPassthroughLaterTurnLedger(t *testing.T) {
	upstream := newStagedPassthroughConn()
	cfg := passthroughLifecycleConfig()
	cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds = 5
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 5
	svc := newPassthroughLifecycleService(cfg, upstream)
	ledger := &firstTokenWSTestLedger{}
	svc.settingService = &SettingService{settingRepo: ledger, cfg: cfg}
	upstream.Send(`{"type":"response.completed","response":{"id":"resp_first","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`)
	server, done := startPassthroughLifecycleServerWithHooks(t, context.Background(), svc, passthroughLifecycleAccount(), func(c *gin.Context) *OpenAIWSIngressHooks {
		c.Set("api_key", &APIKey{ID: 42})
		return nil
	})
	defer server.Close()
	client := dialPassthroughLifecycleClient(t, server)
	defer func() { _ = client.CloseNow() }()
	requirePassthroughUpstreamWrite(t, upstream, 2*time.Second)
	_, err := readPassthroughLifecycleFrame(t, client, 2*time.Second)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1"}`)))
	requirePassthroughUpstreamWrite(t, upstream, 2*time.Second)
	upstream.Send(`{"type":"response.created","response":{"id":"resp_second"}}`)
	upstream.Send(`{"type":"response.output_text.delta","delta":""}`)
	for range 2 {
		_, err = readPassthroughLifecycleFrame(t, client, 2*time.Second)
		require.NoError(t, err)
	}
	_, err = readPassthroughLifecycleFrame(t, client, 3*time.Second)
	require.Equal(t, coderws.StatusGoingAway, coderws.CloseStatus(err))
	select {
	case err := <-done:
		var failover *UpstreamFailoverError
		require.NotErrorAs(t, err, &failover)
		require.Len(t, ledger.events, 1)
		event := ledger.events[0]
		require.Equal(t, "resp_second", event.RequestID)
		require.Equal(t, "ws", event.Transport)
		require.True(t, event.TimedOut)
		require.False(t, event.CancelConfirmed)
		require.Empty(t, upstream.writes)
	case <-time.After(3 * time.Second):
		t.Fatal("passthrough did not close the timed out turn")
	}
}

func TestOpenAIFirstTokenWSNativeTimeoutDoesNotReplay(t *testing.T) {
	cfg := newWSFailLoudTestConfig()
	cfg.Gateway.StreamFirstTokenTimeout = 1
	upstream := &openAIWSCaptureConn{
		events: [][]byte{
			[]byte(`{"type":"response.created","response":{"id":"resp_native"}}`),
			[]byte(`{"type":"response.output_text.delta","delta":""}`),
			[]byte(`{"type":"response.completed","response":{"id":"resp_native"}}`),
		},
		readDelays: []time.Duration{0, 0, 4 * time.Second},
	}
	dialer := &openAIWSQueueDialer{conns: []openAIWSClientConn{upstream}}
	pool := newOpenAIWSConnPool(cfg)
	defer pool.Close()
	pool.setClientDialerForTest(dialer)
	ledger := &firstTokenWSTestLedger{}
	svc := &OpenAIGatewayService{
		cfg: cfg, httpUpstream: &httpUpstreamRecorder{}, cache: &stubGatewayCache{},
		settingService:   &SettingService{settingRepo: ledger, cfg: cfg},
		openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector(), openaiWSPool: pool,
	}
	account := passthroughLifecycleAccount()
	account.Extra = map[string]any{"responses_websockets_v2_enabled": true}
	server, done := startPassthroughLifecycleServerWithHooks(t, context.Background(), svc, account, func(c *gin.Context) *OpenAIWSIngressHooks {
		c.Set("api_key", &APIKey{ID: 42})
		return nil
	})
	defer server.Close()
	client := dialPassthroughLifecycleClientWithPayload(t, server, `{"type":"response.create","model":"gpt-5.1","stream":true,"input":[{"type":"input_text","text":"test"}]}`)
	defer func() { _ = client.CloseNow() }()
	select {
	case err := <-done:
		var failover *UpstreamFailoverError
		require.NotErrorAs(t, err, &failover)
		var closeErr *OpenAIWSClientCloseError
		require.ErrorAs(t, err, &closeErr)
		require.Equal(t, coderws.StatusGoingAway, closeErr.StatusCode())
	case <-time.After(5 * time.Second):
		t.Fatal("native WS did not stop after the missed deadline")
	}
	require.Equal(t, 1, dialer.DialCount())
	require.Len(t, ledger.events, 1)
	require.Equal(t, "resp_native", ledger.events[0].RequestID)
	require.True(t, ledger.events[0].TimedOut)
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	require.Len(t, upstream.writes, 2)
	require.Equal(t, "response.create", upstream.writes[0]["type"])
	require.Equal(t, "response.interrupt", upstream.writes[1]["type"])
	require.Equal(t, "resp_native", upstream.writes[1]["response_id"])
}

func TestOpenAIFirstTokenWSHTTPBridgeNoReplay(t *testing.T) {
	var dials atomic.Int32
	interrupt := make(chan []byte, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		dials.Add(1)
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"resp_bridge"}}`)); err != nil {
			return
		}
		_, msg, _ := conn.ReadMessage()
		interrupt <- msg
	}))
	defer server.Close()
	svc, account, fallback := httpBridgeFixture(t, server.URL)
	svc.cfg.Gateway.StreamFirstTokenTimeout = 1
	svc.cfg.Gateway.OpenAIHighEffortFirstOutputTimeoutSeconds = 1
	c, _ := httpBridgeContext("ws-first-token-no-replay")
	longCtx := WithCodexHTTPState(WithCodexLongSession(c.Request.Context(), CodexLongSessionPolicy{Mode: "smart"}), false, true)
	c.Request = c.Request.WithContext(longCtx)
	ctx := context.WithValue(longCtx, firstTokenTurnKey{}, &firstTokenTurn{
		start: time.Now(), keyID: 123, billingID: "client:bridge", model: "gpt-6-astra",
	})
	_, err := svc.ForwardFirstTokenTurn(ctx, c, account, autoContinuationBody(true))
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Equal(t, http.StatusGatewayTimeout, failover.StatusCode)
	require.False(t, failover.ShouldRetryNextAccount())
	require.True(t, CodexHTTPSubmitted(ctx), "timeout must not release the long-session reservation after WS dispatch")
	require.Equal(t, int32(1), dials.Load())
	require.Zero(t, fallback.callCount)
	select {
	case msg := <-interrupt:
		require.Equal(t, "response.interrupt", gjson.GetBytes(msg, "type").String())
		require.Equal(t, "resp_bridge", gjson.GetBytes(msg, "response_id").String())
	case <-time.After(2 * time.Second):
		t.Fatal("HTTP-to-WS timeout did not send an interrupt")
	}
}

func TestFirstTokenWSInterruptEvidence(t *testing.T) {
	g := (&OpenAIGatewayService{}).wsFirstTokenGuard(context.Background(), nil, &Account{Platform: PlatformOpenAI}, time.Now(), "gpt-5.5", "")
	require.Equal(t, "before_first", g.disconnect)
	g.observe(context.Background(), "response.created", []byte(`{"type":"response.created","response":{"id":"resp_1"}}`))
	require.True(t, g.interruptOnDisconnect())
	g.observe(context.Background(), "response.output_text.delta", []byte(`{"type":"response.output_text.delta","delta":"text"}`))
	require.False(t, g.interruptOnDisconnect())
	g.disconnect = "always"
	require.True(t, g.interruptOnDisconnect())
	g.disconnect = "never"
	g.progress = false
	require.False(t, g.interruptOnDisconnect())
	a := &firstTokenSend{}
	ctx := context.WithValue(context.Background(), firstTokenAttemptKey{}, a)
	state := &openAIWSInterruptState{responseID: "resp_1"}
	require.NotEmpty(t, state.automaticRequest())
	recordFirstTokenWSInterrupt(ctx, state, false)
	require.True(t, a.canceled.Load())
	require.False(t, a.event.CancelConfirmed)
	_, err := state.observe([]byte(`{"type":"response.interrupt.accepted","response_id":"resp_1"}`), "response.interrupt.accepted", "resp_1")
	require.NoError(t, err)
	recordFirstTokenWSInterrupt(ctx, state, true)
	require.False(t, a.event.CancelConfirmed, "an ack without a terminal cannot prove cancellation")
	_, err = state.observe([]byte(`{"type":"response.incomplete","response":{"id":"resp_1","incomplete_details":{"reason":"interrupted"}}}`), "response.incomplete", "resp_1")
	require.NoError(t, err)
	recordFirstTokenWSInterrupt(ctx, state, false)
	require.False(t, a.event.CancelConfirmed, "a normal completion must never count as interruption")
	recordFirstTokenWSInterrupt(ctx, state, true)
	require.True(t, a.event.CancelConfirmed)
}
