package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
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
