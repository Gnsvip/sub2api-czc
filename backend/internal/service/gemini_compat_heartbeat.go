package service

import (
	"io"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
)

const geminiCompatHeartbeatKey = "gemini_compat_heartbeat"

// EnableGeminiCompatHeartbeat marks a streaming OpenAI client in a Gemini
// group. Never infer this from the upstream request: a non-streaming client
// may still be served by collecting an upstream SSE stream.
func EnableGeminiCompatHeartbeat(c *gin.Context) {
	c.Set(geminiCompatHeartbeatKey, true)
}

func geminiCompatHeartbeatInterval(c *gin.Context, cfg *config.Config) time.Duration {
	if c == nil || !c.GetBool(geminiCompatHeartbeatKey) {
		return 0
	}
	return openAIClientHeartbeatInterval(c, cfg)
}

// Paths that already sent OpenAI heartbeats keep their existing interval.
// Honor the same SDK compatibility check on both sides of a protocol conversion.
func openAIClientHeartbeatInterval(c *gin.Context, cfg *config.Config) time.Duration {
	if cfg == nil || cfg.Gateway.StreamKeepaliveInterval <= 0 {
		return 0
	}
	if c != nil && c.GetBool(geminiCompatHeartbeatKey) && (c.Request == nil || downstreamRejectsSSEComments(c)) {
		return 0
	}
	return time.Duration(cfg.Gateway.StreamKeepaliveInterval) * time.Second
}

// Stop before processing upstream headers. The existing SSE writer serializes
// the initial flush and accounts for comment bytes across attempts.
func startGeminiCompatHeartbeat(c *gin.Context, cfg *config.Config) func() {
	return startOpenAISSEKeepalive(c, geminiCompatHeartbeatInterval(c, cfg))
}

func (s *OpenAIGatewayService) doChatUpstreamWithGeminiHeartbeat(c *gin.Context, req *http.Request, proxyURL string, account *Account) (*http.Response, error) {
	stop := startGeminiCompatHeartbeat(c, s.cfg)
	defer stop()
	return s.doOpenAIUpstream(req, proxyURL, account)
}

// Only the stream's writer goroutine may call this, between complete events.
// Comments keep the downstream connection alive without resetting the
// upstream idle deadline or counting as model output.
func writeGeminiCompatHeartbeat(c *gin.Context) bool {
	if c.Request != nil && c.Request.Context().Err() != nil {
		return false
	}
	if !c.Writer.Written() {
		setSSEHeaders(c)
	}
	n, err := io.WriteString(c.Writer, ": keepalive\n\n")
	RecordOpenAIStreamKeepaliveBytes(c, n)
	if err != nil {
		return false
	}
	c.Writer.Flush()
	return true
}
