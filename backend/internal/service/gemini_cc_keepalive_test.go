//go:build unit

package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGeminiCompatHeartbeatOptIn(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	cfg := ccIdleTimeoutTestConfig(180)
	cfg.Gateway.StreamKeepaliveInterval = 10
	require.Zero(t, geminiCompatHeartbeatInterval(c, cfg))
	EnableGeminiCompatHeartbeat(c)
	require.Equal(t, 10*time.Second, geminiCompatHeartbeatInterval(c, cfg))
	c.Request.Header.Set("X-Goog-Api-Client", "google-genai-sdk/1.30.0 gl-node/v24")
	require.Zero(t, geminiCompatHeartbeatInterval(c, cfg))
	c.Request.Header.Del("X-Goog-Api-Client")
	cfg.Gateway.StreamKeepaliveInterval = 0
	require.Zero(t, geminiCompatHeartbeatInterval(c, cfg))
}

func TestGeminiCompatHeartbeatRawChatFrames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		EnableGeminiCompatHeartbeat(c)
		cfg := ccIdleTimeoutTestConfig(0) // heartbeats also work without a read deadline
		cfg.Gateway.StreamKeepaliveInterval = 10
		svc := &OpenAIGatewayService{cfg: cfg}
		reader, writer := io.Pipe()
		defer reader.Close()
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: reader}
		const model = "gemini-4-carbon"
		chunk := strings.ReplaceAll(rawStreamFlushTestEvent("hello"), "gpt-5.4", model)
		go func() {
			defer writer.Close()
			time.Sleep(126 * time.Second)
			_, _ = io.WriteString(writer, strings.TrimSuffix(chunk, "\n"))
			time.Sleep(16 * time.Second) // after data: but before the event separator
			_, _ = io.WriteString(writer, "\n")
			time.Sleep(16 * time.Second)
			_, _ = io.WriteString(writer, "data: [DONE]\n\n")
			time.Sleep(16 * time.Second) // no extra heartbeat past [DONE]
		}()
		result, err := svc.streamRawChatCompletions(c, resp, rawChatCompletionsTestAccount(),
			model, model, model, nil, nil, time.Now(), 1)
		require.NoError(t, err)
		require.NotNil(t, result.FirstTokenMs)
		require.Equal(t, 126000, *result.FirstTokenMs)
		const beat = ": keepalive\n\n"
		require.Equal(t, strings.Repeat(beat, 12)+chunk+beat+"data: [DONE]\n\n", rec.Body.String())
		require.Equal(t, len(chunk+"data: [DONE]\n\n"), OpenAICompactKeepaliveAdjustedWrittenSize(c))
	})
}

func TestGeminiCompatHeartbeatChatFallbackReadDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		EnableGeminiCompatHeartbeat(c)
		cfg := ccIdleTimeoutTestConfig(33)
		cfg.Gateway.StreamKeepaliveInterval = 10
		svc := &OpenAIGatewayService{cfg: cfg}
		reader, writer := io.Pipe()
		defer reader.Close()
		defer writer.Close()
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: reader}
		go func() {
			time.Sleep(6 * time.Second)
			_, _ = io.WriteString(writer, ": ignored by converter\n\n")
			time.Sleep(55 * time.Second)
			_ = writer.Close() // bound test even if a beat erroneously resets the read deadline
		}()
		start := time.Now()
		st := svc.scanCCStream(c, resp, rawChatCompletionsTestAccount(), "gemini-3.8-flash",
			"Gemini compatibility test", "", start, func(*apicompat.ChatCompletionsChunk) {
				t.Fatal("a comment must not become a model chunk")
			})
		require.ErrorIs(t, st.Err, errAnthropicNativeStreamIdle)
		require.Equal(t, 39*time.Second, time.Since(start))
		require.Nil(t, st.FirstTokenMs)
		require.False(t, st.SawDone)
		require.Equal(t, strings.Repeat(": keepalive\n\n", 3), rec.Body.String())
		require.Equal(t, -1, OpenAICompactKeepaliveAdjustedWrittenSize(c))
	})
}
