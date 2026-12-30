//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

const geminiHeartbeatReply = `{"candidates":[{"content":{"role":"model","parts":[{"text":"answer"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1}}`

func TestGeminiCompatHeartbeatNativeDisconnectPreservesUsage(t *testing.T) {
	body := []byte(`{"model":"gemini-3-flash-preview","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	svc, c, _ := newGeminiAbortingStreamService(t, "/v1/chat/completions", body, geminiAbortTextChunk+geminiAbortFinalChunk, true)
	svc.cfg.Gateway.StreamKeepaliveInterval = 10
	EnableGeminiCompatHeartbeat(c)
	result, err := svc.ForwardAsChatCompletions(c.Request.Context(), c, geminiVertexAPIKeyTestAccount(""), body)
	require.NoError(t, err)
	require.True(t, result.ClientDisconnect)
	require.Equal(t, 10, result.Usage.InputTokens)
	require.Equal(t, 5, result.Usage.OutputTokens)
}

func TestGeminiCompatHeartbeatNativeHeadersAndStream(t *testing.T) {
	for _, responses := range []bool{false, true} {
		path := "/v1/chat/completions"
		body := []byte(`{"model":"gemini-3.8-flash","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		if responses {
			path = "/v1/responses"
			body = []byte(`{"model":"gemini-3.8-flash","input":"hi","stream":true,"store":false}`)
		}
		t.Run(path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				upstream := &gemini5MDFixUpstreamStub{
					respond: func(_ int, _ *http.Request, _ []byte) *http.Response {
						time.Sleep(127 * time.Second)
						reader, writer := io.Pipe()
						go func() {
							defer writer.Close()
							_, _ = io.WriteString(writer, ": ignored upstream comment\n\ndata: ")
							time.Sleep(21 * time.Second)
							_, _ = io.WriteString(writer, geminiHeartbeatReply+"\n\n")
						}()
						return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: reader}
					},
				}
				svc := newGemini5MDTestService(upstream, nil)
				svc.cfg.Gateway.StreamKeepaliveInterval = 10
				c, recorder := newAntigravityCompatContext(http.MethodPost, path, body)
				EnableGeminiCompatHeartbeat(c)
				forward := svc.ForwardAsChatCompletions
				terminal := "data: [DONE]"
				if responses {
					forward = svc.ForwardAsResponses
					terminal = "event: response.completed"
				}
				result, err := forward(context.Background(), c, newGemini5MDTestAccount(), body)
				require.NoError(t, err)
				require.Len(t, upstream.capturedBody, 1)
				require.NotNil(t, result.FirstTokenMs)
				require.Equal(t, 148000, *result.FirstTokenMs)
				require.Equal(t, 1, result.Usage.OutputTokens)
				require.Equal(t, "text/event-stream", recorder.Result().Header.Get("Content-Type"))
				wire := recorder.Body.String()
				require.True(t, strings.HasPrefix(wire, strings.Repeat(": keepalive\n\n", 12)))
				require.Equal(t, 14, strings.Count(wire, ": keepalive\n\n"))
				require.NotContains(t, wire, "ignored upstream comment")
				require.Contains(t, wire, "answer")
				require.Equal(t, 1, strings.Count(wire, terminal))
				time.Sleep(30 * time.Second)
				require.Equal(t, wire, recorder.Body.String())
			})
		})
	}
}

func TestGeminiCompatHeartbeatNativeLateError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		upstream := &gemini5MDFixUpstreamStub{
			respond: func(_ int, _ *http.Request, _ []byte) *http.Response {
				time.Sleep(11 * time.Second)
				return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header),
					Body: io.NopCloser(strings.NewReader(`{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"invalid request"}}`))}
			},
		}
		svc := newGemini5MDTestService(upstream, nil)
		svc.cfg.Gateway.StreamKeepaliveInterval = 10
		body := []byte(`{"model":"gemini-3.8-flash","input":"hi","stream":true,"store":false}`)
		c, recorder := newAntigravityCompatContext(http.MethodPost, "/v1/responses", body)
		EnableGeminiCompatHeartbeat(c)
		_, err := svc.ForwardAsResponses(context.Background(), c, newGemini5MDTestAccount(), body)
		require.Error(t, err)
		require.Len(t, upstream.capturedBody, 1)
		require.Equal(t, http.StatusOK, recorder.Code)
		require.True(t, strings.HasPrefix(recorder.Body.String(), ": keepalive\n\nevent: response.failed\ndata: "))
		require.NotContains(t, recorder.Body.String(), "response.completed")
	})
}

func TestGeminiCompatHeartbeatNativeJSONStaysJSON(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		upstream := &gemini5MDFixUpstreamStub{
			respond: func(_ int, _ *http.Request, _ []byte) *http.Response {
				time.Sleep(21 * time.Second)
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
					Body: io.NopCloser(strings.NewReader(geminiHeartbeatReply))}
			},
		}
		svc := newGemini5MDTestService(upstream, nil)
		svc.cfg.Gateway.StreamKeepaliveInterval = 10
		body := []byte(`{"model":"gemini-3.8-flash","messages":[{"role":"user","content":"hi"}]}`)
		c, recorder := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", body)
		EnableGeminiCompatHeartbeat(c)
		_, err := svc.ForwardAsChatCompletions(context.Background(), c, newGemini5MDTestAccount(), body)
		require.NoError(t, err)
		require.True(t, json.Valid(recorder.Body.Bytes()))
		require.Contains(t, recorder.Body.String(), "answer")
	})
}
