//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// The mock provider withholds response headers until an actual flush reaches
// the downstream writer. A heartbeat written only after Do returns cannot pass.
type geminiHeartbeatWriter struct {
	gin.ResponseWriter
	flushed chan struct{}
}

func (w *geminiHeartbeatWriter) Flush() {
	w.ResponseWriter.Flush()
	select {
	case w.flushed <- struct{}{}:
	default:
	}
}

func geminiHeartbeatAccount(id int64, priority int, responses bool) *service.Account {
	return &service.Account{
		ID: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: priority,
		GroupIDs: []int64{41011},
		Extra: map[string]any{
			"openai_display_provider":    "gemini",
			"openai_responses_supported": responses,
		},
		Credentials: map[string]any{
			"api_key": "test-key", "base_url": "https://relay.example/v1",
			"model_mapping": map[string]any{"gemini-3-flash": "gemini-3-flash-preview"},
		},
	}
}

func TestGeminiCompatHeartbeatHeaderWait(t *testing.T) {
	const chat, responses = "/v1/chat/completions", "/v1/responses"
	for _, tc := range []struct {
		name, path, upstream string
		exhaust              bool
	}{
		{"chat_to_responses_failover", chat, responses, false},
		{"responses_to_chat_failover", responses, chat, false},
		{"chat_exhausted", chat, chat, true},
		{"responses_exhausted", responses, chat, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := geminiHeartbeatAccount(41501, 1, tc.upstream == responses)
			second := geminiHeartbeatAccount(41502, 5, false)
			h := newCompositePoolMessagesHarness(t, []*service.Account{first, second})
			h.group.Platform = service.PlatformGemini
			h.handler.cfg.Gateway.StreamKeepaliveInterval = 1
			if !tc.exhaust {
				h.handler.maxAccountSwitchesGemini = 1
			}
			body := poolChatCompletionsBody()
			if tc.path == responses {
				body = poolResponsesBody()
			}
			c, rec := h.newRequest(t, tc.path, strings.NewReplacer("my-model", "gemini-3-flash", "false", "true").Replace(body))
			writer := &geminiHeartbeatWriter{ResponseWriter: c.Writer, flushed: make(chan struct{}, 1)}
			c.Writer = writer
			h.openAIUpstream.respond = func(call compositePoolUpstreamCall, index int) *http.Response {
				if index == 0 {
					select {
					case <-writer.flushed:
					case <-time.After(5 * time.Second):
						t.Error("no downstream flush while waiting for Gemini upstream headers")
					}
					return &http.Response{
						StatusCode: 524, Header: http.Header{"Content-Type": {"text/plain"}},
						Body: io.NopCloser(strings.NewReader("error code: 524")),
					}
				}
				stream := strings.Join([]string{
					`data: {"id":"chatcmpl-gemini","object":"chat.completion.chunk","model":"gemini-3-flash-preview","choices":[{"index":0,"delta":{"role":"assistant","content":"answer"},"finish_reason":null}]}`,
					`data: {"id":"chatcmpl-gemini","object":"chat.completion.chunk","model":"gemini-3-flash-preview","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
					`data: {"id":"chatcmpl-gemini","object":"chat.completion.chunk","model":"gemini-3-flash-preview","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`,
					"data: [DONE]", "",
				}, "\n\n")
				return &http.Response{
					StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
					Body: io.NopCloser(strings.NewReader(stream)),
				}
			}
			if tc.path == responses {
				h.handler.Responses(c)
			} else {
				h.handler.ChatCompletions(c)
			}
			output := rec.Body.String()
			require.Equal(t, http.StatusOK, rec.Code, output)
			require.True(t, strings.HasPrefix(output, ": keepalive\n\n"), output)
			require.Contains(t, rec.Result().Header.Get("Content-Type"), "text/event-stream")
			require.Equal(t, "no", rec.Result().Header.Get("X-Accel-Buffering"))
			calls := h.openAIUpstream.snapshot()
			require.NotEmpty(t, calls)
			require.Equal(t, first.ID, calls[0].AccountID)
			require.Equal(t, tc.upstream, calls[0].Path)
			require.Empty(t, h.gwUpstream.snapshot())
			logs := h.usageRepo.snapshot()
			if tc.exhaust {
				require.Len(t, calls, 1)
				require.Empty(t, logs)
				require.Equal(t, 1, strings.Count(output, "data: "), output)
				if tc.path == responses {
					require.Contains(t, output, "event: response.failed\n")
				} else {
					require.Contains(t, output, `"error":`)
				}
				return
			}
			require.Len(t, calls, 2)
			require.Equal(t, second.ID, calls[1].AccountID)
			require.Contains(t, output, "answer")
			require.NotContains(t, output, "response.failed")
			require.NotContains(t, output, "error code: 524")
			require.Len(t, logs, 1)
			require.Equal(t, second.ID, logs[0].AccountID)
			require.Equal(t, 11, logs[0].InputTokens)
			require.Equal(t, 7, logs[0].OutputTokens)
		})
	}
}

func TestGeminiCompatHeartbeatNonStreaming(t *testing.T) {
	h := newCompositePoolMessagesHarness(t, []*service.Account{geminiHeartbeatAccount(41503, 1, false)})
	h.group.Platform = service.PlatformGemini
	h.handler.cfg.Gateway.StreamKeepaliveInterval = 1
	c, rec := h.newRequest(t, "/v1/chat/completions", strings.ReplaceAll(poolChatCompletionsBody(), "my-model", "gemini-3-flash"))
	writer := &geminiHeartbeatWriter{ResponseWriter: c.Writer, flushed: make(chan struct{}, 1)}
	c.Writer = writer
	h.openAIUpstream.respond = func(compositePoolUpstreamCall, int) *http.Response {
		select {
		case <-writer.flushed:
			t.Error("non-streaming Gemini request flushed before response headers")
		case <-time.After(1500 * time.Millisecond):
		}
		return chatCompletionsOKResponse("gemini-3-flash-preview", 11, 7)
	}
	h.handler.ChatCompletions(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, gjson.ValidBytes(rec.Body.Bytes()), rec.Body.String())
	require.Equal(t, "hi from gemini-3-flash-preview", gjson.GetBytes(rec.Body.Bytes(), "choices.0.message.content").String())
	require.Len(t, h.openAIUpstream.snapshot(), 1)
}
